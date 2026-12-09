package control

import (
	"context"
	"fmt"
	"testing"
)

// A few clients guessing a known address must not lock its owner out:
// past the per-address limit a correct password from a network that has
// not failed still signs in, while the guessing networks stay stopped.
func TestSignInNotLockedOutByOthers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "admin@example.com", true)
	if _, err := e.svc.CreateUser(ctx, ann, "victim@example.com", "the-right-password", true); err != nil {
		t.Fatal(err)
	}
	// 60 failures from 12 clients in 12 networks, 5 each (the per client
	// and address limit).
	for i := range 60 {
		ip := fmt.Sprintf("198.51.%d.7", i/5)
		_, _, err := e.svc.SignIn(ctx, Credentials{Email: "victim@example.com", Password: "a-wrong-guess", ClientIP: ip})
		if err == nil {
			t.Fatal("a wrong password signed in")
		}
	}
	// Past the limit, a wrong password from a fresh network is throttled.
	_, _, err := e.svc.SignIn(ctx, Credentials{Email: "victim@example.com", Password: "another-guess", ClientIP: "203.0.113.9"})
	wantCode(t, err, "too_many_attempts")
	// A guessing network is refused even with the right password.
	_, _, err = e.svc.SignIn(ctx, Credentials{Email: "victim@example.com", Password: "the-right-password", ClientIP: "198.51.0.99"})
	wantCode(t, err, "too_many_attempts")
	// The owner, from their own network, still signs in (IPv4 and IPv6).
	for _, ip := range []string{"192.0.2.10", "2001:db8:1:2::5"} {
		if _, _, err := e.svc.SignIn(ctx, Credentials{Email: "victim@example.com", Password: "the-right-password", ClientIP: ip}); err != nil {
			t.Fatalf("owner from %s: %v", ip, err)
		}
	}
}

func TestNetworkKey(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.10": "192.0.2.0/24", "::ffff:192.0.2.10": "192.0.2.0/24",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64", "not an ip": "not an ip",
	} {
		if got := networkKey(in); got != want {
			t.Errorf("networkKey(%q) = %q, want %q", in, got, want)
		}
	}
}

// Two admins demoting (or removing) each other at the same moment must
// leave one admin: the second change is made by someone who is no admin
// any more.
func TestAdminsCannotRemoveEachOther(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", true)
	bob := e.user(t, "bob@example.com", true)
	no := false
	if _, err := e.svc.UpdateUser(ctx, ann, bob.UserID, UserUpdate{Admin: &no}); err != nil {
		t.Fatal(err)
	}
	// bob's actor still says admin (read from his session before).
	_, err := e.svc.UpdateUser(ctx, bob, ann.UserID, UserUpdate{Admin: &no})
	wantCode(t, err, "admin_only")
	wantCode(t, e.svc.DeleteUser(ctx, bob, ann.UserID), "admin_only")
	u, err := e.st.User(ctx, ann.UserID)
	if err != nil || !u.Admin {
		t.Fatalf("ann: %+v %v", u, err)
	}

	// Removing: the removed admin cannot remove the other afterwards.
	cid := e.user(t, "cid@example.com", true)
	if err := e.svc.DeleteUser(ctx, ann, cid.UserID); err != nil {
		t.Fatal(err)
	}
	wantCode(t, e.svc.DeleteUser(ctx, cid, ann.UserID), "admin_only")
}

// Concurrent demotions: whatever the order, one admin is left.
func TestConcurrentDemotionsLeaveAnAdmin(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ann := e.user(t, "ann@example.com", true)
	bob := e.user(t, "bob@example.com", true)
	no := false
	done := make(chan struct{}, 2)
	go func() { e.svc.UpdateUser(ctx, ann, bob.UserID, UserUpdate{Admin: &no}); done <- struct{}{} }()
	go func() { e.svc.UpdateUser(ctx, bob, ann.UserID, UserUpdate{Admin: &no}); done <- struct{}{} }()
	<-done
	<-done
	list, err := e.st.Users(ctx)
	if err != nil {
		t.Fatal(err)
	}
	admins := 0
	for _, u := range list {
		if u.Admin {
			admins++
		}
	}
	if admins != 1 {
		t.Fatalf("%d admins left", admins)
	}
}
