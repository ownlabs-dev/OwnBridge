package imap

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	goimap "github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"

	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const (
	testUser = "ann@example.org"
	testPass = "s3cret-Pässword"
)

type quietLogger struct{}

func (quietLogger) Printf(string, ...any) {}

type testServer struct {
	cert remotetest.Cert
	port int
	user *imapmemserver.User
	mu   sync.Mutex
	n    int // sessions opened
}

// startServer runs an in-memory IMAP server on 127.0.0.1: implicit TLS,
// or plain with STARTTLS (starttls true), or plain without STARTTLS
// (noTLS true).
func startServer(t *testing.T, starttls, noTLS bool, folders ...string) *testServer {
	t.Helper()
	ts := &testServer{cert: remotetest.SelfSigned(t)}
	mem := imapmemserver.New()
	ts.user = imapmemserver.NewUser(testUser, testPass)
	for _, f := range append([]string{"INBOX"}, folders...) {
		if err := ts.user.Create(f, nil); err != nil {
			t.Fatal(err)
		}
	}
	mem.AddUser(ts.user)
	opts := &imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			ts.mu.Lock()
			ts.n++
			ts.mu.Unlock()
			return mem.NewSession(), nil, nil
		},
		Caps:   goimap.CapSet{goimap.CapIMAP4rev1: {}, goimap.CapNamespace: {}},
		Logger: quietLogger{},
	}
	var ln net.Listener
	var err error
	switch {
	case noTLS:
		opts.InsecureAuth = true
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	case starttls:
		opts.TLSConfig = ts.cert.ServerTLS()
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	default:
		ln, err = tls.Listen("tcp", "127.0.0.1:0", ts.cert.ServerTLS())
	}
	if err != nil {
		t.Fatal(err)
	}
	srv := imapserver.New(opts)
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	ts.port = remotetest.Port(t, ln)
	return ts
}

func (ts *testServer) creds(mode string) remote.Creds {
	return remote.Creds{
		Endpoint: remote.Endpoint{Host: "127.0.0.1", Port: ts.port, TLS: mode, Username: testUser},
		Password: testPass,
		Pin:      ts.cert.Fingerprint,
	}
}

func dialer() Dialer { return Dialer{Guard: remotetest.Guard(), Timeout: 10 * time.Second} }

func assertNoSecret(t *testing.T, s string) {
	t.Helper()
	if strings.Contains(s, testPass) || strings.Contains(s, testUser) {
		t.Fatalf("secret in %q", s)
	}
}

func TestConnectPinned(t *testing.T) {
	for _, mode := range []string{remote.TLSImplicit, remote.TLSStartTLS} {
		t.Run(mode, func(t *testing.T) {
			ts := startServer(t, mode == remote.TLSStartTLS, false, "Sent")
			conn, err := dialer().Connect(context.Background(), ts.creds(mode))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			if conn.Cert() == nil || conn.Cert().Fingerprint != ts.cert.Fingerprint || conn.Cert().Trusted {
				t.Fatalf("cert = %+v", conn.Cert())
			}
			if !conn.Caps().Has(goimap.CapIMAP4rev1) {
				t.Fatalf("caps = %v", conn.Caps())
			}
			r := Test(context.Background(), dialer(), ts.creds(mode))
			if !r.OK || r.Folders != 2 || r.Code != remote.CodeOK {
				t.Fatalf("test = %+v", r)
			}
		})
	}
}

func TestConnectTrustedByRoots(t *testing.T) {
	ts := startServer(t, false, false)
	d := dialer()
	d.Guard.RootCAs = ts.cert.Pool
	c := ts.creds(remote.TLSImplicit)
	c.Pin = ""
	r := Test(context.Background(), d, c)
	if !r.OK || r.Cert == nil || !r.Cert.Trusted {
		t.Fatalf("test = %+v", r)
	}
}

