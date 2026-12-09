package netguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"8.8.8.8": true, "2a00:1450:4001::1": true, "64:ff9b::808:808": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.0.1": false, "169.254.169.254": false,
		"100.64.0.1": false, "::1": false, "fd00::1": false, "fe80::1": false, "0.0.0.0": false,
		"224.0.0.1": false, "255.255.255.255": false, "::ffff:127.0.0.1": false, "64:ff9b::7f00:1": false,
		"192.0.2.1": false, "64:ff9b:1:1::808:808": false,
	} {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("Public(%s) = %v", s, got)
		}
	}
}

// IPv6 forms that carry an IPv4 address, or lead elsewhere than they
// seem, are never public servers; with private hosts allowed, those that
// carry a loopback or unspecified IPv4 address stay refused.
func TestEmbeddedIPv4Forms(t *testing.T) {
	for _, c := range []struct {
		addr            string
		public, private bool // Public, Allowed with AllowPrivate
	}{
		{"::127.0.0.1", false, false},               // IPv4-compatible, loopback
		{"::8.8.8.8", false, true},                  // IPv4-compatible, public
		{"::0.0.0.1", false, true},                  // = ::1
		{"::ffff:0:7f00:1", false, false},           // IPv4-translated, loopback
		{"::ffff:0:0:0", false, false},              // IPv4-translated, unspecified
		{"::ffff:0:a00:1", false, true},             // IPv4-translated, private
		{"::ffff:0:808:808", false, true},           // IPv4-translated, public
		{"::ffff:7f00:1", false, true},              // IPv4-mapped is IPv4: 127.0.0.1
		{"64:ff9b::7f00:1", false, false},           // NAT64, loopback
		{"64:ff9b::808:808", true, true},            // NAT64, public
		{"64:ff9b:1::7f00:1", false, false},         // local NAT64, loopback
		{"2002:7f00:1::1", false, false},            // 6to4, loopback
		{"2002:808:808::1", false, true},            // 6to4, public
		{"2002:a00:1::1", false, true},              // 6to4, private
		{"2001:0:808:808::80ff:fefe", false, false}, // Teredo, client 127.0.1.1
		{"2001:0:7f00:1::f7f7:f7f7", false, false},  // Teredo, server loopback
		{"2001:0:808:808::f7f7:f7f7", false, true},  // Teredo, public
		{"100::1", false, true},                     // discard
		{"fec0::1", false, true},                    // site-local
		{"2a00:1450:4001::1", true, true},           // ordinary public
	} {
		a := netip.MustParseAddr(c.addr)
		if got := Public(a); got != c.public {
			t.Errorf("Public(%s) = %v", c.addr, got)
		}
		if got := (Policy{}).Allowed(a); got != c.public {
			t.Errorf("Allowed(%s) = %v", c.addr, got)
		}
		if got := (Policy{AllowPrivate: true}).Allowed(a); got != c.private {
			t.Errorf("Allowed(%s) with private hosts = %v", c.addr, got)
		}
		if _, err := (Policy{}).Resolve(context.Background(), c.addr); (err == nil) != c.public {
			t.Errorf("Resolve(%s): %v", c.addr, err)
		}
	}
}

func TestAllowedPrivate(t *testing.T) {
	p := Policy{AllowPrivate: true}
	for s, want := range map[string]bool{
		"127.0.0.1": true, "10.0.0.1": true, "::1": true, "8.8.8.8": true,
		"0.0.0.0": false, "::": false, "224.0.0.1": false, "ff02::1": false, "255.255.255.255": false,
	} {
		if got := p.Allowed(netip.MustParseAddr(s)); got != want {
			t.Errorf("Allowed(%s) = %v", s, got)
		}
	}
}

type fakeResolver map[string][]string

func (f fakeResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	ips, ok := f[host]
	if !ok {
		return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
	}
	var out []net.IPAddr
	for _, s := range ips {
		out = append(out, net.IPAddr{IP: net.ParseIP(s)})
	}
	return out, nil
}

func listen(t *testing.T) (port string, accepted chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	accepted = make(chan struct{}, 10)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- struct{}{}
			c.Close()
		}
	}()
	_, port, _ = net.SplitHostPort(ln.Addr().String())
	return port, accepted
}

