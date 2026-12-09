package imapdriver

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"

	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword-42"
)

type quietLogger struct{}

func (quietLogger) Printf(string, ...any) {}
func (quietLogger) Println(...any)        {}

// plainSession hides APPENDUID and COPYUID, like a server without
// UIDPLUS.
type plainSession struct{ imapserver.Session }

func (s plainSession) Append(mailbox string, r goimap.LiteralReader, o *goimap.AppendOptions) (*goimap.AppendData, error) {
	_, err := s.Session.Append(mailbox, r, o)
	return nil, err
}

func (s plainSession) Copy(set goimap.NumSet, dest string) (*goimap.CopyData, error) {
	_, err := s.Session.Copy(set, dest)
	return nil, err
}

// otherUsers is the namespace of other users' folders the full test
// server announces (imapmemserver keeps them as ordinary folders).
const otherUsers = "Other Users/"

// nsSession is imapmemserver's session with other users' namespace.
type nsSession struct {
	*imapmemserver.UserSession
	user *imapmemserver.User
}

func (s *nsSession) Login(username, password string) error {
	if err := s.user.Login(username, password); err != nil {
		return err
	}
	s.UserSession = imapmemserver.NewUserSession(s.user)
	return nil
}

func (s *nsSession) Namespace() (*goimap.NamespaceData, error) {
	return &goimap.NamespaceData{
		Personal: []goimap.NamespaceDescriptor{{Delim: '/'}},
		Other:    []goimap.NamespaceDescriptor{{Prefix: otherUsers, Delim: '/'}},
	}, nil
}

type imapServer struct {
	cert remotetest.Cert
	port int
	user *imapmemserver.User
}

// startIMAP runs an in-memory IMAP server over TLS. full: MOVE, UIDPLUS
// and NAMESPACE (with other users' folders below "Other Users/");
// otherwise plain IMAP4rev1 without them (and without APPENDUID and
// COPYUID).
func startIMAP(t *testing.T, full bool, folders ...string) *imapServer {
	t.Helper()
	ts := &imapServer{cert: remotetest.SelfSigned(t)}
	mem := imapmemserver.New()
	ts.user = imapmemserver.NewUser(testUser, testPass)
	for _, f := range append([]string{"INBOX"}, folders...) {
		if err := ts.user.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(ts.user)
	caps := goimap.CapSet{goimap.CapIMAP4rev1: {}}
	if full {
		caps[goimap.CapNamespace] = struct{}{}
		caps[goimap.CapUIDPlus] = struct{}{}
		caps[goimap.CapMove] = struct{}{}
	}
	opts := &imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			if full {
				return &nsSession{user: ts.user}, nil, nil
			}
			return plainSession{mem.NewSession()}, nil, nil
		},
		Caps:   caps,
		Logger: quietLogger{},
	}
	ln, err := tls.Listen("tcp", "127.0.0.1:0", ts.cert.ServerTLS())
	if err != nil {
		t.Fatal(err)
	}
	srv := imapserver.New(opts)
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	ts.port = remotetest.Port(t, ln)
	return ts
}

func (ts *imapServer) creds() remote.Creds {
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: ts.port, TLS: remote.TLSImplicit, Username: testUser},
		Password: testPass,
		Pin:      ts.cert.Fingerprint,
	}
}

// add stores a message directly in the server and returns its UID.
func (ts *imapServer) add(t *testing.T, folder, raw string, at time.Time, flags ...goimap.Flag) uint32 {
	t.Helper()
	raw = strings.ReplaceAll(raw, "\n", "\r\n")
	data, err := ts.user.Append(folder, bytes.NewReader([]byte(raw)), &goimap.AppendOptions{Time: at, Flags: flags})
	if err != nil {
		t.Fatal(err)
	}
	return uint32(data.UID)
}

func (ts *imapServer) count(t *testing.T, folder string) int {
	t.Helper()
	st, err := ts.user.Status(folder, &goimap.StatusOptions{NumMessages: true})
	if err != nil {
		t.Fatal(err)
	}
	return int(*st.NumMessages)
}

// smtpBackend records what it gets.
type smtpBackend struct {
	mu  sync.Mutex
	got []smtpMail
}