func TestUntrustedReportsCert(t *testing.T) {
	for _, mode := range []string{remote.TLSImplicit, remote.TLSStartTLS} {
		ts := startServer(t, mode == remote.TLSStartTLS, false)
		c := ts.creds(mode)
		c.Pin = ""
		r := Test(context.Background(), dialer(), c)
		if r.OK || r.Code != remote.CodeCertUntrusted || r.Cert == nil {
			t.Fatalf("%s: test = %+v", mode, r)
		}
		if r.Cert.Fingerprint != ts.cert.Fingerprint || r.Cert.Trusted || r.Cert.Subject == "" {
			t.Fatalf("%s: cert = %+v", mode, r.Cert)
		}
		assertNoSecret(t, r.Detail)
	}
}

func TestPinMismatch(t *testing.T) {
	ts := startServer(t, false, false)
	c := ts.creds(remote.TLSImplicit)
	c.Pin = strings.Repeat("ab", 32)
	r := Test(context.Background(), dialer(), c)
	if r.OK || r.Code != remote.CodeCertPinMismatch || r.Cert == nil || r.Cert.Fingerprint != ts.cert.Fingerprint {
		t.Fatalf("test = %+v", r)
	}
}

func TestAuthFailure(t *testing.T) {
	ts := startServer(t, false, false)
	c := ts.creds(remote.TLSImplicit)
	c.Password = "wrong-" + testPass
	_, err := dialer().Connect(context.Background(), c)
	if remote.Code(err) != remote.CodeAuth {
		t.Fatalf("err = %v", err)
	}
	assertNoSecret(t, err.Error())
	if strings.Contains(err.Error(), c.Password) {
		t.Fatal("password in error")
	}
}

func TestStartTLSMissing(t *testing.T) {
	ts := startServer(t, false, true)
	r := Test(context.Background(), dialer(), ts.creds(remote.TLSStartTLS))
	if r.Code != remote.CodeStartTLSMissing {
		t.Fatalf("test = %+v", r)
	}
}

func TestBlockedWithoutAllowPrivate(t *testing.T) {
	ts := startServer(t, false, false)
	r := Test(context.Background(), Dialer{Timeout: 5 * time.Second}, ts.creds(remote.TLSImplicit))
	if r.Code != remote.CodeBlockedAddress {
		t.Fatalf("test = %+v", r)
	}
}

func TestTooLarge(t *testing.T) {
	// The client's reader may already wait in a read granted with the
	// earlier budget, which can take in one TLS record (up to 16 KB): the
	// LIST answer is made larger than that so a later read meets the
	// small budget.
	var folders []string
	for i := range 600 {
		folders = append(folders, fmt.Sprintf("folder-with-a-long-name-%04d", i))
	}
	ts := startServer(t, false, false, folders...)
	conn, err := dialer().Connect(context.Background(), ts.creds(remote.TLSImplicit))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.Allow(20) // less than the TLS record of the LIST answer
	_, err = conn.Client().List("", "*", nil).Collect()
	if err == nil || !conn.TooMuch() || conn.Err(err).Code != remote.CodeTooLarge {
		t.Fatalf("err = %v, too much = %v", err, conn.TooMuch())
	}
}

