// Package jmapdriver is the JMAP driver of internal/mail: list folders,
// search, read, organise, keep drafts and send on a remote account's JMAP
// server (RFC 8620, RFC 8621 with submission, identities and the
// vacation response, RFC 9425 quotas), through internal/remote/jmap.
//
// Its tools look the same as the IMAP driver's: folders are the
// mailboxes with their roles and names with "/" between levels (the inbox
// is "INBOX"), messages are read from their raw form (the Email's blob)
// with msgtext, and errors map to the same mail errors. Where JMAP works
// differently:
//
//   - Message ids are "<account address>/j/<Email id>" (ids.go). JMAP keeps
//     an Email's id when it moves or its mailbox is renamed, so moves map
//     every id to itself.
//   - A search without a folder is one query sorted by arrival across all
//     folders (Capabilities.CrossFolderSort), not folder by folder.
//   - Copying imports the message's blob again into the target mailbox
//     (Email/import): a separate message with its own id, as an IMAP COPY
//     makes. Email/copy only copies between accounts.
//   - Sending stores the message in the drafts mailbox and submits it
//     (EmailSubmission/set); on success the server moves it to the sent
//     mailbox. There is no separate sent copy, so Account.SentCopy "auto"
//     and "on" mean the same; "off" removes the copy after sending.
//   - The out-of-office reply is the VacationResponse; JMAP has no
//     interval between replies to the same sender (Days).
//
// Everything a server sends is untrusted: the jmap client caps every
// answer and download, ids and names are checked before use, and
// messages are parsed by msgtext with its bounds.
package jmapdriver

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/autodetect"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/jmap"
)

func invalid(format string, args ...any) error { return mail.Invalid(format, args...) }

// Service does mail operations on JMAP accounts. Signed-in clients are
// kept per account (their HTTP connections are reused); a client is
// replaced when the account's address, user, secret or pin changed.
type Service struct {
	Guard netguard.Policy
	// Now is the clock; nil means time.Now.
	Now func() time.Time

	mu      sync.Mutex
	clients map[string]*cachedClient
}

// Bounds of the client cache.
const (
	maxClients  = 256
	clientIdle  = 15 * time.Minute
	tidyTimeout = 30 * time.Second
)

