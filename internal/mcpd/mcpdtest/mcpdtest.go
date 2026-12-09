// Package mcpdtest has helpers for tests of the MCP endpoint and OAuth: a
// control service on an in-memory store with users, accounts, spaces and
// access tokens, an in-memory IMAP server and an SMTP submission server on
// 127.0.0.1, and an MCP client.
package mcpdtest

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
	"github.com/emersion/go-sasl"
	gosmtp "github.com/emersion/go-smtp"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/ownlabs-dev/ablage/memstore"
	"github.com/ownlabs-dev/sesam/v2"

	"github.com/ownlabs-dev/ownbridge/internal/bridge"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mail"
	"github.com/ownlabs-dev/ownbridge/internal/mail/imapdriver"
	"github.com/ownlabs-dev/ownbridge/internal/remote/imap"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// Password is the password of every account on the test servers; tests
// check it never shows up where it must not.
const Password = "S3cret-Account-Pa55word"

// UserPassword is the sign-in password of every user.
const UserPassword = "correct horse battery"

// Env is a control service with what tests need around it.
type Env struct {
	T        testing.TB
	Store    *store.Store
	Control  *control.Service
	Mail     *imapdriver.Service
	Accounts *bridge.Accounts
	Sender   *bridge.Sender

	admin control.Actor
}

