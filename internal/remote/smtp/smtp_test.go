package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
)

type backend struct {
	mu   sync.Mutex
	got  []string // "from|to,to|body"
	deny string   // recipient refused with 450
}

func (b *backend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) { return &session2{b: b}, nil }

type session2 struct {
	b      *backend
	authed bool
	from   string
	to     []string
}

func (s *session2) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *session2) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, pass string) error {
		if user == testUser && pass == testPass {
			s.authed = true
			return nil
		}
		// A careless server that repeats what it got.
		return &gosmtp.SMTPError{Code: 535, EnhancedCode: gosmtp.EnhancedCode{5, 7, 8}, Message: "bad login " + user + " / " + pass}
	}), nil
}

func (s *session2) Mail(from string, _ *gosmtp.MailOptions) error {
	if !s.authed {
		return gosmtp.ErrAuthRequired
	}
	s.from = from
	return nil
}

func (s *session2) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	if to == s.b.deny {
		return &gosmtp.SMTPError{Code: 450, EnhancedCode: gosmtp.EnhancedCode{4, 2, 0}, Message: "mailbox busy"}
	}
	s.to = append(s.to, to)
	return nil
}

func (s *session2) Data(r io.Reader) error {
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.b.mu.Lock()
	s.b.got = append(s.b.got, s.from+"|"+strings.Join(s.to, ",")+"|"+string(body))
	s.b.mu.Unlock()
	return nil
}

func (s *session2) Reset()        { s.from, s.to = "", nil }
func (s *session2) Logout() error { return nil }

type testServer struct {
	cert remotetest.Cert
	port int
	be   *backend
}

// startServer runs a submission server: implicit TLS, STARTTLS, or
// plain without STARTTLS.
func startServer(t *testing.T, mode string) *testServer {
	t.Helper()
	ts := &testServer{cert: remotetest.SelfSigned(t), be: &backend{}}
	srv := gosmtp.NewServer(ts.be)
	srv.Domain = "localhost"
	srv.ReadTimeout = 10 * time.Second
	srv.WriteTimeout = 10 * time.Second
	srv.ErrorLog = nopLogger{}
	var ln net.Listener
	var err error
	ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	switch mode {
	case remote.TLSImplicit:
		srv.TLSConfig = ts.cert.ServerTLS()
		go srv.Serve(tls.NewListener(ln, srv.TLSConfig))
	case remote.TLSStartTLS:
		srv.TLSConfig = ts.cert.ServerTLS()
		go srv.Serve(ln)
	default:
		srv.AllowInsecureAuth = true
		go srv.Serve(ln)
	}
	t.Cleanup(func() { srv.Close() })
	ts.port = remotetest.Port(t, ln)
	return ts
}

type nopLogger struct{}

func (nopLogger) Printf(string, ...any) {}
func (nopLogger) Println(...any)        {}

func (ts *testServer) creds(mode string) remote.Creds {
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: ts.port, TLS: mode, Username: testUser},
		Password: testPass,
		Pin:      ts.cert.Fingerprint,
	}
}

func noSecret(t *testing.T, s string) {
	t.Helper()
	if strings.Contains(s, testPass) || strings.Contains(s, testUser) {
		t.Fatalf("secret in %q", s)
	}
}

func TestSendAndTest(t *testing.T) {
	for _, mode := range []string{remote.TLSImplicit, remote.TLSStartTLS} {
		t.Run(mode, func(t *testing.T) {
			ts := startServer(t, mode)
			r := Test(context.Background(), remotetest.Guard(), ts.creds(mode))
			if !r.OK || r.Cert == nil || r.Cert.Fingerprint != ts.cert.Fingerprint {
				t.Fatalf("test = %+v", r)
			}
			msg := "From: ann@example.org\r\nTo: bob@example.net\r\nSubject: hi\r\n\r\nHello\r\n"
			err := Send(context.Background(), remotetest.Guard(), ts.creds(mode), "ann@example.org",
				[]string{"bob@example.net", "carl@example.net"}, strings.NewReader(msg))
			if err != nil {
				t.Fatal(err)
			}
			ts.be.mu.Lock()
			defer ts.be.mu.Unlock()
			if len(ts.be.got) != 1 || !strings.HasPrefix(ts.be.got[0], "ann@example.org|bob@example.net,carl@example.net|From:") {
				t.Fatalf("got %q", ts.be.got)
			}
		})
	}
}

