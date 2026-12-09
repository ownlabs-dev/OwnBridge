package sieve

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/netguard"
	"github.com/ownlabs-dev/ownbridge/internal/remote"
	"github.com/ownlabs-dev/ownbridge/internal/remote/remotetest"
)

func dialFake(t *testing.T, f *fakeServer) *Client {
	t.Helper()
	c, err := Dial(t.Context(), remotetest.Guard(), f.creds())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Logout() })
	return c
}

func wantCode(t *testing.T, err error, code string) *remote.Error {
	t.Helper()
	var e *remote.Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v (%T), want *remote.Error %s", err, err, code)
	}
	if e.Code != code {
		t.Fatalf("code = %s (%s), want %s", e.Code, e.Detail, code)
	}
	return e
}

func TestDialStartTLSAndCaps(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	c := dialFake(t, f)
	caps := c.Caps()
	if caps.Implementation != "Fake Sieve" || caps.Version != "1.0" || caps.MaxRedirects != 4 || caps.StartTLS {
		t.Fatalf("caps = %+v", caps)
	}
	if !caps.Has("vacation") || !caps.Has("DATE") || caps.Has("variables") {
		t.Fatalf("extensions = %v", caps.Extensions)
	}
	if strings.Join(caps.SASL, " ") != "PLAIN LOGIN" || strings.Join(caps.Notify, " ") != "mailto" {
		t.Fatalf("caps = %+v", caps)
	}
	if c.Cert() == nil || c.Cert().Fingerprint != f.cert.Fingerprint {
		t.Fatalf("cert = %+v", c.Cert())
	}
	f.mu.Lock()
	got := strings.Join(f.commands, " ")
	f.mu.Unlock()
	if got != "STARTTLS AUTHENTICATE CAPABILITY" {
		t.Fatalf("commands = %s", got)
	}
}

func TestDialImplicitTLSWithRoots(t *testing.T) {
	f := startFake(t, remote.TLSImplicit)
	g := remotetest.Guard()
	g.RootCAs = f.cert.Pool
	cr := f.creds()
	cr.Pin = ""
	c, err := Dial(t.Context(), g, cr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Logout()
	if !c.Caps().Has("vacation") {
		t.Fatal("no vacation")
	}
}

func TestStartTLSMissing(t *testing.T) {
	f := startFake(t, "plain")
	_, err := Dial(t.Context(), remotetest.Guard(), f.creds())
	wantCode(t, err, remote.CodeStartTLSMissing)
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.commands {
		if c == "AUTHENTICATE" {
			t.Fatal("signed in without TLS")
		}
	}
}

func TestStartTLSInjection(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	f.set(func() { f.injectAfterStartTLS = "OK \"injected\"\r\n" })
	_, err := Dial(t.Context(), remotetest.Guard(), f.creds())
	wantCode(t, err, remote.CodeProtocol)
}

func TestUntrustedCertificate(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	cr := f.creds()
	cr.Pin = ""
	r, _ := Test(t.Context(), remotetest.Guard(), cr)
	if r.Code != remote.CodeCertUntrusted || r.Cert == nil || r.Cert.Fingerprint != f.cert.Fingerprint {
		t.Fatalf("result = %+v", r)
	}
	cr.Pin = strings.Repeat("ab", 32)
	r, _ = Test(t.Context(), remotetest.Guard(), cr)
	if r.Code != remote.CodeCertPinMismatch || r.Cert == nil {
		t.Fatalf("result = %+v", r)
	}
}

func TestAuthFailureHidesPassword(t *testing.T) {
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			f := startFake(t, remote.TLSStartTLS)
			f.set(func() { f.sasl = mech })
			cr := f.creds()
			cr.Password = "wrong-Secret-123"
			_, err := Dial(t.Context(), remotetest.Guard(), cr)
			e := wantCode(t, err, remote.CodeAuth)
			if strings.Contains(err.Error(), cr.Password) || strings.Contains(err.Error(), testUser) {
				t.Fatalf("error shows a secret: %v", err)
			}
			if !strings.Contains(e.Detail, "Authentication failed") {
				t.Fatalf("detail = %q", e.Detail)
			}
			r, _ := Test(t.Context(), remotetest.Guard(), cr)
			if r.Code != remote.CodeAuth || strings.Contains(r.Detail, cr.Password) || r.Cert == nil {
				t.Fatalf("result = %+v", r)
			}
		})
	}
}

// A server that repeats the sign-in data as the client sent it (base64:
// the PLAIN response, the LOGIN user name and password) does not get them
// into error texts either.
func TestAuthFailureHidesEncodedSecrets(t *testing.T) {
	for _, mech := range []string{"PLAIN", "LOGIN"} {
		t.Run(mech, func(t *testing.T) {
			f := startFake(t, remote.TLSStartTLS)
			f.set(func() { f.sasl, f.echoEncoded = mech, true })
			cr := f.creds()
			cr.Password = "wrong-Secret-123"
			b64 := base64.StdEncoding.EncodeToString
			encoded := []string{b64([]byte("\x00" + cr.Username + "\x00" + cr.Password)), b64([]byte(cr.Username)), b64([]byte(cr.Password))}
			_, err := Dial(t.Context(), remotetest.Guard(), cr)
			e := wantCode(t, err, remote.CodeAuth)
			if !strings.Contains(e.Detail, "Authentication failed, got") {
				t.Fatalf("detail = %q", e.Detail)
			}
			r, _ := Test(t.Context(), remotetest.Guard(), cr)
			for _, s := range encoded {
				if strings.Contains(err.Error(), s) || strings.Contains(r.Detail, s) {
					t.Fatalf("error shows %q: %v / %q", s, err, r.Detail)
				}
			}
		})
	}
}

