// Package mail is what OwnBridge does with a mail account over IMAP and
// SMTP submission: list folders, search, read, organise, keep drafts and
// send. It is the counterpart of OwnMail's internal/mail/client, so the MCP
// layer can map its results 1:1 to OwnMail's tool outputs, but it knows
// nothing about MCP, HTTP or rights: control decides what a caller may do
// before calling here, and applies the recipient check for sending between
// Prepare and Deliver.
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
package mail

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"

	"github.com/ownlabs-dev/ownbridge/internal/compose"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
)

// Limits (as OwnMail's client where they apply).
const (
	// MaxIDs is the most message ids one call takes.
	MaxIDs = 1000
	// PageSize is how many messages a search returns at most per page.
	PageSize = 50
	// SearchBytes and SearchTime bound one search call (and one thread
	// lookup) when the Service leaves them 0.
	SearchBytes = 256 << 20
	SearchTime  = 10 * time.Second
	// MaxThread is the most messages Thread returns.
	MaxThread = 100
	// MaxFolderName is the longest folder name accepted, in bytes.
	MaxFolderName = 200
)

// Errors. Callers show an *InvalidError's text as it is; the others are
// fixed sentences.
var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("the mail server does not allow this")
	ErrTooLarge  = errors.New("the message is too large")
	ErrOverQuota = errors.New("the mailbox is full")
	ErrExists    = errors.New("a folder of that name exists already")
	// ErrBusy: no connection to the account became free in time.
	ErrBusy = errors.New("too many requests for this account at once; try again in a moment")
	// ErrUnavailable: the server could not be reached, refused the sign-in
	// or broke the connection. The error also unwraps to the
	// *remote.Error with the stable code (errors.As).
	ErrUnavailable = errors.New("the mail server is not available")
)

// InvalidError is a mistake in the caller's input, with a text for people.
type InvalidError struct{ Msg string }

func (e *InvalidError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &InvalidError{Msg: fmt.Sprintf(format, args...)}
}

// unavailableError is ErrUnavailable with the remote error behind it.
// Its text has only the stable code, never server text: the detail (already
// cleaned) is there for callers that unwrap it.
type unavailableError struct{ re *remote.Error }

func (e *unavailableError) Error() string {
	return ErrUnavailable.Error() + " (" + e.re.Code + ")"
}

func (e *unavailableError) Unwrap() []error { return []error{ErrUnavailable, e.re} }

// ServerError is a command the server refused (NO or BAD) for a reason
// this package does not know. Text is the server's text, cleaned.
type ServerError struct{ Text string }

func (e *ServerError) Error() string {
	if e.Text == "" {
		return "the mail server refused this"
	}
	return "the mail server refused this: " + e.Text
}

// Account is one mail account as this package needs it. Control fills it
// from the stored account; IMAP and SMTP open the passwords only when a
// connection is made.
type Account struct {
	ID          string
	Address     string // primary address
	DisplayName string
	// Identities are further sender addresses ("ann@example.org" or
	// "Ann <ann@example.org>").
	Identities []string
	// SentCopy is "auto", "on" or "off" (see Deliver).
	SentCopy string
	// SentFolder, DraftsFolder and TrashFolder override the detected
	// folders ("" = detect); a server name or the name with "/".
	SentFolder, DraftsFolder, TrashFolder string
	IMAP, SMTP                            func(ctx context.Context) (remote.Creds, error)
}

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
		b = SearchBytes
	}
	if t <= 0 {
		t = SearchTime
	}
	return &budget{bytes: b, deadline: time.Now().Add(t)}
}

func (b *budget) spent() bool { return b.bytes <= 0 || !time.Now().Before(b.deadline) }

// session is one call's use of a pooled connection.
type session struct {
	s      *Service
	a      *Account
	conn   *imap.Conn
	c      *imapclient.Client
	broken bool

	folders *folderList // listed once per call

	// selected is the folder selected in this call ("" none known) and
	// uidValidity its UIDVALIDITY.
	selected    string
	uidValidity uint32
}

// with runs fn on a connection of the account's pool and gives it back,
// broken after an IO or protocol failure or when the budget ran out.
func (s *Service) with(ctx context.Context, a *Account, fn func(x *session) error) error {
	if a == nil || a.IMAP == nil {
		return errors.New("mail: account without IMAP settings")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	conn, release, err := s.Pool.Get(ctx, a.ID, a.IMAP)
	if err != nil {
		return poolErr(ctx, err)
	}
	stop := conn.Watch(ctx)
	x := &session{s: s, a: a, conn: conn, c: conn.Client()}
	defer func() {
		cancelled := !stop()
		release(x.broken || cancelled || conn.Closed() || conn.TooMuch())
	}()
	err = fn(x)
	if err != nil && ctx.Err() != nil {
		// The connection was closed because the caller gave up.
		x.broken = true
		return ctx.Err()
	}
	return err
}

// poolErr maps a failure to get a connection.
func poolErr(ctx context.Context, err error) error {
	var re *remote.Error
	switch {
	case errors.As(err, &re):
		return &unavailableError{re: re}
	case errors.Is(err, imap.ErrPoolClosed):
		return &unavailableError{re: remote.Fail(remote.CodeConnect, "the connection pool is closed")}
	case ctx.Err() != nil:
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%w: %w", ErrBusy, ctx.Err())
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
			return ErrExists
		case goimap.ResponseCodeNonExistent, goimap.ResponseCodeTryCreate:
			return ErrNotFound
		case goimap.ResponseCodeNoPerm:
			return ErrForbidden
		case goimap.ResponseCodeOverQuota:
			return ErrOverQuota
		case goimap.ResponseCodeTooBig, goimap.ResponseCodeLimit:
			return ErrTooLarge
		}
		return &ServerError{Text: x.conn.Err(err).Detail}
	}
	x.broken = true
	return &unavailableError{re: x.conn.Err(err)}
}

// accountAddr is the account's address lowercased.
func (a *Account) accountAddr() string { return strings.ToLower(strings.TrimSpace(a.Address)) }

// composeErr turns compose's input errors into this package's.
func composeErr(err error) error {
	var ce *compose.InvalidError
	if errors.As(err, &ce) {
		return &InvalidError{Msg: ce.Msg}
	}
	return err
}
