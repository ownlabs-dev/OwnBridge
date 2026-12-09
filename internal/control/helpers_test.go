package control

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ownlabs-dev/ablage/memstore"

	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// testPassword is an account password; tests assert it never shows up
// where it must not.
const testPassword = "S3cret-Account-Pa55word"

// fakeRemote answers connection tests and lookups without a network.
type fakeRemote struct {
	mu    sync.Mutex
	tests []AccountTest
	// caps are the capabilities every test finds.
	caps Capabilities
}

func (f *fakeRemote) TestAccount(ctx context.Context, t AccountTest) (TestReport, error) {
	f.mu.Lock()
	f.tests = append(f.tests, t)
	f.mu.Unlock()
	n := 7
	// A careless server repeats the password; control must scrub it.
	return TestReport{
		IMAP:         TestResult{OK: true, Folders: &n, Detail: "LOGIN ok for " + t.IMAP.Password},
		SMTP:         TestResult{OK: false, Code: "auth_failed", Detail: "535 bad " + t.SMTP.Password},
		Capabilities: f.caps,
	}, nil
}

func (f *fakeRemote) Autodetect(ctx context.Context, address string) (Detected, error) {
	return Detected{IMAP: ServerSettings{Host: "imap.example.com", Port: 993, TLS: "tls"},
		SMTP: ServerSettings{Host: "smtp.example.com", Port: 465, TLS: "tls"}, Source: "builtin"}, nil
}

// fakeSender records what it sends; fail makes it fail.
type fakeSender struct {
	mu   sync.Mutex
	sent []sentMsg
	fail bool
}

type sentMsg struct {
	accountID, from string
	rcpt            []string
	msg             []byte
}

func (f *fakeSender) SendPending(ctx context.Context, accountID, from string, rcpt []string, msg []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail {
		return errorf(Unavailable, "550 refused (server says %s)", "no")
	}
	f.sent = append(f.sent, sentMsg{accountID, from, rcpt, msg})
	return nil
}

type env struct {
	svc    *Service
	st     *store.Store
	remote *fakeRemote
	sender *fakeSender
	now    time.Time
	mu     sync.Mutex
}

func (e *env) clock() time.Time {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.now
}

func (e *env) advance(d time.Duration) {
	e.mu.Lock()
	e.now = e.now.Add(d)
	e.mu.Unlock()
}

func newEnv(t *testing.T) *env {
	t.Helper()
	st, err := store.New(memstore.New())
	if err != nil {
		t.Fatal(err)
	}
	e := &env{st: st, remote: &fakeRemote{}, sender: &fakeSender{}, now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)}
	st.Now = e.clock
	e.svc, err = New(context.Background(), Config{Store: st, Secrets: secrets.NewRandom(), PublicURL: "https://bridge.example.com",
		Remote: e.remote, Sender: e.sender, Now: e.clock})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// user creates a user directly in the store (no password hashing) and
// returns their actor.
func (e *env) user(t *testing.T, email string, admin bool) Actor {
	t.Helper()
	id, key, err := e.svc.newUserKey()
	if err != nil {
		t.Fatal(err)
	}
	n, _ := e.st.CountUsers(context.Background())
	slug := "all-" + strings.Split(email, "@")[0] // fixed names keep the tests readable
	if n == 0 {
		slug = "all"
	}
	u, _, err := e.st.CreateUser(context.Background(), store.NewUser{ID: id, SealedKey: key, Email: email, Admin: admin,
		AllName: AllSpaceName, AllSlug: slug})
	if err != nil {
		t.Fatal(err)
	}
	return Actor{UserID: u.ID, Email: u.Email, Admin: admin, Via: ViaSession}
}

func strPtr(s string) *string { return &s }

func accountInput(address string) AccountInput {
	return AccountInput{
		Name: "Work", Address: address,
		IMAP:      EndpointInput{Host: "imap.example.com", Port: 993, TLS: "tls"},
		SMTP:      EndpointInput{Host: "smtp.example.com", Port: 465, TLS: "tls"},
		Passwords: PasswordsInput{IMAP: strPtr(testPassword)},
	}
}

func (e *env) account(t *testing.T, a Actor, address string, spaces ...string) Account {
	t.Helper()
	in := accountInput(address)
	in.Spaces = spaces
	acc, err := e.svc.CreateAccount(context.Background(), a, in)
	if err != nil {
		t.Fatal(err)
	}
	return acc
}

// allSpace returns the actor's "all" space.
func (e *env) allSpace(t *testing.T, a Actor) Space {
	t.Helper()
	list, err := e.svc.Spaces(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range list {
		if sp.Kind == KindAll {
			return sp
		}
	}
	t.Fatal("no all space")
	return Space{}
}

func wantKind(t *testing.T, err error, k Kind) {
	t.Helper()
	if KindOf(err) != k {
		t.Fatalf("want %v, got %v (%v)", k, KindOf(err), err)
	}
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if CodeOf(err) != code {
		t.Fatalf("want code %q, got %q (%v)", code, CodeOf(err), err)
	}
}