// New sets up the service with plugins (the OAuth server) on its sesam
// instance and the first user, admin@example.com.
func New(t testing.TB, publicURL string, plugins ...sesam.Plugin) *Env {
	t.Helper()
	st, err := store.New(memstore.New())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := control.New(context.Background(), control.Config{Store: st, Secrets: secrets.NewRandom(), PublicURL: publicURL, AuthPlugins: plugins})
	if err != nil {
		t.Fatal(err)
	}
	guard := remotetest.Guard()
	pool := imap.NewPool(imap.Dialer{Guard: guard})
	t.Cleanup(pool.Close)
	e := &Env{T: t, Store: st, Control: svc, Mail: &imapdriver.Service{Pool: pool, SMTPGuard: guard}}
	e.Accounts = &bridge.Accounts{Control: svc, Guard: guard, Pool: pool, Drivers: map[string]mail.Driver{mail.ProtocolIMAP: e.Mail}}
	svc.OnAccountChanged(e.Accounts.Forget)
	e.Sender = &bridge.Sender{Accounts: e.Accounts}
	svc.SetSender(e.Sender)
	_, secret, err := svc.Setup(context.Background(), svc.SetupCode(), control.Credentials{Email: "admin@example.com", Password: UserPassword, ClientIP: "192.0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	e.admin = e.Actor(secret)
	return e
}

// Admin is the first user.
func (e *Env) Admin() control.Actor { return e.admin }

// Actor is the user of a session secret.
func (e *Env) Actor(secret string) control.Actor {
	e.T.Helper()
	a, err := e.Control.SessionActor(context.Background(), secret)
	if err != nil {
		e.T.Fatal(err)
	}
	return a
}

// User creates another user and signs them in: their actor and session
// secret.
func (e *Env) User(email string) (control.Actor, string) {
	e.T.Helper()
	ctx := context.Background()
	if _, err := e.Control.CreateUser(ctx, e.admin, email, UserPassword, false); err != nil {
		e.T.Fatal(err)
	}
	_, secret, err := e.Control.SignIn(ctx, control.Credentials{Email: email, Password: UserPassword, ClientIP: "192.0.2.2"})
	if err != nil {
		e.T.Fatal(err)
	}
	return e.Actor(secret), secret
}

// SignIn signs a user in again and returns the session secret.
func (e *Env) SignIn(email string) string {
	e.T.Helper()
	_, secret, err := e.Control.SignIn(context.Background(), control.Credentials{Email: email, Password: UserPassword, ClientIP: "192.0.2.3"})
	if err != nil {
		e.T.Fatal(err)
	}
	return secret
}

// Servers are where an account's mail is; nil fields get unreachable
// addresses.
type Servers struct {
	IMAP   *IMAPServer
	SMTP   *SMTPServer
	CalDAV *CalDAVServer
}

// Account adds an account of address for a, on the servers.
func (e *Env) Account(a control.Actor, address string, srv Servers, identities ...string) control.Account {
	e.T.Helper()
	pw := Password
	in := control.AccountInput{Name: address, Address: address,
		IMAP:      control.EndpointInput{Host: "127.0.0.1", Port: 9, TLS: "tls", User: address},
		SMTP:      control.EndpointInput{Host: "127.0.0.1", Port: 9, TLS: "tls", User: address},
		Passwords: control.PasswordsInput{IMAP: &pw}, SentCopy: control.SentCopyOn}
	if srv.IMAP != nil {
		in.IMAP.Port, in.Pins.IMAP = srv.IMAP.Port, srv.IMAP.Cert.Fingerprint
		srv.IMAP.AddUser(e.T, address)
	}
	if srv.SMTP != nil {
		in.SMTP.Port, in.Pins.SMTP = srv.SMTP.Port, srv.SMTP.Cert.Fingerprint
	}
	if srv.CalDAV != nil {
		in.DAV = control.DAVInput{CalendarURL: srv.CalDAV.URL, User: address}
		in.Pins.DAV = srv.CalDAV.Cert.Fingerprint
	}
	for _, id := range identities {
		in.Identities = append(in.Identities, control.Identity{Address: id})
	}
	acc, err := e.Control.CreateAccount(context.Background(), a, in)
	if err != nil {
		e.T.Fatal(err)
	}
	return acc
}

// AccountSpace returns an account's own space with its rights set.
func (e *Env) AccountSpace(a control.Actor, acc control.Account, rights control.SpaceAccount) control.Space {
	e.T.Helper()
	ctx := context.Background()
	in, err := e.Control.SpaceInput(ctx, a, acc.SpaceID)
	if err != nil {
		e.T.Fatal(err)
	}
	rights.AccountID = acc.ID
	in.Accounts = []control.SpaceAccount{fill(rights)}
	sp, err := e.Control.UpdateSpace(ctx, a, acc.SpaceID, in)
	if err != nil {
		e.T.Fatal(err)
	}
	return sp
}

// Space creates a custom space with the accounts and their rights; the
// first is the default account.
func (e *Env) Space(a control.Actor, name string, accounts ...control.SpaceAccount) control.Space {
	e.T.Helper()
	for i := range accounts {
		accounts[i] = fill(accounts[i])
	}
	sp, err := e.Control.CreateSpace(context.Background(), a, control.SpaceInput{Name: name, Accounts: accounts})
	if err != nil {
		e.T.Fatal(err)
	}
	return sp
}

func fill(r control.SpaceAccount) control.SpaceAccount {
	if r.SendPolicy == "" {
		r.SendPolicy = control.PolicyAllowlist
	}
	if r.Calendar == "" {
		r.Calendar = control.RightNone
	}
	if r.Contacts == "" {
		r.Contacts = control.RightNone
	}
	return r
}

// Token makes an access token to a space.
func (e *Env) Token(a control.Actor, spaceID string, readOnly, noSend bool) string {
	e.T.Helper()
	na, err := e.Control.CreateAccess(context.Background(), a, spaceID, control.AccessInput{Name: "test program", ReadOnly: readOnly, NoSend: noSend})
	if err != nil {
		e.T.Fatal(err)
	}
	return na.Token
}

// ---- MCP client ----

// Bearer adds a token to every request.
type Bearer struct {
	Token string
	Base  http.RoundTripper
}

func (b Bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if b.Token != "" {
		r.Header.Set("Authorization", "Bearer "+b.Token)
	}
	base := b.Base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(r)
}

// Connect connects an MCP client to endpoint with token.
func Connect(t testing.TB, endpoint, token string) (*sdk.ClientSession, error) {
	t.Helper()
	c := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &sdk.StreamableClientTransport{
		Endpoint: endpoint, HTTPClient: &http.Client{Transport: Bearer{Token: token}}, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() { cs.Close() })
	return cs, nil
}

// ---- IMAP ----

// IMAPServer is an in-memory IMAP server with implicit TLS on 127.0.0.1.
type IMAPServer struct {
	Port int
	Cert remotetest.Cert
	mem  *imapmemserver.Server

	mu    sync.Mutex
	users map[string]*imapmemserver.User
}

type quiet struct{}

func (quiet) Printf(string, ...any) {}
func (quiet) Println(...any)        {}

// StartIMAP runs the server until the test ends.
func StartIMAP(t testing.TB) *IMAPServer {
	t.Helper()
	s := &IMAPServer{Cert: remotetest.SelfSigned(t), mem: imapmemserver.New(), users: map[string]*imapmemserver.User{}}
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return s.mem.NewSession(), nil, nil
		},
		Caps:      goimap.CapSet{goimap.CapIMAP4rev1: {}, goimap.CapNamespace: {}, goimap.CapMove: {}, goimap.CapUIDPlus: {}},
		TLSConfig: remotetestTLS(s.Cert),
		Logger:    quiet{},
	})
	ln, err := tls.Listen("tcp", "127.0.0.1:0", remotetestTLS(s.Cert))
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	s.Port = remotetest.Port(t, ln)
	return s
}

