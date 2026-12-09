package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The purposes are frozen; this test fails when someone changes them.
func TestPurposesFrozen(t *testing.T) {
	if got := UserKeyPurpose("u1"); got != "ownbridge user key\x00u1" {
		t.Fatalf("user key purpose changed: %q", got)
	}
	if got := AccountPurpose("a1", KindSMTP); got != "ownbridge account secret\x00a1\x00smtp" {
		t.Fatalf("account purpose changed: %q", got)
	}
	if got := AccountPurpose("a1", KindJMAP); got != "ownbridge account secret\x00a1\x00jmap" {
		t.Fatalf("account purpose (jmap) changed: %q", got)
	}
	if got := PendingPurpose("p1"); got != "ownbridge pending send\x00p1" {
		t.Fatalf("pending purpose changed: %q", got)
	}
}

func TestEnvelope(t *testing.T) {
	dir := t.TempDir()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		t.Fatalf("key file mode %v", fi.Mode().Perm())
	}
	key1, err := b.NewUserKey("u1")
	if err != nil {
		t.Fatal(err)
	}
	key2, _ := b.NewUserKey("u2")
	u1, err := b.User("u1", key1)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := u1.SealAccount("acc1", KindIMAP, "hunter2-password")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sealed, "hunter2") {
		t.Fatal("sealed value contains the plaintext")
	}
	// The same master from the file again, no cache.
	b2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	u1again, err := b2.User("u1", key1)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := u1again.OpenAccount("acc1", KindIMAP, sealed); err != nil || got != "hunter2-password" {
		t.Fatalf("open: %q %v", got, err)
	}
	// Another account, kind or user does not open it.
	if _, err := u1again.OpenAccount("acc2", KindIMAP, sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other account: %v", err)
	}
	if _, err := u1again.OpenAccount("acc1", KindSMTP, sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other kind: %v", err)
	}
	u2, _ := b2.User("u2", key2)
	if _, err := u2.OpenAccount("acc1", KindIMAP, sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other user: %v", err)
	}
	// A user's sealed key does not open as another user's.
	if _, err := b2.User("u2", key1); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("key of u1 opened for u2: %v", err)
	}
	// Another master does not open the key.
	if _, err := NewRandom().User("u1", key1); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other master: %v", err)
	}
	if _, err := u1.SealAccount("acc1", "pop3", "x"); err == nil {
		t.Fatal("unknown kind sealed")
	}
}

func TestCache(t *testing.T) {
	b := NewRandom()
	now := time.Unix(1000, 0)
	b.Now = func() time.Time { return now }
	key, _ := b.NewUserKey("u1")
	if _, err := b.User("u1", key); err != nil {
		t.Fatal(err)
	}
	if len(b.cache) != 1 {
		t.Fatal("not cached")
	}
	// A changed sealed key is not served from the cache.
	if _, err := b.User("u1", "AAAA"); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("stale cache: %v", err)
	}
	b.Forget("u1")
	if len(b.cache) != 0 {
		t.Fatal("not forgotten")
	}
	b.User("u1", key)
	now = now.Add(userKeyCache + time.Second)
	key2, _ := b.NewUserKey("u2")
	b.User("u2", key2)
	if _, ok := b.cache["u1"]; ok {
		t.Fatal("expired key kept")
	}
}

func TestPending(t *testing.T) {
	b := NewRandom()
	key, _ := b.NewUserKey("u1")
	u, _ := b.User("u1", key)
	sealed, err := u.SealPending("p1", []byte("message"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := u.OpenPending("p1", sealed); err != nil || string(got) != "message" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err := u.OpenPending("p2", sealed); !errors.Is(err, ErrDecrypt) {
		t.Fatalf("other id: %v", err)
	}
}
