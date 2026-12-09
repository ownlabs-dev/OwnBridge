package oauth

import (
	"net/url"
	"strconv"
	"testing"
	"time"
)

// Pending sign-ins keep only the authorization parameters, at most
// maxSignInsPerNet per network and maxSignIns in all; a full store makes
// a network push out its own oldest and turns away networks without any.
func TestSignInsBounded(t *testing.T) {
	var si signIns
	si.m = map[string]signIn{}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	q := url.Values{"client_id": {"c"}, "resource": {"r"}, "junk": {"x"}}
	id, ok := si.put(q, "203.0.113.1", now)
	if !ok {
		t.Fatal("refused")
	}
	e, _ := si.get(id, now)
	if e.params.Get("junk") != "" || e.params.Get("client_id") != "c" || e.params.Get("resource") != "r" {
		t.Fatalf("kept %v", e.params)
	}

	// One network: its oldest goes.
	for i := 1; i < maxSignInsPerNet+5; i++ {
		if _, ok := si.put(q, "203.0.113.1", now.Add(time.Duration(i)*time.Second)); !ok {
			t.Fatal("refused")
		}
	}
	if _, ok := si.get(id, now); ok || len(si.m) != maxSignInsPerNet {
		t.Fatalf("one network keeps %d", len(si.m))
	}

	// Full: networks with requests push out their own, new ones wait.
	for i := 0; len(si.m) < maxSignIns; i++ {
		if _, ok := si.put(q, "net-"+strconv.Itoa(i), now); !ok {
			t.Fatal("refused before full")
		}
	}
	if _, ok := si.put(q, "newcomer", now); ok {
		t.Fatal("a new network got in when full")
	}
	if _, ok := si.put(q, "203.0.113.1", now.Add(time.Hour/60)); !ok || len(si.m) != maxSignIns {
		t.Fatalf("a network with requests was refused (%d)", len(si.m))
	}
	// They expire.
	si.sweep(now.Add(signInTTL + time.Hour))
	if len(si.m) != 0 {
		t.Fatalf("%d left", len(si.m))
	}
}

func TestClientNet(t *testing.T) {
	for in, want := range map[string]string{
		"203.0.113.7": "203.0.113.7", "::ffff:203.0.113.7": "203.0.113.7",
		"2001:db8:1:2:3:4:5:6": "2001:db8:1:2::/64", "x": "x",
	} {
		if got := clientNet(in); got != want {
			t.Errorf("clientNet(%q) = %q, want %q", in, got, want)
		}
	}
}