func remotetestTLS(c remotetest.Cert) *tls.Config { return c.ServerTLS() }

// AddUser adds a mailbox for address with INBOX, Sent, Drafts and Trash.
func (s *IMAPServer) AddUser(t testing.TB, address string) {
	t.Helper()
	u := imapmemserver.NewUser(address, Password)
	for _, f := range []string{"INBOX", "Sent", "Drafts", "Trash"} {
		if err := u.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	s.mem.AddUser(u)
	s.mu.Lock()
	s.users[address] = u
	s.mu.Unlock()
}

// Deliver puts a message into a folder of address.
func (s *IMAPServer) Deliver(t testing.TB, address, folder, msg string) {
	t.Helper()
	s.mu.Lock()
	u := s.users[address]
	s.mu.Unlock()
	msg = strings.ReplaceAll(strings.ReplaceAll(msg, "\r\n", "\n"), "\n", "\r\n")
	if _, err := u.Append(folder, literal{strings.NewReader(msg), int64(len(msg))}, &goimap.AppendOptions{Time: time.Now()}); err != nil {
		t.Fatal(err)
	}
}

type literal struct {
	io.Reader
	n int64
}

func (l literal) Size() int64 { return l.n }

// ---- SMTP ----

// SMTPServer is a submission server with implicit TLS on 127.0.0.1 that
// keeps what it gets.
type SMTPServer struct {
	Port int
	Cert remotetest.Cert

	mu  sync.Mutex
	got []Sent
}

// Sent is a message the server got.
type Sent struct {
	From string
	To   []string
	Data string
}

// StartSMTP runs the server until the test ends. Any address may sign in
// with Password.
func StartSMTP(t testing.TB) *SMTPServer {
	t.Helper()
	s := &SMTPServer{Cert: remotetest.SelfSigned(t)}
	srv := gosmtp.NewServer(smtpBackend{s})
	srv.Domain = "localhost"
	srv.ReadTimeout, srv.WriteTimeout = 10*time.Second, 10*time.Second
	srv.ErrorLog = quiet{}
	srv.TLSConfig = s.Cert.ServerTLS()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", srv.TLSConfig)
	if err != nil {
		t.Fatal(err)
	}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	s.Port = remotetest.Port(t, ln)
	return s
}

// Got returns what the server got so far.
func (s *SMTPServer) Got() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sent(nil), s.got...)
}

type smtpBackend struct{ s *SMTPServer }

func (b smtpBackend) NewSession(*gosmtp.Conn) (gosmtp.Session, error) {
	return &smtpSession{s: b.s}, nil
}

type smtpSession struct {
	s      *SMTPServer
	authed bool
	from   string
	to     []string
}

func (s *smtpSession) AuthMechanisms() []string { return []string{sasl.Plain} }

func (s *smtpSession) Auth(string) (sasl.Server, error) {
	return sasl.NewPlainServer(func(_, _, pass string) error {
		if pass != Password {
			return &gosmtp.SMTPError{Code: 535, EnhancedCode: gosmtp.EnhancedCode{5, 7, 8}, Message: "bad login"}
		}
		s.authed = true
		return nil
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
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	s.s.mu.Lock()
	s.s.got = append(s.s.got, Sent{From: s.from, To: s.to, Data: string(b)})
	s.s.mu.Unlock()
	return nil
}

func (s *smtpSession) Reset()        { s.from, s.to = "", nil }
func (s *smtpSession) Logout() error { return nil }
