package control

import (
	"context"
	"slices"
	"sync"
	"testing"
)

// The internal reads for internal/bridge and internal/oauth, and the
// notification after an account changed.
func TestAccountSettingsAndChanges(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com", true)
	ann := e.user(t, "ann@example.com", false)

	var mu sync.Mutex
	var changed []string
	e.svc.OnAccountChanged(func(id string) {
		mu.Lock()
		changed = append(changed, id)
		mu.Unlock()
	})
	got := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := changed
		changed = nil
		return out
	}

	in := accountInput("ann@work.example")
	in.DisplayName = "Ann"
	in.SentCopy, in.SentFolder = SentCopyOff, "Gesendet"
	in.DAV = DAVInput{CalendarURL: "https://dav.example.com/cal/"}
	acc, err := e.svc.CreateAccount(ctx, ann, in)
	if err != nil {
		t.Fatal(err)
	}
	if c := got(); len(c) != 0 {
		t.Fatalf("created: %v", c)
	}
	set, err := e.svc.AccountSettings(ctx, acc.ID)
	if err != nil {
		t.Fatal(err)
	}
	if set != (AccountSettings{Address: "ann@work.example", DisplayName: "Ann", Protocol: ProtocolIMAP, SentCopy: SentCopyOff, SentFolder: "Gesendet",
		CalendarURL: "https://dav.example.com/cal/"}) {
		t.Fatalf("%+v", set)
	}
	_, err = e.svc.AccountSettings(ctx, "nope")
	wantKind(t, err, NotFound)

	kind, ok, err := e.svc.SpaceKindBySlug(ctx, acc.SpaceSlug)
	if err != nil || !ok || kind != KindAccount {
		t.Fatalf("%q %v %v", kind, ok, err)
	}
	if _, ok, err := e.svc.SpaceKindBySlug(ctx, "no-such-space"); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}

	upd, _ := e.svc.AccountInput(ctx, ann, acc.ID)
	upd.Name = "Renamed"
	if _, err := e.svc.UpdateAccount(ctx, ann, acc.ID, upd); err != nil {
		t.Fatal(err)
	}
	if c := got(); !slices.Equal(c, []string{acc.ID}) {
		t.Fatalf("updated: %v", c)
	}
	// A failed change tells nobody.
	upd.IMAP.Host = "other.example.net"
	if _, err := e.svc.UpdateAccount(ctx, ann, acc.ID, upd); err == nil {
		t.Fatal("new server without its password")
	}
	if c := got(); len(c) != 0 {
		t.Fatalf("failed update: %v", c)
	}
	if err := e.svc.DeleteAccount(ctx, ann, acc.ID); err != nil {
		t.Fatal(err)
	}
	if c := got(); !slices.Equal(c, []string{acc.ID}) {
		t.Fatalf("deleted: %v", c)
	}

	// Deleting a user tells about each of their accounts.
	a1, a2 := e.account(t, ann, "ann@one.example"), e.account(t, ann, "ann@two.example")
	if err := e.svc.DeleteUser(ctx, admin, ann.UserID); err != nil {
		t.Fatal(err)
	}
	c := got()
	slices.Sort(c)
	want := []string{a1.ID, a2.ID}
	slices.Sort(want)
	if !slices.Equal(c, want) {
		t.Fatalf("user deleted: %v, want %v", c, want)
	}
}