func TestRolesHeuristic(t *testing.T) {
	ts := startServer(t, false, false, "Gesendete Objekte", "Entwürfe", "Papierkorb", "Spam", "Archiv", "Archiv/2023", "Notes")
	conn, err := dialer().Connect(context.Background(), ts.creds(remote.TLSImplicit))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	roles, list, err := Roles(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{RoleInbox: "INBOX", RoleSent: "Gesendete Objekte", RoleDrafts: "Entwürfe",
		RoleTrash: "Papierkorb", RoleJunk: "Spam", RoleArchive: "Archiv"}
	for k, v := range want {
		if roles[k] != v {
			t.Errorf("role %s = %q, want %q (all %v)", k, roles[k], v, roles)
		}
	}
	if len(list) != 8 {
		t.Errorf("list = %d", len(list))
	}
}

func TestFindRoles(t *testing.T) {
	list := []FolderInfo{
		{Name: "INBOX", Delim: '.'},
		{Name: "INBOX.Sent Items", Delim: '.'},
		{Name: "INBOX.Sent", Delim: '.'},
		{Name: "INBOX.Trash", Delim: '.', NoSelect: true},
		{Name: "INBOX.Deleted Messages", Delim: '.'},
		{Name: "INBOX.Mülleimer", Delim: '.', Attrs: []string{`\Junk`}},
		{Name: "Spam", Delim: '.'},
	}
	roles := FindRoles(list, "INBOX.")
	want := map[string]string{RoleInbox: "INBOX", RoleSent: "INBOX.Sent", RoleTrash: "INBOX.Deleted Messages", RoleJunk: "INBOX.Mülleimer"}
	for k, v := range want {
		if roles[k] != v {
			t.Errorf("role %s = %q, want %q", k, roles[k], v)
		}
	}
	if _, ok := roles[RoleDrafts]; ok {
		t.Errorf("drafts = %q", roles[RoleDrafts])
	}
	// Without the namespace, "INBOX." is still recognised.
	list2 := []FolderInfo{{Name: "INBOX/Drafts", Delim: '/'}}
	if r := FindRoles(list2, ""); r[RoleDrafts] != "INBOX/Drafts" {
		t.Errorf("drafts = %v", r)
	}
}

func TestPool(t *testing.T) {
	ts := startServer(t, false, false)
	p := NewPool(dialer())
	defer p.Close()
	var credCalls int
	var mu sync.Mutex
	creds := func(context.Context) (remote.Creds, error) {
		mu.Lock()
		credCalls++
		mu.Unlock()
		return ts.creds(remote.TLSImplicit), nil
	}
	ctx := context.Background()
	c1, r1, err := p.Get(ctx, "acc", creds)
	if err != nil {
		t.Fatal(err)
	}
	c2, r2, err := p.Get(ctx, "acc", creds)
	if err != nil {
		t.Fatal(err)
	}
	if c1 == c2 {
		t.Fatal("same connection twice")
	}
	// A third caller waits until one is given back.
	got := make(chan *Conn)
	go func() {
		c3, r3, err := p.Get(ctx, "acc", creds)
		if err != nil {
			t.Error(err)
			close(got)
			return
		}
		got <- c3
		r3(false)
	}()
	select {
	case <-got:
		t.Fatal("third connection while two are in use")
	case <-time.After(100 * time.Millisecond):
	}
	r1(false)
	if c3 := <-got; c3 != c1 {
		t.Fatal("given back connection was not reused")
	}
	r2(true) // broken: closed
	if !c2.Closed() {
		time.Sleep(100 * time.Millisecond)
		if !c2.Closed() {
			t.Fatal("broken connection not closed")
		}
	}
	if credCalls != 2 {
		t.Fatalf("creds called %d times", credCalls)
	}
	// A short wait cancelled by ctx.
	cctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	c4, r4, err := p.Get(cctx, "acc", creds)
	if err != nil {
		t.Fatal(err)
	}
	if c4 != c1 {
		t.Fatal("idle connection not reused")
	}
	p.Forget("acc")
	r4(false) // closed because forgotten
	time.Sleep(50 * time.Millisecond)
	if !c4.Closed() {
		t.Fatal("forgotten connection kept")
	}
}

func TestPoolIdleClose(t *testing.T) {
	ts := startServer(t, false, false)
	p := NewPool(dialer())
	p.Idle = 50 * time.Millisecond
	defer p.Close()
	c, release, err := p.Get(context.Background(), "acc", func(context.Context) (remote.Creds, error) {
		return ts.creds(remote.TLSImplicit), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	release(false)
	deadline := time.Now().Add(2 * time.Second)
	for !c.Closed() {
		if time.Now().After(deadline) {
			t.Fatal("idle connection not closed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.mu.Lock()
	n := len(p.entries)
	p.mu.Unlock()
	if n != 0 {
		t.Fatalf("entries = %d", n)
	}
}

func TestPoolClosed(t *testing.T) {
	p := NewPool(dialer())
	p.Close()
	if _, _, err := p.Get(context.Background(), "x", nil); err != ErrPoolClosed {
		t.Fatalf("err = %v", err)
	}
}