type cachedClient struct {
	key  [32]byte
	c    *jmap.Client
	used time.Time
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

var _ mail.Driver = (*Service)(nil)

// Creds are the JMAP credentials of an account whose session address is
// sessionURL, signing in as c says (Endpoint.Username, Password, Pin).
// Providers that take only API tokens (autodetect.JMAPBearer) sign in
// with the password as a bearer token, every other with Basic.
func Creds(sessionURL string, c remote.Creds) jmap.Creds {
	jc := jmap.Creds{URL: sessionURL, Auth: jmap.AuthBasic, Username: c.Username, Secret: c.Password, Pin: c.Pin}
	if u, err := url.Parse(sessionURL); err == nil && autodetect.JMAPBearer(u.Hostname(), c.Password) {
		jc.Auth = jmap.AuthBearer
	}
	return jc
}

// Forget drops the signed-in client of an account (its settings changed
// or it was deleted).
func (s *Service) Forget(accountID string) {
	s.mu.Lock()
	delete(s.clients, accountID)
	s.mu.Unlock()
}

// client returns a signed-in client for a, connecting when there is none
// for these credentials.
func (s *Service) client(ctx context.Context, a *mail.Account) (*jmap.Client, error) {
	if a == nil || a.JMAP == nil || a.JMAPURL == "" {
		return nil, errors.New("mail: account without JMAP settings")
	}
	rc, err := a.JMAP(ctx)
	if err != nil {
		// The password could not be opened: not the server's fault.
		return nil, err
	}
	creds := Creds(a.JMAPURL, rc)
	key := sha256.Sum256([]byte(strings.Join([]string{creds.URL, creds.Auth, creds.Username, creds.Secret, creds.Pin}, "\x00")))
	now := time.Now()
	s.mu.Lock()
	if cc := s.clients[a.ID]; cc != nil && cc.key == key && now.Sub(cc.used) < clientIdle {
		cc.used = now
		s.mu.Unlock()
		return cc.c, nil
	}
	s.mu.Unlock()
	c, err := jmap.Connect(ctx, s.Guard, creds)
	if err != nil {
		return nil, mapErr(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.clients == nil {
		s.clients = map[string]*cachedClient{}
	}
	for id, cc := range s.clients {
		if now.Sub(cc.used) >= clientIdle {
			delete(s.clients, id)
		}
	}
	if len(s.clients) >= maxClients {
		var oldest string
		for id, cc := range s.clients {
			if oldest == "" || cc.used.Before(s.clients[oldest].used) {
				oldest = id
			}
		}
		delete(s.clients, oldest)
	}
	s.clients[a.ID] = &cachedClient{key: key, c: c, used: now}
	return c, nil
}

// session is one call's use of an account's client.
type session struct {
	s    *Service
	a    *mail.Account
	c    *jmap.Client
	acct string // the JMAP account id of the mail

	boxes *boxList // listed once per call
}

// with runs fn with a signed-in client of a. A refused sign-in drops the
// client, so the next call signs in again.
func (s *Service) with(ctx context.Context, a *mail.Account, fn func(x *session) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, err := s.client(ctx, a)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	}
	acct := c.Session().MailAccount()
	if acct == "" {
		return mail.Unavailable(remote.Fail(remote.CodeNotFound, "the server offers no mail for this account"))
	}
	x := &session{s: s, a: a, c: c, acct: acct}
	err = fn(x)
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if remote.Code(err) == remote.CodeAuth {
		s.Forget(a.ID)
	}
	return err
}

// mapErr turns an error of the jmap client into mail's. Server text
// (already cleaned by the client) is kept only in *mail.ServerError and
// behind ErrUnavailable.
func mapErr(err error) error {
	if err == nil {
		return nil
	}
	var se *jmap.SetError
	var me *jmap.MethodError
	var rq *jmap.RequestError
	var re *remote.Error
	switch {
	case errors.As(err, &se):
		return setErr(se)
	case errors.As(err, &me):
		switch me.Type {
		case jmap.ErrForbidden, jmap.ErrAccountReadOnly:
			return mail.ErrForbidden
		case jmap.ErrRequestTooLarge:
			return mail.ErrTooLarge
		case jmap.ErrServerUnavailable, jmap.ErrServerFail, jmap.ErrServerPartialFail,
			jmap.ErrAccountNotFound, jmap.ErrAccountNotSupportedByMethod, jmap.ErrUnknownMethod:
			return mail.Unavailable(remote.Fail(remote.CodeProtocol, me.Error()))
		}
		return &mail.ServerError{Text: me.Error()}
	case errors.As(err, &rq):
		if rq.Type == jmap.ErrLimit {
			return mail.ErrTooLarge
		}
		return mail.Unavailable(&remote.Error{Code: remote.CodeProtocol, Detail: rq.Error()})
	case errors.As(err, &re):
		if re.Code == remote.CodeTooLarge {
			return mail.ErrTooLarge
		}
		return mail.Unavailable(re)
	}
	return err
}

// setErr maps the failure of one object of a /set or /import.
func setErr(e *jmap.SetError) error {
	switch e.Type {
	case jmap.SetNotFound:
		return mail.ErrNotFound
	case jmap.SetForbidden:
		return mail.ErrForbidden
	case jmap.SetOverQuota:
		return mail.ErrOverQuota
	case jmap.SetTooLarge:
		return mail.ErrTooLarge
	case jmap.SetAlreadyExists:
		return mail.ErrExists
	case jmap.SetMailboxHasChild:
		return invalid("this folder has folders inside it; delete those first")
	case jmap.SetTooManyKeywords:
		return invalid("the message has too many keywords for this mail server")
	}
	return &mail.ServerError{Text: e.Error()}
}