func TestAuthFailure(t *testing.T) {
	for _, mode := range []string{remote.TLSImplicit, remote.TLSStartTLS} {
		ts := startServer(t, mode)
		c := ts.creds(mode)
		c.Password = "wrong" + testPass
		r := Test(context.Background(), remotetest.Guard(), c)
		if r.OK || r.Code != remote.CodeAuth {
			t.Fatalf("%s: test = %+v", mode, r)
		}
		if strings.Contains(r.Detail, c.Password) || strings.Contains(r.Detail, testUser) || !strings.Contains(r.Detail, "***") {
			t.Fatalf("detail = %q", r.Detail)
		}
		err := Send(context.Background(), remotetest.Guard(), c, "a@b.c", []string{"d@e.f"}, strings.NewReader("x"))
		var se *SendError
		if !errors.As(err, &se) || se.Reason != remote.CodeAuth || se.Temporary {
			t.Fatalf("err = %#v", err)
		}
		if strings.Contains(err.Error(), c.Password) || strings.Contains(err.Error(), testUser) {
			t.Fatalf("secret in %q", err.Error())
		}
	}
}

func TestRecipientRefused(t *testing.T) {
	ts := startServer(t, remote.TLSImplicit)
	ts.be.deny = "busy@example.net"
	err := Send(context.Background(), remotetest.Guard(), ts.creds(remote.TLSImplicit), "ann@example.org",
		[]string{"busy@example.net"}, strings.NewReader("x\r\n"))
	var se *SendError
	if !errors.As(err, &se) || se.Code != 450 || !se.Temporary || se.Msg != "mailbox busy" {
		t.Fatalf("err = %#v", err)
	}
}

func TestStartTLSMissing(t *testing.T) {
	ts := startServer(t, "")
	r := Test(context.Background(), remotetest.Guard(), ts.creds(remote.TLSStartTLS))
	if r.Code != remote.CodeStartTLSMissing {
		t.Fatalf("test = %+v", r)
	}
}

func TestCertificates(t *testing.T) {
	ts := startServer(t, remote.TLSStartTLS)
	c := ts.creds(remote.TLSStartTLS)
	c.Pin = ""
	r := Test(context.Background(), remotetest.Guard(), c)
	if r.Code != remote.CodeCertUntrusted || r.Cert == nil || r.Cert.Fingerprint != ts.cert.Fingerprint {
		t.Fatalf("untrusted: %+v", r)
	}
	c.Pin = strings.Repeat("0", 64)
	r = Test(context.Background(), remotetest.Guard(), c)
	if r.Code != remote.CodeCertPinMismatch || r.Cert == nil {
		t.Fatalf("mismatch: %+v", r)
	}
	g := remotetest.Guard()
	g.RootCAs = ts.cert.Pool
	c.Pin = ""
	if r = Test(context.Background(), g, c); !r.OK || !r.Cert.Trusted {
		t.Fatalf("trusted: %+v", r)
	}
}

func TestBlocked(t *testing.T) {
	ts := startServer(t, remote.TLSImplicit)
	err := Send(context.Background(), netguard.Policy{}, ts.creds(remote.TLSImplicit), "a@b.c", []string{"d@e.f"}, bytes.NewReader(nil))
	var se *SendError
	if !errors.As(err, &se) || se.Reason != remote.CodeBlockedAddress {
		t.Fatalf("err = %#v", err)
	}
	noSecret(t, err.Error())
}
