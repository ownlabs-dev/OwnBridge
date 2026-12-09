// Package smtp submits messages to a remote SMTP server (implicit TLS on
// 465 or STARTTLS on 587, never plain) and tests a submission account.
package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
)

// Bounds of a submission connection (tests may shorten them).
var (
	// ControlBytes is what the server may send in total: SMTP answers are
	// short lines; this only stops a server that sends endlessly.
	ControlBytes int64 = 1 << 20
	// IdleTimeout ends a connection on which nothing moved for so long.
	IdleTimeout = 5 * time.Minute
	// Timeout bounds connecting, TLS and signing in.
	Timeout = 30 * time.Second
	// LocalName is the name given in EHLO. Submission servers do not check
	// it; a fixed name tells nothing about the server OwnBridge runs on.
	LocalName = "localhost"
)

// errNoStartTLS is go-smtp's text when EHLO does not list STARTTLS
// (the library has no error value for it).
const errNoStartTLS = "smtp: server doesn't support STARTTLS"

// SendError is a failed submission. Msg is cleaned (no password, no user
// name) and may be shown.
type SendError struct {
	Temporary bool   // trying again later may work (4xx, connection problems)
	Code      int    // SMTP reply code, 0 when the server did not answer one
	Msg       string // cleaned server text or a fixed sentence
	Reason    string // stable remote.Code* value: auth, connect, tls, protocol, …
}

func (e *SendError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("the mail server refused the message (%d): %s", e.Code, e.Msg)
	}
	return "sending failed: " + e.Msg
}

// session is a signed-in submission connection.
type session struct {
	c    *gosmtp.Client
	lc   *netguard.LimitConn
	cert *remote.CertInfo
	stop func() bool
}

func (s *session) close() {
	s.stop()
	s.c.Close()
}

// connect dials through the guard, speaks implicit TLS or STARTTLS
// (refused when not offered), verifies or pins the certificate and signs
// in with AUTH PLAIN or LOGIN. ctx ends the connection at any time.
func connect(ctx context.Context, guard netguard.Policy, creds remote.Creds) (*session, *remote.Error) {
	creds.Host = remote.NormalizeHost(creds.Host)
	if err := creds.Validate(); err != nil {
		return nil, remote.Fail(remote.CodeProtocol, err.Error())
	}
	secrets := []string{creds.Password, creds.Username}
	cctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()

	raw, err := guard.Dial(cctx, "tcp", creds.Addr())
	if err != nil {
		return nil, remote.Classify(err, nil, remote.CodeConnect, secrets...)
	}
	lc := netguard.NewLimitConn(raw, ControlBytes, IdleTimeout)
	stopSetup := context.AfterFunc(cctx, func() { lc.Close() })
	fail := func(e *remote.Error) (*session, *remote.Error) {
		stopSetup()
		lc.Close()
		if cctx.Err() != nil && e.Code != remote.CodeCertPinMismatch && e.Code != remote.CodeCertUntrusted {
			return nil, remote.Classify(cctx.Err(), nil, remote.CodeTimeout)
		}
		return nil, e
	}

	conf, hs := remote.NewTLS(creds.Host, creds.Pin, guard.RootCAs)
	var c *gosmtp.Client
	if creds.TLS == remote.TLSImplicit {
		tc := tls.Client(lc, conf)
		if err := tc.HandshakeContext(cctx); err != nil {
			return fail(remote.Classify(err, hs, remote.CodeTLS, secrets...))
		}
		c = gosmtp.NewClient(tc)
	} else {
		c, err = gosmtp.NewClientStartTLS(lc, conf)
		if err != nil {
			if err.Error() == errNoStartTLS {
				return fail(remote.Fail(remote.CodeStartTLSMissing, "the server does not offer encryption (STARTTLS)"))
			}
			return fail(classify(err, hs, secrets))
		}
	}
	// The library's debug output is never set: it would log AUTH.
	c.CommandTimeout = IdleTimeout
	if err := c.Hello(LocalName); err != nil {
		c.Close()
		return fail(classify(err, hs, secrets))
	}
	// NOOP makes the greeting, EHLO and (after STARTTLS) the handshake
	// happen now, so their failures are not taken for sign-in failures.
	if err := c.Noop(); err != nil {
		c.Close()
		return fail(classify(err, hs, secrets))
	}
	var auth sasl.Client
	switch {
	case c.SupportsAuth("PLAIN"):
		auth = sasl.NewPlainClient("", creds.Username, creds.Password)
	case c.SupportsAuth("LOGIN"):
		auth = sasl.NewLoginClient(creds.Username, creds.Password)
	default:
		c.Close()
		return fail(remote.Fail(remote.CodeAuth, "the server offers no supported way to sign in"))
	}
	if err := c.Auth(auth); err != nil {
		c.Close()
		var se *gosmtp.SMTPError
		if errors.As(err, &se) {
			return fail(remote.Fail(remote.CodeAuth, se.Message, secrets...))
		}
		return fail(classify(err, hs, secrets))
	}
	stopSetup()
	// From now on the caller's ctx ends the connection.
	stop := context.AfterFunc(ctx, func() { lc.Close() })
	return &session{c: c, lc: lc, cert: hs.Cert(), stop: stop}, nil
}

