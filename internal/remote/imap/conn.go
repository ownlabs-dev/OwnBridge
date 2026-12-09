// Package imap opens signed-in IMAP connections to remote servers, pools
// them per account, finds the special folders and tests a connection.
// What is done with a connection (reading, moving, appending) lives in
// internal/mail; this package only bounds what a server may send.
package imap

import (
	"context"
	"crypto/tls"
	"errors"
	"sync"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// From ownmail internal/mail/transfer/remote.go and imap.go (67b3447),
// adapted: dialing through netguard, TLS from remote.NewTLS with
// pinning, AUTHENTICATE PLAIN before LOGIN, stable error codes, the
// connection is kept for a pool instead of one import job.

// Bounds of an IMAP connection (tests shorten them).
var (
	// ControlBytes is what the server may send for one step that is not a
	// message body (greeting, sign-in, LIST, STATUS, SELECT): far more
	// than real servers need, and a bound for a single huge response,
	// which the IMAP library would hold in memory whole.
	ControlBytes int64 = 16 << 20
	// IdleTimeout ends a connection on which nothing could be read or
	// written for so long.
	IdleTimeout = 5 * time.Minute
	// LogoutTimeout is how long Close waits for the answer to LOGOUT.
	LogoutTimeout = 5 * time.Second
	// DefaultTimeout bounds connecting and signing in when Dialer.Timeout
	// is 0.
	DefaultTimeout = 30 * time.Second
)

// Dialer opens IMAP connections.
type Dialer struct {
	Guard   netguard.Policy
	Timeout time.Duration // connecting and signing in; 0: DefaultTimeout
}

// Conn is a signed-in IMAP connection with a byte budget under it.
type Conn struct {
	c    *imapclient.Client
	lc   *netguard.LimitConn
	caps goimap.CapSet
	cert *remote.CertInfo
	user string

	closeOnce sync.Once
}

// Client is the underlying client. Before every command call Allow (or
// AllowControl) with what its answer may be.
func (c *Conn) Client() *imapclient.Client { return c.c }

// Caps are the capabilities after signing in (cached; the IMAP library
// asks the server again when it might have changed them).
func (c *Conn) Caps() goimap.CapSet { return c.caps }

// Cert is the certificate the server showed.
func (c *Conn) Cert() *remote.CertInfo { return c.cert }

// Allow lets the server send n more bytes for the next step (n < 0: no
// limit, never for answers that are held in memory).
func (c *Conn) Allow(n int64) { c.lc.Allow(n) }

// AllowControl grants ControlBytes for a step without message bodies.
func (c *Conn) AllowControl() { c.lc.Allow(ControlBytes) }

// TooMuch tells whether the server sent more than a step allowed (the
// connection is then broken).
func (c *Conn) TooMuch() bool { return c.lc.TooMuch() }

// Closed tells whether the connection has ended.
func (c *Conn) Closed() bool {
	select {
	case <-c.c.Closed():
		return true
	default:
		return false
	}
}

// Watch closes the connection when ctx ends before stop is called, so a
// cancelled request does not wait for a slow server.
func (c *Conn) Watch(ctx context.Context) (stop func() bool) {
	return context.AfterFunc(ctx, func() { c.c.Close() })
}

// Close says LOGOUT (waiting at most LogoutTimeout) and closes the
// connection.
func (c *Conn) Close() error {
	c.closeOnce.Do(func() {
		if !c.Closed() {
			c.lc.Allow(ControlBytes)
			done := make(chan struct{})
			go func() {
				c.c.Logout().Wait()
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(LogoutTimeout):
			}
		}
		c.c.Close()
	})
	return nil
}

// abort closes without LOGOUT (for broken connections).
func (c *Conn) abort() {
	c.closeOnce.Do(func() { c.c.Close() })
}

// Err turns a failed command into a *remote.Error: too_large when the
// budget ran out, protocol for an answer of the server (its text
// cleaned of the user name), connect when the connection broke.
func (c *Conn) Err(err error) *remote.Error {
	if err == nil {
		return nil
	}
	if c.TooMuch() {
		return &remote.Error{Code: remote.CodeTooLarge, Detail: netguard.ErrTooMuch.Error()}
	}
	var ie *goimap.Error
	if errors.As(err, &ie) {
		return remote.Fail(remote.CodeProtocol, ie.Text, c.user)
	}
	return remote.Classify(err, nil, remote.CodeConnect, c.user)
}

// Connect resolves and dials the server through the guard, speaks TLS
// (implicit) or STARTTLS (refused when the server does not offer it),
// verifies or pins the certificate and signs in with AUTHENTICATE PLAIN
// or, when the server does not offer it, LOGIN. There is no retry: one
// failed sign-in ends it, so a wrong password cannot lock the account at
// the provider. Errors are *remote.Error.
func (d Dialer) Connect(ctx context.Context, creds remote.Creds) (*Conn, error) {
	creds.Host = remote.NormalizeHost(creds.Host)
	if err := creds.Validate(); err != nil {
		return nil, remote.Fail(remote.CodeProtocol, err.Error())
	}
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	secrets := []string{creds.Password, creds.Username}

	raw, err := d.Guard.Dial(cctx, "tcp", creds.Addr())
	if err != nil {
		return nil, remote.Classify(err, nil, remote.CodeConnect, secrets...)
	}
	lc := netguard.NewLimitConn(raw, ControlBytes, IdleTimeout)
	// Until signed in, the end of cctx ends the connection, which ends
	// every blocked read below.
	stopConn := context.AfterFunc(cctx, func() { lc.Close() })
	fail := func(e *remote.Error) (*Conn, error) {
		stopConn()
		lc.Close()
		if cctx.Err() != nil && e.Code != remote.CodeCertPinMismatch && e.Code != remote.CodeCertUntrusted {
			return nil, remote.Classify(cctx.Err(), nil, remote.CodeTimeout)
		}
		return nil, e
	}

	conf, hs := remote.NewTLS(creds.Host, creds.Pin, d.Guard.RootCAs)
	// DebugWriter is never set: it would log the password.
	opts := &imapclient.Options{}
	var c *imapclient.Client
	if creds.TLS == remote.TLSImplicit {
		tc := tls.Client(lc, conf)
		if err := tc.HandshakeContext(cctx); err != nil {
			return fail(remote.Classify(err, hs, remote.CodeTLS, secrets...))
		}
		c = imapclient.New(tc, opts)
		if err := c.WaitGreeting(); err != nil {
			c.Close()
			return fail(remote.Classify(err, hs, remote.CodeProtocol, secrets...))
		}
	} else {
		opts.TLSConfig = conf
		c, err = imapclient.NewStartTLS(lc, opts)
		if err != nil {
			var ie *goimap.Error
			if errors.As(err, &ie) {
				return fail(remote.Fail(remote.CodeStartTLSMissing, "the server does not offer encryption (STARTTLS): "+ie.Text, secrets...))
			}
			return fail(remote.Classify(err, hs, remote.CodeTLS, secrets...))
		}
	}
	conn := &Conn{c: c, lc: lc, cert: hs.Cert(), user: creds.Username}

	if c.State() == goimap.ConnStateNotAuthenticated {
		if err := signIn(c, creds); err != nil {
			c.Close()
			var ie *goimap.Error
			if errors.As(err, &ie) {
				return fail(remote.Fail(remote.CodeAuth, ie.Text, secrets...))
			}
			var re *remote.Error
			if errors.As(err, &re) {
				return fail(re)
			}
			return fail(remote.Classify(err, hs, remote.CodeConnect, secrets...))
		}
	}
	conn.caps = c.Caps()
	if conn.caps == nil {
		c.Close()
		return fail(remote.Fail(remote.CodeProtocol, "the server did not list its capabilities"))
	}
	if !stopConn() {
		// cctx ended just now and closed the connection.
		c.Close()
		return nil, remote.Classify(context.DeadlineExceeded, nil, remote.CodeTimeout)
	}
	lc.Allow(ControlBytes)
	return conn, nil
}

// signIn uses AUTHENTICATE PLAIN when offered, else LOGIN unless the
// server disabled it. Both run only over TLS (Connect never signs in on
// a plain connection).
func signIn(c *imapclient.Client, creds remote.Creds) error {
	caps := c.Caps()
	switch {
	case caps.Has(goimap.AuthCap("PLAIN")):
		return c.Authenticate(sasl.NewPlainClient("", creds.Username, creds.Password))
	case !caps.Has(goimap.CapLoginDisabled):
		return c.Login(creds.Username, creds.Password).Wait()
	default:
		return remote.Fail(remote.CodeAuth, "the server offers no supported way to sign in")
	}
}
