package autodetect

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

func TestJMAPBearer(t *testing.T) {
	if !JMAPBearer("API.Fastmail.com", "x") || !JMAPBearer("jmap.example.org", "fmu1-abc") {
		t.Fatal("token hosts or tokens not recognised")
	}
	if JMAPBearer("mail.example.org", "password") {
		t.Fatal("a password is sent as a token")
	}
}

func TestDiscoverJMAPBuiltIn(t *testing.T) {
	u, err := DiscoverJMAP(context.Background(), netguard.Policy{Resolver: noAddr{}}, "ann@fastmail.com")
	if err != nil || u != "https://api.fastmail.com/jmap/session" {
		t.Fatalf("fastmail = %q %v", u, err)
	}
	r, err := Detector{Guard: netguard.Policy{Resolver: noAddr{}}}.Detect(context.Background(), "ann@fastmail.com")
	if err != nil || r.JMAPURL != "https://api.fastmail.com/jmap/session" {
		t.Fatalf("Detect = %+v %v", r, err)
	}
	// A provider without JMAP, and an invalid address.
	if u, err := DiscoverJMAP(context.Background(), netguard.Policy{Resolver: noAddr{}}, "ann@web.de"); err != nil || u != "" {
		t.Fatalf("web.de = %q %v", u, err)
	}
	if _, err := DiscoverJMAP(context.Background(), netguard.Policy{}, "nope"); err != ErrAddress {
		t.Fatalf("invalid address = %v", err)
	}
}

func TestDiscoverJMAPWellKnown(t *testing.T) {
	cert := remotetest.SelfSigned(t, "example.net", "jmap.example.net", "other.example.net")
	mode := "redirect"
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("credentials sent while discovering")
		}
		switch {
		case r.Host == "example.net" && r.URL.Path == "/.well-known/jmap" && mode == "redirect":
			http.Redirect(w, r, "https://jmap.example.net/api/session", http.StatusTemporaryRedirect)
		case r.Host == "jmap.example.net" && r.URL.Path == "/api/session":
			w.Header().Set("WWW-Authenticate", `Basic realm="jmap"`)
			w.WriteHeader(http.StatusUnauthorized)
		case r.Host == "example.net" && r.URL.Path == "/.well-known/jmap" && mode == "session":
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			io.WriteString(w, `{"capabilities":{"urn:ietf:params:jmap:core":{}}}`)
		case r.Host == "example.net" && r.URL.Path == "/.well-known/jmap" && mode == "html":
			w.Header().Set("Content-Type", "text/html")
			io.WriteString(w, `<html>hello</html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	srv.TLS = cert.ServerTLS()
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	tn := testNet{port: port}
	g := netguard.Policy{AllowPrivate: true, Resolver: tn, Dialer: tn, RootCAs: cert.Pool}
	for _, c := range []struct{ mode, want string }{
		{"redirect", "https://jmap.example.net/api/session"},
		{"session", "https://example.net/.well-known/jmap"},
		{"html", ""},
		{"none", ""},
	} {
		mode = c.mode
		u, err := DiscoverJMAP(context.Background(), g, "ann@example.net")
		if err != nil || u != c.want {
			t.Errorf("%s: %q %v, want %q", c.mode, u, err, c.want)
		}
	}
	// Without AllowPrivate the guard refuses the loopback server: none.
	g.AllowPrivate = false
	mode = "session"
	if u, err := DiscoverJMAP(context.Background(), g, "ann@example.net"); err != nil || u != "" {
		t.Fatalf("guarded = %q %v", u, err)
	}
}

func TestJMAPTokenOnly(t *testing.T) {
	if ok, page := JMAPTokenOnly("https://api.fastmail.com/jmap/session"); !ok || !strings.HasPrefix(page, "https://") {
		t.Fatalf("fastmail: %v %q", ok, page)
	}
	for _, u := range []string{"https://mail.example.org/.well-known/jmap", "http://api.fastmail.com/jmap/session", "", "::"} {
		if ok, page := JMAPTokenOnly(u); ok || page != "" {
			t.Fatalf("%q: %v %q", u, ok, page)
		}
	}
}
