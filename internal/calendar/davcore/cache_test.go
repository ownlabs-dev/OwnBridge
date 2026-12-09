package davcore

import (
	"context"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote/dav"
)

func fakeAccount(id string) Account {
	return Account{
		ID:      id,
		Address: "ann@example.org",
		DAV: func(context.Context) (dav.Account, error) {
			return dav.Account{Username: "ann", Password: "pw"}, nil
		},
	}
}

// A home lookup that was running while ForgetHomes ran (the account's
// settings changed) must not store its outdated answer.
func TestForgetHomesDuringLookup(t *testing.T) {
	a := fakeAccount("race-stored")
	a.CalendarHome = "https://dav.example.org/"
	t.Cleanup(func() { ForgetHomes(a.ID) })
	calls := 0
	old := ResolveHome
	ResolveHome = func(_ context.Context, _ dav.Account, stored, _ string) (string, error) {
		calls++
		if calls == 1 {
			ForgetHomes(a.ID) // the settings change meanwhile
			return "https://dav.example.org/old/", nil
		}
		return "https://dav.example.org/new/", nil
	}
	t.Cleanup(func() { ResolveHome = old })
	if _, err := Open(context.Background(), a, Calendars); err != nil {
		t.Fatal(err)
	}
	s, err := Open(context.Background(), a, Calendars)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || s.HomePath != "/new/" {
		t.Fatalf("%d lookups, home %q", calls, s.HomePath)
	}

	b := fakeAccount("race-discover")
	t.Cleanup(func() { ForgetHomes(b.ID) })
	dcalls := 0
	oldD := Discover
	Discover = func(context.Context, netguard.Policy, string, string, string, string) (string, string, error) {
		dcalls++
		if dcalls == 1 {
			ForgetHomes(b.ID)
			return "https://dav.example.org/old/", "", nil
		}
		return "https://dav.example.org/new/", "", nil
	}
	t.Cleanup(func() { Discover = oldD })
	for range 2 {
		if s, err = Open(context.Background(), b, Calendars); err != nil {
			t.Fatal(err)
		}
	}
	if dcalls != 2 || s.HomePath != "/new/" {
		t.Fatalf("%d discoveries, home %q", dcalls, s.HomePath)
	}
}

// Listed accepts only listed collections below the home, asks once more
// on a miss, and drops a listing made while ForgetHomes ran.
func TestListed(t *testing.T) {
	a := fakeAccount("listed")
	a.CalendarHome = "https://dav.example.org/"
	t.Cleanup(func() { ForgetHomes(a.ID) })
	old := ResolveHome
	ResolveHome = func(_ context.Context, _ dav.Account, stored, _ string) (string, error) { return stored, nil }
	t.Cleanup(func() { ResolveHome = old })
	s, err := Open(context.Background(), a, Calendars)
	if err != nil {
		t.Fatal(err)
	}
	lists := 0
	forget := false
	paths := []string{"/cal/work/"}
	list := func(context.Context) ([]string, error) {
		lists++
		if forget {
			ForgetHomes(a.ID)
		}
		return paths, nil
	}
	check := func(p string, want bool, wantLists int) {
		t.Helper()
		ok, err := s.Listed(context.Background(), p, list)
		if err != nil || ok != want || lists != wantLists {
			t.Fatalf("%s: %v %v after %d listings", p, ok, err, lists)
		}
	}
	check("/card/books/", false, 1) // below "/", but not listed
	check("/cal/work/", true, 1)    // cached
	check("/", false, 1)            // the home itself
	paths = append(paths, "/cal/new/")
	check("/cal/new/", true, 2) // a miss asks again
	forget = true
	check("/cal/x/", false, 3)
	forget = false
	// The listing made during ForgetHomes was not stored: the session is
	// older than the forget, so nothing is cached for it any more.
	check("/cal/work/", true, 4)
}