type smtpMail struct {
	from string
	to   []string
	data string
}

func (b *smtpBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &smtpSession{b: b}, nil
}

func (b *smtpBackend) mails() []smtpMail {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]smtpMail(nil), b.got...)
}

type smtpSession struct {
	b      *smtpBackend
	authed bool
	from   string
	to     []string
}

func (s *smtpSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *smtpSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, user, pass string) error {
		if user == testUser && pass == testPass {
			s.authed = true
			return nil
		}
		// A careless server that repeats what it got.
		return &gosmtp.SMTPError{Code: 535, EnhancedCode: gosmtp.EnhancedCode{5, 7, 8}, Message: "bad login " + user + " / " + pass}
	}), nil
}

func (s *smtpSession) Mail(from string, _ *gosmtp.MailOptions) error {
	if !s.authed {
		return gosmtp.ErrAuthRequired
	}
	s.from = from
	return nil
}

func (s *smtpSession) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	s.to = append(s.to, to)
	return nil
}

func (s *smtpSession) Data(r io.Reader) error {
	body, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.b.mu.Lock()
	s.b.got = append(s.b.got, smtpMail{from: s.from, to: s.to, data: string(body)})
	s.b.mu.Unlock()
	return nil
}

func (s *smtpSession) Reset()        { s.from, s.to = "", nil }
func (s *smtpSession) Logout() error { return nil }

type smtpServer struct {
	cert remotetest.Cert
	port int
	be   *smtpBackend
}

func startSMTP(t *testing.T) *smtpServer {
	t.Helper()
	ts := &smtpServer{cert: remotetest.SelfSigned(t), be: &smtpBackend{}}
	srv := gosmtp.NewServer(ts.be)
	srv.Domain = "localhost"
	srv.ReadTimeout = 10 * time.Second
	srv.WriteTimeout = 10 * time.Second
	srv.ErrorLog = quietLogger{}
	srv.TLSConfig = ts.cert.ServerTLS()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(tls.NewListener(ln, srv.TLSConfig))
	t.Cleanup(func() { srv.Close() })
	ts.port = remotetest.Port(t, ln)
	return ts
}

func (ts *smtpServer) creds() remote.Creds {
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: ts.port, TLS: remote.TLSImplicit, Username: testUser},
		Password: testPass,
		Pin:      ts.cert.Fingerprint,
	}
}

// env is a service with an account on a test IMAP and SMTP server.
type env struct {
	imap *imapServer
	smtp *smtpServer
	svc  *Service
	acc  *mail.Account
}

var stdFolders = []string{"Sent", "Drafts", "Trash", "Junk", "Archive"}

func newEnv(t *testing.T, full bool, folders ...string) *env {
	t.Helper()
	if len(folders) == 0 {
		folders = stdFolders
	}
	e := &env{imap: startIMAP(t, full, folders...), smtp: startSMTP(t)}
	pool := imap.NewPool(imap.Dialer{Guard: remotetest.Guard(), Timeout: 10 * time.Second})
	t.Cleanup(pool.Close)
	e.svc = &Service{Pool: pool, SMTPGuard: remotetest.Guard()}
	e.acc = &mail.Account{
		ID: "acc-1", Address: "Ann@Example.org", DisplayName: "Ann Example",
		Identities: []string{"Ann Work <ann@work.example>"}, SentCopy: mail.SentCopyAuto,
		IMAP: func(context.Context) (remote.Creds, error) { return e.imap.creds(), nil },
		SMTP: func(context.Context) (remote.Creds, error) { return e.smtp.creds(), nil },
	}
	return e
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return c
}

// noSecret fails when s contains the password.
func noSecret(t *testing.T, s string) {
	t.Helper()
	if strings.Contains(s, testPass) {
		t.Fatalf("password in %q", s)
	}
}

var day0 = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)

func plainMsg(from, to, subject, id, body string, extra ...string) string {
	h := "From: " + from + "\nTo: " + to + "\nSubject: " + subject + "\nDate: Sun, 1 Mar 2026 10:00:00 +0000\nMessage-ID: <" + id + ">\n"
	for _, x := range extra {
		h += x + "\n"
	}
	return h + "Content-Type: text/plain; charset=utf-8\n\n" + body + "\n"
}
