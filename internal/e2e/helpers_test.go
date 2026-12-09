//go:build e2e

// Package e2e is the end-to-end test: a real OwnMail as the remote mail
// server, a running OwnBridge, a real MCP client. scripts/e2e.sh starts
// both servers and runs it; see there for the environment it reads.
package e2e

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-sasl"
	"github.com/emersion/go-smtp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// env is what scripts/e2e.sh hands over.
type env struct {
	BridgeURL     string // http://127.0.0.1:port of OwnBridge (its -public-url)
	SetupCode     string // OwnBridge's setup code from its log
	BridgeData    string // OwnBridge's data directory
	BridgeLog     string // OwnBridge's log file
	MailHTTP      string // host:port of OwnMail's -listen (plain HTTP)
	MailHostname  string // OwnMail's -hostname
	IMAPS         string // host:port of OwnMail's -imaps
	Submissions   string // host:port of OwnMail's -submissions (implicit TLS)
	Domain        string // the mail domain (example.test)
	AlicePassword string
	BobPassword   string
}

func loadEnv(t *testing.T) env {
	t.Helper()
	get := func(k string) string {
		v := os.Getenv(k)
		if v == "" {
			t.Fatalf("%s is not set; run scripts/e2e.sh", k)
		}
		return v
	}
	return env{
		BridgeURL:     strings.TrimRight(get("E2E_BRIDGE_URL"), "/"),
		SetupCode:     get("E2E_BRIDGE_SETUP_CODE"),
		BridgeData:    get("E2E_BRIDGE_DATA"),
		BridgeLog:     get("E2E_BRIDGE_LOG"),
		MailHTTP:      get("E2E_MAIL_HTTP"),
		MailHostname:  get("E2E_MAIL_HOSTNAME"),
		IMAPS:         get("E2E_MAIL_IMAPS"),
		Submissions:   get("E2E_MAIL_SUBMISSIONS"),
		Domain:        get("E2E_MAIL_DOMAIN"),
		AlicePassword: get("E2E_ALICE_PASSWORD"),
		BobPassword:   get("E2E_BOB_PASSWORD"),
	}
}

func (e env) alice() string { return "alice@" + e.Domain }
func (e env) bob() string   { return "bob@" + e.Domain }

// ---- DAV in front of OwnMail ----

// davProxy serves OwnMail's calendars and contacts over HTTPS with a
// self-signed certificate, as a reverse proxy in front of a real OwnMail
// does (OwnMail's -listen is plain HTTP and answers DAV only under the mail
// server's name). OwnBridge speaks DAV only over https.
func davProxy(t *testing.T, e env) *httptest.Server {
	t.Helper()
	target := &url.URL{Scheme: "http", Host: e.MailHTTP}
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = e.MailHostname
		},
	}
	srv := httptest.NewUnstartedServer(rp)
	// OwnBridge's first connection test refuses the certificate on purpose.
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

// ---- TLS pinned like OwnBridge does it ----

// pinnedTLS trusts exactly the certificate with the SHA-256 fingerprint
// (hex) of its leaf, as OwnBridge's pin does.
func pinnedTLS(fingerprint string) *tls.Config {
	want := normFP(fingerprint)
	return &tls.Config{
		InsecureSkipVerify: true, // replaced by the pin check below
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("no certificate")
			}
			if fp(cs.PeerCertificates[0]) != want {
				return errors.New("certificate does not match the pin")
			}
			return nil
		},
	}
}

func fp(c *x509.Certificate) string {
	s := sha256.Sum256(c.Raw)
	return hex.EncodeToString(s[:])
}

func normFP(s string) string {
	return strings.ToLower(strings.NewReplacer(":", "", " ", "").Replace(s))
}

// ---- OwnBridge's web API ----

type apiClient struct {
	t    *testing.T
	base string
	hc   *http.Client
}

