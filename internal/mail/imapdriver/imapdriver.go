// Package imapdriver is the IMAP and SMTP submission driver of
// internal/mail: list folders, search, read, organise, keep drafts and
// send on a remote account's IMAP server and SMTP submission server.
//
// Everything a server sends is untrusted: before every command the byte
// budget of the connection is set (imap.Conn.Allow), message parsing is
// bounded (msgtext), and folder names, flags and ids are checked.
// Connections come from the pool (key: the account id) and are given back
// broken after any IO or protocol failure.
//
// Message ids are mailid ids: "<account address>/<folder>/<uidvalidity>/<uid>"
// with the server's folder name. A new UIDVALIDITY or a renamed folder makes
// an old id answer ErrNotFound instead of naming another message.
//
// From ownmail internal/mail/client (67b3447), adapted: IMAP and SMTP of a
// remote account instead of the local store and submission pipeline; no
// rights, shared mailboxes or directory.
package imapdriver

import (
	"context"
	"errors"
	"fmt"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

func invalid(format string, args ...any) error { return mail.Invalid(format, args...) }

// Service does mail operations on accounts.
type Service struct {
	Pool      *imap.Pool
	SMTPGuard netguard.Policy
	// Now is the clock; nil means time.Now.
	Now func() time.Time
	// SearchBytes and SearchTime bound one search; 0 means the constants of
	// the same names.
	SearchBytes int64
	SearchTime  time.Duration
	// SharedTTL is how long the shared folders found for an account are
	// reused; 0 means DefaultSharedTTL.
	SharedTTL time.Duration

	shared sharedCache
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// budget bounds the work of one call.
type budget struct {
	bytes    int64
	deadline time.Time
}

func (s *Service) newBudget() *budget {
	b, t := s.SearchBytes, s.SearchTime
	if b <= 0 {
		b = mail.SearchBytes
	}
	if t <= 0 {
		t = mail.SearchTime
	}
	return &budget{bytes: b, deadline: time.Now().Add(t)}
}

func (b *budget) spent() bool { return b.bytes <= 0 || !time.Now().Before(b.deadline) }

// session is one call's use of a pooled connection.
type session struct {
	s      *Service
	a      *mail.Account
	conn   *imap.Conn
	c      *imapclient.Client
	broken bool

	// held tells whether conn is still to be given back with release;
	// stop ends conn's Watch of the call's context.
	held    bool
	release func(broken bool)
	stop    func() bool

	folders *folderList // listed once per call
	// sharedDone tells that the shared folders were added to folders (or
	// could not be listed: sharedWarn says so).
	sharedDone bool
	sharedWarn string

	// selected is the folder selected in this call ("" none known) and
	// uidValidity its UIDVALIDITY.
	selected    string
	uidValidity uint32
}

// with runs fn on a connection of the account's pool and gives it back,
// broken after an IO or protocol failure or when the budget ran out.
func (s *Service) with(ctx context.Context, a *mail.Account, fn func(x *session) error) error {
	if a == nil || a.IMAP == nil {
		return errors.New("mail: account without IMAP settings")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	x := &session{s: s, a: a}
	if err := x.acquire(ctx); err != nil {
		return err
	}
	defer x.giveBack()
	err := fn(x)
	if err != nil && ctx.Err() != nil {
		// The connection was closed because the caller gave up.
		x.broken = true
		return ctx.Err()
	}
	return err
}

// acquire takes a connection of the account's pool for the session.
func (x *session) acquire(ctx context.Context) error {
	conn, release, err := x.s.Pool.Get(ctx, x.a.ID, x.a.IMAP)
	if err != nil {
		return poolErr(ctx, err)
	}
	x.conn, x.c, x.release, x.stop, x.held = conn, conn.Client(), release, conn.Watch(ctx), true
	x.broken, x.selected, x.uidValidity = false, "", 0
	return nil
}

// giveBack returns the session's connection to the pool, broken after an
// IO or protocol failure, a cancelled call or a spent budget.
func (x *session) giveBack() {
	if !x.held {
		return
	}
	x.held = false
	cancelled := !x.stop()
	x.release(x.broken || cancelled || x.conn.Closed() || x.conn.TooMuch())
}

// reconnect gives the connection back broken and takes another one, for
// going on after a step that may not break the whole call (the shared
// folder scan).
func (x *session) reconnect(ctx context.Context) error {
	x.broken = true
	x.giveBack()
	return x.acquire(ctx)
}

// poolErr maps a failure to get a connection.
func poolErr(ctx context.Context, err error) error {
	var re *remote.Error
	switch {
	case errors.As(err, &re):
		return mail.Unavailable(re)
	case errors.Is(err, imap.ErrPoolClosed):
		return mail.Unavailable(remote.Fail(remote.CodeConnect, "the connection pool is closed"))
	case ctx.Err() != nil:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", mail.ErrBusy, ctx.Err())
		}
		return ctx.Err()
	}
	// The credentials function failed (e.g. a password could not be
	// opened): not the server's fault, returned as it is.
	return err
}

// fail maps the failure of an IMAP command. An answer of the server (NO,
// BAD) keeps the connection; anything else breaks it.
func (x *session) fail(err error) error {
	if err == nil {
		return nil
	}
	var ie *goimap.Error
	if errors.As(err, &ie) && !x.conn.TooMuch() {
		switch ie.Code {
		case goimap.ResponseCodeAlreadyExists:
			return mail.ErrExists
		case goimap.ResponseCodeNonExistent, goimap.ResponseCodeTryCreate:
			return mail.ErrNotFound
		case goimap.ResponseCodeNoPerm:
			return mail.ErrForbidden
		case goimap.ResponseCodeOverQuota:
			return mail.ErrOverQuota
		case goimap.ResponseCodeTooBig, goimap.ResponseCodeLimit:
			return mail.ErrTooLarge
		}
		return &mail.ServerError{Text: x.conn.Err(err).Detail}
	}
	x.broken = true
	return mail.Unavailable(x.conn.Err(err))
}