// classify maps errors of greeting, EHLO and TLS.
func classify(err error, hs *remote.Handshake, secrets []string) *remote.Error {
	var se *gosmtp.SMTPError
	if errors.As(err, &se) {
		return remote.Fail(remote.CodeProtocol, se.Message, secrets...)
	}
	return remote.Classify(err, hs, remote.CodeConnect, secrets...)
}

// Send submits msg from from to rcpt. Errors are *SendError.
func Send(ctx context.Context, guard netguard.Policy, creds remote.Creds, from string, rcpt []string, msg io.Reader) error {
	if len(rcpt) == 0 {
		return &SendError{Msg: "there are no recipients", Reason: remote.CodeProtocol}
	}
	secrets := []string{creds.Password, creds.Username}
	s, e := connect(ctx, guard, creds)
	if e != nil {
		return &SendError{Temporary: temporary(e.Code), Msg: e.Detail, Reason: e.Code}
	}
	defer s.close()
	if err := s.c.SendMail(from, rcpt, msg); err != nil {
		return sendErr(err, s, secrets)
	}
	s.c.Quit()
	return nil
}

func sendErr(err error, s *session, secrets []string) *SendError {
	var se *gosmtp.SMTPError
	if errors.As(err, &se) {
		return &SendError{Temporary: se.Temporary(), Code: se.Code, Msg: remote.Clean(se.Message, secrets...), Reason: remote.CodeProtocol}
	}
	if s.lc.TooMuch() {
		return &SendError{Msg: netguard.ErrTooMuch.Error(), Reason: remote.CodeTooLarge}
	}
	e := remote.Classify(err, nil, remote.CodeConnect, secrets...)
	if strings.HasPrefix(err.Error(), "smtp: ") && e.Code == remote.CodeConnect {
		// A refusal of the library itself (e.g. a line break in an
		// address): trying again does not help.
		return &SendError{Msg: e.Detail, Reason: remote.CodeProtocol}
	}
	return &SendError{Temporary: temporary(e.Code), Msg: e.Detail, Reason: e.Code}
}

// temporary tells whether a failure with this code may pass by itself.
func temporary(code string) bool {
	switch code {
	case remote.CodeConnect, remote.CodeTimeout, remote.CodeDNS:
		return true
	}
	return false
}

// Test connects, signs in and says QUIT, without sending anything.
func Test(ctx context.Context, guard netguard.Policy, creds remote.Creds) remote.TestResult {
	s, e := connect(ctx, guard, creds)
	if e != nil {
		return remote.Result(e)
	}
	defer s.close()
	s.c.Quit()
	return remote.TestResult{OK: true, Code: remote.CodeOK, Cert: s.cert}
}
