package remote_test

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

func TestClean(t *testing.T) {
	pass := `pa"ss\word`
	user := "ann@example.org"
	msg := "NO [AUTHENTICATIONFAILED] user ann@example.org password " + pass +
		` quoted "pa\"ss\\word"` + "\r\n\x00next\x1b[31m line \xff"
	got := remote.Clean(msg, pass, user)
	if strings.Contains(got, pass) || strings.Contains(got, user) || strings.Contains(got, `pa\"ss\\word`) {
		t.Fatalf("secret left: %q", got)
	}
	if strings.ContainsAny(got, "\r\n\x00\x1b") || !utf8.ValidString(got) {
		t.Fatalf("not cleaned: %q", got)
	}
	if !strings.Contains(got, "next") {
		t.Fatalf("text lost: %q", got)
	}
	// A user name inside the password must not leave the rest behind.
	if got := remote.Clean("pw annabelle99", "anna", "annabelle99"); got != "pw ***" {
		t.Fatalf("overlap: %q", got)
	}
	long := strings.Repeat("ä", 400)
	if got := remote.Clean(long); len(got) > 300 || !utf8.ValidString(got) || !strings.HasSuffix(got, "…") {
		t.Fatalf("long: %d bytes", len(got))
	}
	if got := remote.Clean("hello", ""); got != "hello" {
		t.Fatalf("empty secret: %q", got)
	}
}

func FuzzClean(f *testing.F) {
	f.Add("NO login failed for bob secret", "secret", "bob")
	f.Add("\xff\x00pass\x01word", "pass word", "x")
	f.Fuzz(func(t *testing.T, msg, pass, user string) {
		got := remote.Clean(msg, pass, user)
		if len(got) > 300 || !utf8.ValidString(got) || strings.ContainsAny(got, "\r\n\x00") {
			t.Fatalf("bad output %q", got)
		}
		if len(pass) >= 4 && utf8.ValidString(pass) && !strings.ContainsAny(pass, " \t\r\n") &&
			isPrintable(pass) && !strings.Contains("***", pass) && strings.Contains(got, pass) {
			t.Fatalf("password in %q", got)
		}
	})
}

func isPrintable(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || r >= 0x80 {
			return false
		}
	}
	return true
}

func TestNormalizePin(t *testing.T) {
	hex := strings.Repeat("ab", 32)
	if remote.NormalizePin(strings.ToUpper(hex)) != hex {
		t.Fatal("upper case")
	}
	colons := strings.TrimSuffix(strings.Repeat("AB:", 32), ":")
	if remote.NormalizePin(colons) != hex {
		t.Fatal("colons")
	}
	if remote.NormalizePin("abc") != "" || remote.NormalizePin(strings.Repeat("zz", 32)) != "" {
		t.Fatal("invalid accepted")
	}
}

func TestValidate(t *testing.T) {
	ok := remote.Creds{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "tls", Username: "a"}, Password: "p"}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, c := range []remote.Creds{
		{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "plain", Username: "a"}, Password: "p"},
		{Endpoint: remote.Endpoint{Host: "bad host", Port: 993, TLS: "tls", Username: "a"}, Password: "p"},
		{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 0, TLS: "tls", Username: "a"}, Password: "p"},
		{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "tls", Username: "a\r\nX"}, Password: "p"},
		{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "tls", Username: "a"}, Password: "p\n"},
		{Endpoint: remote.Endpoint{Host: "imap.example.org", Port: 993, TLS: "tls", Username: "a"}, Password: "p", Pin: "xyz"},
	} {
		if c.Validate() == nil {
			t.Errorf("accepted %+v", c.Endpoint)
		}
	}
}

// handshake runs a TLS handshake against a server with cert (over TCP:
// net.Pipe has no buffer, and both sides may write at once).
func handshake(t *testing.T, cert remotetest.Cert, conf *tls.Config) error {
	t.Helper()
	ln, err := tls.Listen("tcp", "127.0.0.1:0", cert.ServerTLS())
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		c.(*tls.Conn).Handshake()
		c.Close()
	}()
	raw, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	return tls.Client(raw, conf).HandshakeContext(context.Background())
}

func TestNewTLS(t *testing.T) {
	cert := remotetest.SelfSigned(t, "mail.example.org")

	conf, hs := remote.NewTLS("mail.example.org", cert.Fingerprint, nil)
	if conf.MinVersion < tls.VersionTLS12 {
		t.Fatal("old TLS allowed")
	}
	if err := handshake(t, cert, conf); err != nil {
		t.Fatalf("pinned: %v", err)
	}
	if c := hs.Cert(); c == nil || c.Fingerprint != cert.Fingerprint || c.Trusted {
		t.Fatalf("pinned cert = %+v", c)
	}

	conf, hs = remote.NewTLS("mail.example.org", strings.Repeat("0", 64), nil)
	err := handshake(t, cert, conf)
	if !errors.Is(err, remote.ErrPinMismatch) {
		t.Fatalf("mismatch: %v", err)
	}
	if e := remote.Classify(err, hs, remote.CodeTLS); e.Code != remote.CodeCertPinMismatch || e.Cert == nil {
		t.Fatalf("mismatch classified %+v", e)
	}

	conf, hs = remote.NewTLS("mail.example.org", "", nil)
	err = handshake(t, cert, conf)
	if e := remote.Classify(err, hs, remote.CodeTLS); e.Code != remote.CodeCertUntrusted || e.Cert == nil || e.Cert.Fingerprint != cert.Fingerprint {
		t.Fatalf("untrusted classified %+v (%v)", e, err)
	}

	conf, hs = remote.NewTLS("mail.example.org", "", cert.Pool)
	if err := handshake(t, cert, conf); err != nil {
		t.Fatalf("trusted: %v", err)
	}
	if c := hs.Cert(); c == nil || !c.Trusted {
		t.Fatalf("trusted cert = %+v", c)
	}

	// Trusted chain, but for another name.
	conf, hs = remote.NewTLS("other.example.org", "", cert.Pool)
	err = handshake(t, cert, conf)
	if e := remote.Classify(err, hs, remote.CodeTLS); e.Code != remote.CodeCertUntrusted {
		t.Fatalf("wrong name classified %+v", e)
	}
	// Pinned with a valid chain reports Trusted.
	conf, hs = remote.NewTLS("mail.example.org", cert.Fingerprint, cert.Pool)
	if err := handshake(t, cert, conf); err != nil || !hs.Cert().Trusted {
		t.Fatalf("pinned and trusted: %v %+v", err, hs.Cert())
	}
}

func TestClassify(t *testing.T) {
	for err, want := range map[error]string{
		&netguard.BlockedError{Host: "x"}:                       remote.CodeBlockedAddress,
		&netguard.LookupError{Host: "x", Err: errors.New("nx")}: remote.CodeDNS,
		netguard.ErrTooMuch:                                     remote.CodeTooLarge,
		context.DeadlineExceeded:                                remote.CodeTimeout,
		&net.OpError{Op: "dial", Err: errors.New("refused")}:    remote.CodeConnect,
		errors.New("tls: handshake failure"):                    remote.CodeTLS,
		errors.New("something else"):                            remote.CodeProtocol,
		&remote.Error{Code: remote.CodeAuth, Detail: "no"}:      remote.CodeAuth,
	} {
		if got := remote.Classify(err, nil, remote.CodeProtocol).Code; got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	r := remote.Result(nil)
	if !r.OK || r.Code != remote.CodeOK {
		t.Fatalf("nil result %+v", r)
	}
}