func TestLoginOnly(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	f.set(func() { f.sasl = "LOGIN" })
	c := dialFake(t, f)
	if _, err := c.ListScripts(); err != nil {
		t.Fatal(err)
	}
}

func TestNoMechanism(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	f.set(func() { f.sasl = "SCRAM-SHA-256" })
	_, err := Dial(t.Context(), remotetest.Guard(), f.creds())
	wantCode(t, err, remote.CodeAuth)
}

func TestScripts(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	f.set(func() { f.literalNames = true })
	c := dialFake(t, f)
	body := "require \"fileinto\";\r\n# \"quotes\" \\ and {5}\r\nif true { keep; }\r\n# Grüße\r\n"
	if err := c.PutScript("my script", body); err != nil {
		t.Fatal(err)
	}
	if err := c.PutScript("other", "keep;"); err != nil {
		t.Fatal(err)
	}
	if err := c.SetActive("my script"); err != nil {
		t.Fatal(err)
	}
	list, err := c.ListScripts()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0] != (Script{"my script", true}) || list[1] != (Script{"other", false}) {
		t.Fatalf("list = %+v", list)
	}
	got, err := c.GetScript("my script")
	if err != nil || got != body {
		t.Fatalf("GetScript = %q, %v", got, err)
	}
	_, err = c.GetScript("missing")
	wantCode(t, err, remote.CodeNotFound)
	wantCode(t, c.DeleteScript("my script"), remote.CodeProtocol) // active
	if err := c.SetActive(""); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteScript("my script"); err != nil {
		t.Fatal(err)
	}
	// The connection is still fine after NO answers.
	if list, err = c.ListScripts(); err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	f.mu.Lock()
	cmds := strings.Join(f.commands, " ")
	f.mu.Unlock()
	if !strings.Contains(cmds, "CHECKSCRIPT PUTSCRIPT") {
		t.Fatalf("commands = %s", cmds)
	}
}

func TestPutScriptRejected(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	c := dialFake(t, f)
	e := wantCode(t, c.PutScript("x", "REJECT me"), remote.CodeProtocol)
	if !strings.Contains(e.Detail, "syntax error") {
		t.Fatalf("detail = %q", e.Detail)
	}
	f.mu.Lock()
	_, stored := f.scripts["x"]
	f.mu.Unlock()
	if stored {
		t.Fatal("stored a rejected script")
	}
	// Without VERSION there is no CHECKSCRIPT.
	f2 := startFake(t, remote.TLSStartTLS)
	f2.set(func() { f2.version = false })
	c2 := dialFake(t, f2)
	if err := c2.PutScript("y", "keep;"); err != nil {
		t.Fatal(err)
	}
	f2.mu.Lock()
	defer f2.mu.Unlock()
	for _, cmd := range f2.commands {
		if cmd == "CHECKSCRIPT" {
			t.Fatal("CHECKSCRIPT without VERSION")
		}
	}
}

func TestInvalidNames(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	c := dialFake(t, f)
	for _, n := range []string{"", "a\r\nLOGOUT", "x\x00", strings.Repeat("a", 600)} {
		wantCode(t, c.PutScript(n, "keep;"), remote.CodeProtocol)
	}
	wantCode(t, c.PutScript("x", "\xff"), remote.CodeProtocol)
	wantCode(t, c.PutScript("x", strings.Repeat("a", MaxScript+1)), remote.CodeTooLarge)
}

func TestTooLarge(t *testing.T) {
	cases := map[string]string{
		"literal": "{300000}\r\n",
		"line":    `"` + strings.Repeat("a", MaxLine+10) + "\"\r\nOK\r\n",
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			f := startFake(t, remote.TLSStartTLS)
			c := dialFake(t, f)
			f.set(func() { f.raw["GETSCRIPT"] = raw })
			_, err := c.GetScript("x")
			wantCode(t, err, remote.CodeTooLarge)
			// Broken afterwards.
			_, err = c.ListScripts()
			wantCode(t, err, remote.CodeConnect)
		})
	}
}

func TestBudget(t *testing.T) {
	old := ControlBytes
	ControlBytes = 4096
	defer func() { ControlBytes = old }()
	f := startFake(t, remote.TLSStartTLS)
	c := dialFake(t, f)
	big := strings.Repeat("x", 8000)
	f.set(func() { f.scripts["big"] = big })
	_, err := c.GetScript("big")
	wantCode(t, err, remote.CodeTooLarge)
}