func newAPI(t *testing.T, base string) *apiClient {
	jar, _ := cookiejar.New(nil)
	return &apiClient{t: t, base: base, hc: &http.Client{Jar: jar, Timeout: 2 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// do sends a JSON request and decodes the answer into out (if not nil);
// it fails the test unless the status is want.
func (a *apiClient) do(method, path string, body any, want int, out any) {
	a.t.Helper()
	status, raw := a.raw(method, path, body)
	if status != want {
		a.t.Fatalf("%s %s: status %d, want %d: %s", method, path, status, want, raw)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			a.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

func (a *apiClient) raw(method, path string, body any) (int, []byte) {
	a.t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, a.base+path, rd)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Ownbridge-Request", "1")
	resp, err := a.hc.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// ---- MCP ----

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

// mcpConnect connects a real MCP client to endpoint with token.
func mcpConnect(ctx context.Context, endpoint, token string) (*mcp.ClientSession, error) {
	hc := &http.Client{Timeout: 2 * time.Minute, Transport: bearer{token, http.DefaultTransport}}
	c := mcp.NewClient(&mcp.Implementation{Name: "ownbridge-e2e", Version: "1"}, nil)
	return c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: hc, MaxRetries: -1, DisableStandaloneSSE: true}, nil)
}

type mcpT struct {
	t   *testing.T
	ctx context.Context
	s   *mcp.ClientSession
}

func (m mcpT) toolNames() []string {
	m.t.Helper()
	res, err := m.s.ListTools(m.ctx, nil)
	if err != nil {
		m.t.Fatalf("list tools: %v", err)
	}
	var names []string
	for _, tl := range res.Tools {
		names = append(names, tl.Name)
	}
	return names
}

// call calls a tool that must succeed and returns its structured content
// and its text.
func (m mcpT) call(name string, args map[string]any) (map[string]any, string) {
	m.t.Helper()
	res, err := m.s.CallTool(m.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		m.t.Fatalf("%s: %v", name, err)
	}
	text := contentText(res)
	if res.IsError {
		m.t.Fatalf("%s(%v): tool error: %s", name, args, text)
	}
	out := map[string]any{}
	if res.StructuredContent != nil {
		b, _ := json.Marshal(res.StructuredContent)
		_ = json.Unmarshal(b, &out)
	}
	return out, text
}

// fail calls a tool that must fail and returns the error text.
func (m mcpT) fail(name string, args map[string]any) string {
	m.t.Helper()
	res, err := m.s.CallTool(m.ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		m.t.Fatalf("%s(%v): succeeded, want an error: %s", name, args, contentText(res))
	}
	return contentText(res)
}

func contentText(res *mcp.CallToolResult) string {
	var sb strings.Builder
	for _, c := range res.Content {
		switch v := c.(type) {
		case *mcp.TextContent:
			sb.WriteString(v.Text)
		case *mcp.EmbeddedResource:
			if v.Resource != nil {
				sb.WriteString(v.Resource.Text)
				sb.Write(v.Resource.Blob)
			}
		}
	}
	return sb.String()
}

// ---- Values out of structured content ----

func str(v any) string {
	s, _ := v.(string)
	return s
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func obj(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// ---- OwnMail directly ----

// smtpSend submits a raw message at OwnMail's submission port (implicit TLS).
func smtpSend(e env, pin, user, pass, from string, to []string, msg string) error {
	c, err := smtp.DialTLS(e.Submissions, pinnedTLS(pin))
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.Auth(sasl.NewPlainClient("", user, pass)); err != nil {
		return err
	}
	if err := c.SendMail(from, to, strings.NewReader(msg)); err != nil {
		return err
	}
	return c.Quit()
}

// imapSubjects lists the subjects of the messages in folder.
func imapSubjects(e env, pin, user, pass, folder string) ([]string, error) {
	c, err := imapclient.DialTLS(e.IMAPS, &imapclient.Options{TLSConfig: pinnedTLS(pin)})
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if err := c.Login(user, pass).Wait(); err != nil {
		return nil, err
	}
	sel, err := c.Select(folder, &imap.SelectOptions{ReadOnly: true}).Wait()
	if err != nil {
		return nil, err
	}
	if sel.NumMessages == 0 {
		return nil, nil
	}
	var seq imap.SeqSet
	seq.AddRange(1, sel.NumMessages)
	msgs, err := c.Fetch(seq, &imap.FetchOptions{Envelope: true}).Collect()
	if err != nil {
		return nil, err
	}
	var out []string
	for _, m := range msgs {
		if m.Envelope != nil {
			out = append(out, m.Envelope.Subject)
		}
	}
	return out, nil
}

// imapFolderWithRole names the folder of the special-use attribute
// (e.g. imap.MailboxAttrSent).
func imapFolderWithRole(e env, pin, user, pass string, role imap.MailboxAttr) (string, error) {
	c, err := imapclient.DialTLS(e.IMAPS, &imapclient.Options{TLSConfig: pinnedTLS(pin)})
	if err != nil {
		return "", err
	}
	defer c.Close()
	if err := c.Login(user, pass).Wait(); err != nil {
		return "", err
	}
	boxes, err := c.List("", "*", nil).Collect()
	if err != nil {
		return "", err
	}
	for _, b := range boxes {
		for _, a := range b.Attrs {
			if a == role {
				return b.Mailbox, nil
			}
		}
	}
	return "", fmt.Errorf("no folder with %s", role)
}

func count(list []string, want string) int {
	n := 0
	for _, s := range list {
		if s == want {
			n++
		}
	}
	return n
}

// eventually retries f until it returns nil or the time is up.
func eventually(t *testing.T, what string, d time.Duration, f func() error) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		err := f()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %v", what, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
