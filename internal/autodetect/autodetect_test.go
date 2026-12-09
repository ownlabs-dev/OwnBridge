package autodetect

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

const sampleConfig = `<?xml version="1.0" encoding="UTF-8"?>
<clientConfig version="1.1">
  <emailProvider id="example.com">
    <domain>example.com</domain>
    <incomingServer type="pop3">
      <hostname>pop.example.com</hostname><port>995</port><socketType>SSL</socketType>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>plain.example.com</hostname><port>143</port><socketType>plain</socketType>
    </incomingServer>
    <incomingServer type="imap">
      <hostname>imap.%EMAILDOMAIN%</hostname><port>993</port><socketType>SSL</socketType>
      <username>%EMAILLOCALPART%</username>
    </incomingServer>
    <outgoingServer type="smtp">
      <hostname>smtp.example.com</hostname><port>587</port><socketType>STARTTLS</socketType>
      <username>%EMAILADDRESS%</username>
    </outgoingServer>
  </emailProvider>
</clientConfig>`

func TestParseAutoconfig(t *testing.T) {
	r, err := ParseAutoconfig([]byte(sampleConfig), "Ann@Example.com")
	if err != nil {
		t.Fatal(err)
	}
	wantIMAP := remote.Endpoint{Host: "imap.example.com", Port: 993, TLS: remote.TLSImplicit, Username: "Ann"}
	wantSMTP := remote.Endpoint{Host: "smtp.example.com", Port: 587, TLS: remote.TLSStartTLS, Username: "Ann@example.com"}
	if r.IMAP != wantIMAP || r.SMTP != wantSMTP || r.Source != SourceAutoconfig {
		t.Fatalf("got %+v", r)
	}
	for _, bad := range []string{
		"", "<clientConfig>", "<html></html>", "not xml",
		`<clientConfig><emailProvider><incomingServer type="imap"><hostname>a b</hostname><port>993</port><socketType>SSL</socketType></incomingServer></emailProvider></clientConfig>`,
		`<clientConfig><emailProvider><incomingServer type="imap"><hostname>x.org</hostname><port>99999</port><socketType>SSL</socketType></incomingServer></emailProvider></clientConfig>`,
		`<?xml version="1.0" encoding="ISO-8859-1"?><clientConfig/>`,
		`<!DOCTYPE x [<!ENTITY e SYSTEM "file:///etc/passwd">]><clientConfig><emailProvider><incomingServer type="imap"><hostname>&e;</hostname></incomingServer></emailProvider></clientConfig>`,
	} {
		if _, err := ParseAutoconfig([]byte(bad), "a@example.com"); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := ParseAutoconfig([]byte(sampleConfig+strings.Repeat(" ", int(MaxAutoconfigBytes))), "a@example.com"); err == nil {
		t.Error("oversized file accepted")
	}
}

func FuzzParseAutoconfig(f *testing.F) {
	f.Add([]byte(sampleConfig), "ann@example.com")
	f.Add([]byte(`<clientConfig><emailProvider><outgoingServer type="smtp"><hostname>%EMAILDOMAIN%</hostname><port>465</port><socketType>SSL</socketType></outgoingServer></emailProvider></clientConfig>`), "x@y.z")
	f.Fuzz(func(t *testing.T, data []byte, address string) {
		r, err := ParseAutoconfig(data, address)
		if err != nil {
			return
		}
		for _, ep := range []remote.Endpoint{r.IMAP, r.SMTP} {
			if ep.Host == "" {
				continue
			}
			if err := ep.Validate(); err != nil {
				t.Fatalf("invalid endpoint %+v: %v", ep, err)
			}
		}
	})
}

func TestSplitAddress(t *testing.T) {
	if l, d, ok := splitAddress(" a.b@Example.ORG. "); !ok || l != "a.b" || d != "example.org" {
		t.Fatalf("%q %q %v", l, d, ok)
	}
	for _, bad := range []string{"", "a", "@x.org", "a@", "a@localhost", "a@1.2.3.4", "a b@x.org", "a@-x.org", "a\nb@x.org"} {
		if _, _, ok := splitAddress(bad); ok {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestBuiltIn(t *testing.T) {
	r, err := Detect(context.Background(), netguard.Policy{}, "ann@mailbox.org")
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != SourceProvider || r.IMAP.Host != "imap.mailbox.org" || r.IMAP.Username != "ann@mailbox.org" ||
		r.SMTP.Port != 465 || r.CalDAVURL == "" {
		t.Fatalf("got %+v", r)
	}
	for _, p := range providers {
		for _, ep := range []remote.Endpoint{p.imap, p.smtp} {
			if err := ep.Validate(); err != nil {
				t.Errorf("%s: %v", p.name, err)
			}
		}
	}
}

// fakeDNS answers from maps and records every name asked.
type fakeDNS struct {
	mu    sync.Mutex
	srv   map[string][]*net.SRV
	txt   map[string][]string
	mx    map[string][]*net.MX
	asked []string
}

func (f *fakeDNS) note(s string) {
	f.mu.Lock()
	f.asked = append(f.asked, s)
	f.mu.Unlock()
}

func (f *fakeDNS) LookupSRV(_ context.Context, service, proto, name string) (string, []*net.SRV, error) {
	key := "_" + service + "._" + proto + "." + name
	f.note(key)
	if a, ok := f.srv[key]; ok {
		return key, a, nil
	}
	return "", nil, &net.DNSError{Err: "no such host", Name: key, IsNotFound: true}
}

func (f *fakeDNS) LookupTXT(_ context.Context, name string) ([]string, error) {
	f.note("TXT " + name)
	return f.txt[name], nil
}

func (f *fakeDNS) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	f.note("MX " + name)
	return f.mx[name], nil
}

func TestSRV(t *testing.T) {
	dns := &fakeDNS{
		srv: map[string][]*net.SRV{
			"_imaps._tcp.example.org":       {{Target: "mail.example.org.", Port: 993}},
			"_submission._tcp.example.org":  {{Target: "smtp.example.org.", Port: 587}},
			"_caldavs._tcp.example.org":     {{Target: "dav.example.org.", Port: 443}},
			"_carddavs._tcp.example.org":    {{Target: "dav.example.org.", Port: 8443}},
			"_submissions._tcp.example.org": {{Target: ".", Port: 0}}, // not offered
		},
		txt: map[string][]string{"_caldavs._tcp.example.org": {"path=/cal/"}},
	}
	r, err := Detector{Guard: netguard.Policy{}, DNS: dns}.Detect(context.Background(), "bob@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != SourceDNS ||
		r.IMAP != (remote.Endpoint{Host: "mail.example.org", Port: 993, TLS: remote.TLSImplicit, Username: "bob@example.org"}) ||
		r.SMTP != (remote.Endpoint{Host: "smtp.example.org", Port: 587, TLS: remote.TLSStartTLS, Username: "bob@example.org"}) ||
		r.CalDAVURL != "https://dav.example.org/cal/" || r.CardDAVURL != "https://dav.example.org:8443/" {
		t.Fatalf("got %+v", r)
	}
}

func TestMX(t *testing.T) {
	dns := &fakeDNS{mx: map[string][]*net.MX{"shop.example": {{Host: "mx00.ionos.de.", Pref: 10}}}}
	// The guard refuses everything, so autoconfig fails without network.
	g := netguard.Policy{Resolver: noAddr{}}
	r, err := Detector{Guard: g, DNS: dns}.Detect(context.Background(), "info@shop.example")
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != SourceMX || r.IMAP.Host != "imap.ionos.de" {
		t.Fatalf("got %+v", r)
	}
	if _, err := (Detector{Guard: g, DNS: &fakeDNS{}}).Detect(context.Background(), "x@nothing.example"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

type noAddr struct{}

func (noAddr) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

// testNet resolves every name to 127.0.0.1 and sends port 443 to the
// test server.
type testNet struct{ port string }

func (testNet) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return []net.IPAddr{{IP: net.IPv4(127, 0, 0, 1)}}, nil
}

func (n testNet) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, _ := net.SplitHostPort(addr)
	if port == "443" {
		port = n.port
	}
	var d net.Dialer
	return d.DialContext(ctx, network, net.JoinHostPort(host, port))
}

func TestAutoconfigOverHTTPS(t *testing.T) {
	cert := remotetest.SelfSigned(t, "autoconfig.example.net", "example.net")
	var hosts []string
	var mu sync.Mutex
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host+r.URL.String())
		mu.Unlock()
		if r.Host == "autoconfig.example.net" && r.URL.Path == "/mail/config-v1.1.xml" {
			w.Header().Set("Content-Type", "text/xml")
			io.WriteString(w, strings.ReplaceAll(sampleConfig, "example.com", "example.net"))
			return
		}
		http.NotFound(w, r)
	}))
	srv.TLS = cert.ServerTLS()
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	tn := testNet{port: port}
	g := netguard.Policy{AllowPrivate: true, Resolver: tn, Dialer: tn, RootCAs: cert.Pool}
	dns := &fakeDNS{}
	r, err := Detector{Guard: g, DNS: dns}.Detect(context.Background(), "ann@example.net")
	if err != nil {
		t.Fatal(err)
	}
	if r.Source != SourceAutoconfig || r.IMAP.Host != "imap.example.net" || r.SMTP.Host != "smtp.example.net" {
		t.Fatalf("got %+v", r)
	}
	// The address itself is never sent; only the domain's own hosts and
	// DNS names are asked.
	for _, h := range hosts {
		if strings.Contains(h, "ann") {
			t.Errorf("address sent: %s", h)
		}
	}
	for _, q := range append(dns.asked, hosts...) {
		if !strings.Contains(q, "example.net") {
			t.Errorf("asked outside the domain: %s", q)
		}
	}
	// Without AllowPrivate the guard refuses the loopback server.
	g.AllowPrivate = false
	if _, err := (Detector{Guard: g, DNS: &fakeDNS{}}).Detect(context.Background(), "ann@example.net"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}