func TestBadAnswers(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown":  "WHAT \"now\"\r\n",
		"escape":   "\"a\\x\"\r\nOK\r\n",
		"two":      "{1}\r\na\r\n{1}\r\nb\r\nOK\r\n",
		"code":     "NO ( \"x\"\r\n",
		"literal":  "{abc}\r\n",
		"trailing": "OK \"a\" \"b\"\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			f := startFake(t, remote.TLSStartTLS)
			c := dialFake(t, f)
			f.set(func() { f.raw["GETSCRIPT"] = raw })
			_, err := c.GetScript("x")
			wantCode(t, err, remote.CodeProtocol)
		})
	}
}

func TestBye(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	c := dialFake(t, f)
	f.set(func() { f.raw["LISTSCRIPTS"] = "BYE (TRYLATER) \"Server shutting down for " + testUser + "\"\r\n" })
	_, err := c.ListScripts()
	e := wantCode(t, err, remote.CodeConnect)
	if strings.Contains(e.Detail, testUser) {
		t.Fatalf("detail = %q", e.Detail)
	}
	_, err = c.ListScripts()
	wantCode(t, err, remote.CodeConnect)
}

func TestContextEndsConnection(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	ctx, cancel := context.WithCancel(t.Context())
	c, err := Dial(ctx, remotetest.Guard(), f.creds())
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	time.Sleep(20 * time.Millisecond)
	if _, err := c.ListScripts(); err == nil {
		t.Fatal("works after cancel")
	}
	c.Logout()
}

func TestTestResult(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	f.set(func() { f.scripts["a"] = "keep;"; f.scripts["b"] = "keep;" })
	r, info := Test(t.Context(), remotetest.Guard(), f.creds())
	if !r.OK || r.Folders != 2 || r.Cert == nil || !info.Vacation || info.Implementation != "Fake Sieve" {
		t.Fatalf("result = %+v, info = %+v", r, info)
	}
	f.set(func() { f.sieve = "fileinto" })
	r, info = Test(t.Context(), remotetest.Guard(), f.creds())
	if !r.OK || info.Vacation {
		t.Fatalf("result = %+v, info = %+v", r, info)
	}
}

func TestBlockedAddress(t *testing.T) {
	f := startFake(t, remote.TLSStartTLS)
	r, _ := Test(t.Context(), netguard.Policy{}, f.creds())
	if r.Code != remote.CodeBlockedAddress {
		t.Fatalf("result = %+v", r)
	}
}

func TestParseResponse(t *testing.T) {
	for in, want := range map[string]response{
		"OK\r\n":                                  {kind: "OK"},
		"ok \"Done\"\r\n":                         {kind: "OK", text: "Done"},
		"NO (QUOTA/MAXSIZE) \"Too big\"\r\n":      {kind: "NO", code: "QUOTA/MAXSIZE", text: "Too big"},
		"OK (TAG {3}\r\nabc) \"done\"\r\n":        {kind: "OK", code: "TAG", codeArg: "abc", text: "done"},
		"OK (SASL \"abc\")\r\n":                   {kind: "OK", code: "SASL", codeArg: "abc"},
		"BYE (REFERRAL \"sieve://x\") \"go\"\r\n": {kind: "BYE", code: "REFERRAL", codeArg: "sieve://x", text: "go"},
		"NO {10+}\r\nhello\r\nyou\r\n":            {kind: "NO", text: "hello\r\nyou"},
		"NO (WARNINGS) \"a \\\"b\\\" \\\\c\"\r\n": {kind: "NO", code: "WARNINGS", text: `a "b" \c`},
	} {
		r := newReader(strings.NewReader(in))
		toks, err := r.readTokens()
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		got, ok, err := parseResponse(toks)
		if err != nil || !ok || got != want {
			t.Fatalf("%q: %+v %v %v", in, got, ok, err)
		}
	}
	for _, in := range []string{"\"a\r\n", "\"a\x00\"\r\n", "{5}\r\nab", "OK (\r\n", "NO () \"x\"\r\n", "OK \"a\r\n"} {
		r := newReader(bufio.NewReader(strings.NewReader(in)))
		toks, err := r.readTokens()
		if err == nil {
			_, _, err = parseResponse(toks)
		}
		if err == nil {
			t.Fatalf("%q: no error", in)
		}
	}
}

// FuzzReader: any answer is read without a panic, and within the bounds.
func FuzzReader(f *testing.F) {
	f.Add("OK (TAG {3}\r\nabc) \"done\"\r\n")
	f.Add("\"SIEVE\" {5+}\r\nfoo b\r\nOK\r\n")
	f.Add("NO (QUOTA/MAXSIZE) \"a\\\\b\"\r\n")
	f.Add("{99999999999}\r\n")
	f.Fuzz(func(t *testing.T, in string) {
		r := newReader(strings.NewReader(in))
		for range 8 {
			toks, err := r.readTokens()
			if err != nil {
				return
			}
			if len(toks) == 0 || len(toks) > maxTokens {
				t.Fatalf("%d tokens", len(toks))
			}
			parseResponse(toks)
		}
	})
}