func TestDialLoopback(t *testing.T) {
	port, _ := listen(t)
	ctx := context.Background()
	var blocked *BlockedError
	if _, err := (Policy{}).Dial(ctx, "tcp", "127.0.0.1:"+port); !errors.As(err, &blocked) {
		t.Fatalf("loopback without AllowPrivate: %v", err)
	}
	r := fakeResolver{"mail.example": {"127.0.0.1"}, "mixed.example": {"8.8.8.8", "127.0.0.1"}}
	if _, err := (Policy{Resolver: r}).Dial(ctx, "tcp", "mail.example:"+port); !errors.As(err, &blocked) {
		t.Fatalf("name pointing to loopback: %v", err)
	}
	if _, err := (Policy{Resolver: r}).Dial(ctx, "tcp", "mixed.example:"+port); !errors.As(err, &blocked) {
		t.Fatalf("mixed answer: %v", err)
	}
	var lookup *LookupError
	if _, err := (Policy{Resolver: r}).Dial(ctx, "tcp", "nothing.example:"+port); !errors.As(err, &lookup) {
		t.Fatalf("unknown name: %v", err)
	}
	allow := Policy{AllowPrivate: true, Resolver: r}
	for _, hp := range []string{"127.0.0.1:" + port, "mail.example:" + port, "mail.example.:" + port} {
		c, err := allow.Dial(ctx, "tcp", hp)
		if err != nil {
			t.Fatalf("%s with AllowPrivate: %v", hp, err)
		}
		c.Close()
	}
	if _, err := allow.Dial(ctx, "tcp", "0.0.0.0:"+port); !errors.As(err, &blocked) {
		t.Fatalf("unspecified with AllowPrivate: %v", err)
	}
	if _, err := allow.Dial(ctx, "udp", "127.0.0.1:"+port); err == nil {
		t.Fatal("udp allowed")
	}
}

// countingResolver answers loopback once and a public address after, as
// a rebinding attacker's DNS server would.
type countingResolver struct{ n int }

func (r *countingResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	r.n++
	if r.n == 1 {
		return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
	}
	return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
}

type recordDialer struct{ addrs []string }

func (d *recordDialer) DialContext(_ context.Context, _, addr string) (net.Conn, error) {
	d.addrs = append(d.addrs, addr)
	return nil, errors.New("not dialing in the test")
}

func TestDialUsesCheckedAddress(t *testing.T) {
	r := &countingResolver{}
	d := &recordDialer{}
	p := Policy{AllowPrivate: true, Resolver: r, Dialer: d}
	p.Dial(context.Background(), "tcp", "rebind.example:993")
	if r.n != 1 || len(d.addrs) != 1 || d.addrs[0] != "127.0.0.1:993" {
		t.Fatalf("lookups %d, dialed %v", r.n, d.addrs)
	}
}

func TestLimitConn(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	lc := NewLimitConn(a, 10, time.Second)
	go func() {
		b.Write([]byte(strings.Repeat("x", 30)))
	}()
	buf := make([]byte, 64)
	got := 0
	var err error
	for err == nil {
		var n int
		n, err = lc.Read(buf)
		got += n
	}
	if got != 10 || !errors.Is(err, ErrTooMuch) || !lc.TooMuch() {
		t.Fatalf("got %d, err %v, too much %v", got, err, lc.TooMuch())
	}
	lc.Allow(-1)
	n, err := lc.Read(buf)
	if err != nil || n == 0 {
		t.Fatalf("after Allow(-1): %d %v", n, err)
	}
}

func TestLimitConnIdle(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	lc := NewLimitConn(a, -1, 30*time.Millisecond)
	start := time.Now()
	_, err := lc.Read(make([]byte, 1))
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() || time.Since(start) > 2*time.Second {
		t.Fatalf("err = %v", err)
	}
}

func TestHTTPClient(t *testing.T) {
	big := strings.Repeat("y", 2000)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write([]byte(big))
		case "/stream":
			w.(http.Flusher).Flush()
			for range 20 {
				w.Write([]byte(strings.Repeat("z", 100)))
				w.(http.Flusher).Flush()
			}
		case "/away":
			http.Redirect(w, r, "https://other.example/", http.StatusFound)
		case "/plain":
			http.Redirect(w, r, "http://"+r.Host+"/ok", http.StatusFound)
		case "/here":
			http.Redirect(w, r, "/ok", http.StatusFound)
		default:
			fmt.Fprint(w, "ok")
		}
	}))
	defer srv.Close()
	srv.Config.ErrorLog = nil
	roots := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	p := Policy{AllowPrivate: true, RootCAs: roots}
	c := p.HTTPClient(HTTPOptions{MaxBodyBytes: 1000})
	get := func(path string) (string, error) {
		resp, err := c.Get(srv.URL + path)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	if s, err := get("/"); err != nil || s != "ok" {
		t.Fatalf("plain get: %q %v", s, err)
	}
	if s, err := get("/here"); err != nil || s != "ok" {
		t.Fatalf("same-host redirect: %q %v", s, err)
	}
	if _, err := get("/big"); !errors.Is(err, ErrTooMuch) {
		t.Fatalf("big: %v", err)
	}
	if _, err := get("/stream"); !errors.Is(err, ErrTooMuch) {
		t.Fatalf("stream: %v", err)
	}
	if _, err := get("/away"); !errors.Is(err, ErrRedirect) {
		t.Fatalf("away: %v", err)
	}
	if _, err := get("/plain"); !errors.Is(err, ErrNotHTTPS) {
		t.Fatalf("plain redirect: %v", err)
	}
	if _, err := c.Get(strings.Replace(srv.URL, "https", "http", 1)); !errors.Is(err, ErrNotHTTPS) {
		t.Fatalf("http: %v", err)
	}
	var blocked *BlockedError
	if _, err := (Policy{RootCAs: roots}).HTTPClient(HTTPOptions{}).Get(srv.URL); !errors.As(err, &blocked) {
		t.Fatalf("loopback without AllowPrivate: %v", err)
	}
}
