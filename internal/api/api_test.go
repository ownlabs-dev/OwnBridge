package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ablage/memstore"

	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

// accountPassword must never come back in any answer.
const accountPassword = "Acc0unt-Secret-Pa55"

type fakeRemote struct{}

func (fakeRemote) TestAccount(ctx context.Context, t control.AccountTest) (control.TestReport, error) {
	return control.TestReport{IMAP: control.TestResult{OK: true, Detail: "* OK " + t.IMAP.Password}, SMTP: control.TestResult{OK: true}}, nil
}

func (fakeRemote) Autodetect(ctx context.Context, address string) (control.Detected, error) {
	return control.Detected{IMAP: control.ServerSettings{Host: "imap.example.com", Port: 993, TLS: "tls"}, Source: "builtin"}, nil
}

type harness struct {
	t      *testing.T
	srv    *httptest.Server
	svc    *control.Service
	bodies []string // every answer, to look for secrets
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	st, err := store.New(memstore.New())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := control.New(context.Background(), control.Config{Store: st, Secrets: secrets.NewRandom(),
		PublicURL: "https://bridge.example.com", Remote: fakeRemote{}})
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, svc: svc}
	h.srv = httptest.NewServer((&Server{Control: svc}).Handler())
	t.Cleanup(h.srv.Close)
	return h
}

type client struct {
	h *harness
	c *http.Client
}

func (h *harness) client() *client {
	jar, _ := cookiejar.New(nil)
	return &client{h: h, c: &http.Client{Jar: jar}}
}

// do sends a request (with the request header unless noHeader) and
// decodes the answer into out when given.
func (c *client) do(method, path string, body any, out any, noHeader ...bool) (int, http.Header) {
	c.h.t.Helper()
	var rd io.Reader
	if body != nil {
		switch b := body.(type) {
		case string:
			rd = strings.NewReader(b)
		default:
			raw, _ := json.Marshal(b)
			rd = bytes.NewReader(raw)
		}
	}
	req, _ := http.NewRequest(method, c.h.srv.URL+path, rd)
	if len(noHeader) == 0 || !noHeader[0] {
		req.Header.Set(RequestHeader, "1")
	}
	resp, err := c.c.Do(req)
	if err != nil {
		c.h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	c.h.bodies = append(c.h.bodies, string(raw))
	if out != nil && len(raw) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			c.h.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
	return resp.StatusCode, resp.Header
}

type apiErr struct {
	Error  string            `json:"error"`
	Code   string            `json:"code"`
	Params map[string]string `json:"params"`
}

func (c *client) want(status int, method, path string, body any, out any) {
	c.h.t.Helper()
	got, _ := c.do(method, path, body, nil)
	raw := c.h.bodies[len(c.h.bodies)-1]
	if got != status {
		c.h.t.Fatalf("%s %s: %d, want %d (%s)", method, path, got, status, raw)
	}
	if out != nil {
		if err := json.Unmarshal([]byte(raw), out); err != nil {
			c.h.t.Fatalf("%s %s: %v: %s", method, path, err, raw)
		}
	}
}

var setupCodeRe = regexp.MustCompile(`^[A-Z0-9-]+$`)

func TestSetupFlowAndSecrets(t *testing.T) {
	h := newHarness(t)
	ann := h.client()

	var setup struct{ Needed bool }
	if st, hdr := ann.do("GET", "/api/setup", nil, &setup); st != 200 || !setup.Needed || hdr.Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %+v %v", st, setup, hdr)
	}
	// Changing requests need the request header, also before sign-in.
	var e apiErr
	if st, _ := ann.do("POST", "/api/setup", map[string]string{"code": "x"}, &e, true); st != 403 || e.Code != "request_header_missing" {
		t.Fatalf("%d %+v", st, e)
	}
	if st, _ := ann.do("POST", "/api/setup", map[string]string{"code": "WRONG", "email": "ann@example.com", "password": "long-enough-pw"}, &e); st != 400 || e.Code != "setup_code_wrong" || e.Params == nil {
		t.Fatalf("%d %+v", st, e)
	}
	code := h.svc.SetupCode()
	if !setupCodeRe.MatchString(code) {
		t.Fatalf("code %q", code)
	}
	var me struct {
		ID, Email, Language string
		Admin               bool
	}
	if st, _ := ann.do("POST", "/api/setup", map[string]string{"code": code, "email": "ann@example.com", "password": "long-enough-pw"}, &me); st != 201 || !me.Admin {
		t.Fatalf("%d %+v", st, me)
	}
	ann.want(200, "GET", "/api/me", nil, &me)
	if me.Email != "ann@example.com" {
		t.Fatalf("%+v", me)
	}
	ann.do("GET", "/api/setup", nil, &setup)
	if setup.Needed {
		t.Fatal("setup still needed")
	}
	ann.want(409, "POST", "/api/setup", map[string]string{"code": code, "email": "x@example.com", "password": "long-enough-pw"}, nil)
	ann.want(200, "PATCH", "/api/me", map[string]string{"language": "de"}, &me)
	if me.Language != "de" {
		t.Fatal("language")
	}

	// Somebody else, not signed in.
	anon := h.client()
	anon.want(401, "GET", "/api/me", nil, nil)
	anon.want(401, "GET", "/api/accounts", nil, nil)
	anon.want(401, "POST", "/api/auth/signin", map[string]string{"email": "ann@example.com", "password": "wrong-password"}, nil)

	// Autodetect and an account with a password.
	var det control.Detected
	ann.want(200, "POST", "/api/autodetect", map[string]string{"address": "ann@work.example"}, &det)
	var spaces []control.Space
	ann.want(200, "GET", "/api/spaces", nil, &spaces)
	if len(spaces) != 1 || spaces[0].Slug != "all" || spaces[0].URL != "https://bridge.example.com/mcp/all" {
		t.Fatalf("%+v", spaces)
	}
	accBody := map[string]any{
		"name": "Work", "address": "ann@work.example",
		"imap":      map[string]any{"host": "imap.example.com", "port": 993, "tls": "tls"},
		"smtp":      map[string]any{"host": "smtp.example.com", "port": 465, "tls": "tls"},
		"passwords": map[string]any{"imap": accountPassword},
		"spaces":    []string{spaces[0].ID},
	}
	var rep control.TestReport
	ann.want(200, "POST", "/api/accounts/test", accBody, &rep)
	if !rep.IMAP.OK || !strings.Contains(rep.IMAP.Detail, "***") {
		t.Fatalf("%+v", rep)
	}
	var acc control.Account
	if st, _ := ann.do("POST", "/api/accounts", accBody, &acc); st != 201 || !acc.Has.IMAP || acc.SpaceSlug == "" || strings.Contains(acc.SpaceSlug, "ann") {
		t.Fatalf("%d %+v", st, acc)
	}
	ann.want(200, "GET", "/api/accounts", nil, nil)
	ann.want(200, "GET", "/api/accounts/"+acc.ID, nil, nil)
	// A partial change keeps everything else, including the password.
	var upd control.Account
	ann.want(200, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"display_name": "Ann A.", "identities": []map[string]string{{"address": "info@work.example"}}}, &upd)
	if upd.DisplayName != "Ann A." || upd.IMAP.Host != "imap.example.com" || !upd.Has.IMAP || len(upd.Identities) != 1 {
		t.Fatalf("%+v", upd)
	}
	ann.want(200, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"name": "Work 2"}, &upd)
	if len(upd.Identities) != 1 || upd.Name != "Work 2" {
		t.Fatalf("identities lost: %+v", upd)
	}
	ann.want(200, "POST", "/api/accounts/test", map[string]any{"id": acc.ID, "address": "ann@work.example",
		"imap": map[string]any{"host": "imap.example.com", "port": 993, "tls": "tls"},
		"smtp": map[string]any{"host": "smtp.example.com", "port": 465, "tls": "tls"}}, &rep)
	// With only the id, the stored account is tested (the account's page).
	rep = control.TestReport{}
	ann.want(200, "POST", "/api/accounts/test", map[string]any{"id": acc.ID}, &rep)
	if !rep.IMAP.OK || !strings.Contains(rep.IMAP.Detail, "***") {
		t.Fatalf("%+v", rep)
	}
	ann.want(200, "GET", "/api/accounts/"+acc.ID, nil, &upd)
	if upd.CheckedAt == nil || upd.CheckCode != "" || upd.Protocol != control.ProtocolIMAP {
		t.Fatalf("check not kept: %+v", upd)
	}
	// A JMAP server needs a password when it is added; the out-of-office
	// server moving needs the IMAP password again.
	ann.want(400, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"protocol": "jmap", "jmap": map[string]any{"url": "https://jmap.example.com/jmap"}}, nil)
	ann.want(400, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"sieve": map[string]any{"host": "sieve.example.com"}}, nil)
	ann.want(200, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"protocol": "jmap", "jmap": map[string]any{"url": "https://jmap.example.com/jmap"},
		"passwords": map[string]any{"jmap": "jmap-password"}}, &upd)
	if upd.Protocol != control.ProtocolJMAP || upd.JMAP.URL != "https://jmap.example.com/jmap" || !upd.Has.JMAP || upd.Sieve.Port != 0 {
		t.Fatalf("%+v", upd)
	}
	ann.want(200, "PATCH", "/api/accounts/"+acc.ID, map[string]any{"protocol": "imap"}, &upd)
	if upd.Protocol != control.ProtocolIMAP || upd.JMAP.URL == "" {
		t.Fatalf("%+v", upd)
	}
	// Activity entries have an id (the web's list key).
	var entries []control.Activity
	ann.want(200, "GET", "/api/activity?limit=5", nil, &entries)
	if len(entries) == 0 || entries[0].ID == "" {
		t.Fatalf("%+v", entries)
	}

	// Spaces and accesses.
	var sp control.Space
	if st, _ := ann.do("POST", "/api/spaces", map[string]any{"name": "Team", "accounts": []map[string]any{{"account_id": acc.ID, "send": true,
		"allowed_recipients": []string{"@Partner.example"}}}}, &sp); st != 201 || sp.Slug != "team" || sp.Accounts[0].Address != "ann@work.example" {
		t.Fatalf("%d %+v", st, sp)
	}
	ann.want(200, "PATCH", "/api/spaces/"+sp.ID, map[string]any{"name": "Team 2"}, &sp)
	if sp.Name != "Team 2" || len(sp.Accounts) != 1 || !sp.Accounts[0].Send {
		t.Fatalf("partial space change lost accounts: %+v", sp)
	}
	ann.want(400, "POST", "/api/spaces", map[string]any{"name": "x", "slug": "oauth"}, nil)
	var na control.NewAccess
	if st, _ := ann.do("POST", "/api/spaces/"+sp.ID+"/accesses", map[string]any{"name": "Claude", "no_send": true}, &na); st != 201 || !strings.HasPrefix(na.Token, "obr_") {
		t.Fatalf("%d %+v", st, na)
	}
	var accesses []map[string]any
	ann.want(200, "GET", "/api/spaces/"+sp.ID+"/accesses", nil, &accesses)
	if len(accesses) != 1 {
		t.Fatalf("%+v", accesses)
	}
	if _, err := h.svc.ResolveToken(context.Background(), na.Token, "team"); err != nil {
		t.Fatal(err)
	}
	var pending []control.PendingView
	ann.want(200, "GET", "/api/pending", nil, &pending)
	ann.want(404, "POST", "/api/pending/nope/send", nil, nil)
	ann.want(200, "GET", "/api/activity?limit=5", nil, nil)

	// A second user sees none of it: every answer is "not found".
	var bobUser control.User
	ann.want(201, "POST", "/api/users", map[string]any{"email": "bob@example.com", "password": "long-enough-pw"}, &bobUser)
	var users []control.User
	ann.want(200, "GET", "/api/users", nil, &users)
	if len(users) != 2 {
		t.Fatalf("%+v", users)
	}
	ann.want(200, "PATCH", "/api/users/"+bobUser.ID, map[string]any{"max_spaces": 3}, &bobUser)
	if bobUser.MaxSpaces != 3 {
		t.Fatalf("%+v", bobUser)
	}
	bob := h.client()
	bob.want(200, "POST", "/api/auth/signin", map[string]string{"email": "bob@example.com", "password": "long-enough-pw"}, nil)
	bob.want(403, "GET", "/api/users", nil, nil)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/accounts/" + acc.ID}, {"PATCH", "/api/accounts/" + acc.ID}, {"DELETE", "/api/accounts/" + acc.ID},
		{"GET", "/api/spaces/" + sp.ID}, {"PATCH", "/api/spaces/" + sp.ID}, {"DELETE", "/api/spaces/" + sp.ID},
		{"GET", "/api/spaces/" + sp.ID + "/accesses"}, {"POST", "/api/spaces/" + sp.ID + "/accesses"},
		{"DELETE", "/api/accesses/" + na.Access.ID}, {"GET", "/api/spaces/" + acc.SpaceID},
	} {
		var body any
		if c.method == "POST" || c.method == "PATCH" {
			body = map[string]any{"name": "x"}
		}
		var e apiErr
		if st, _ := bob.do(c.method, c.path, body, &e); st != 404 || e.Code == "" {
			t.Errorf("bob %s %s: %d %+v", c.method, c.path, st, e)
		}
	}
	var bobAccounts []control.Account
	bob.want(200, "GET", "/api/accounts", nil, &bobAccounts)
	if len(bobAccounts) != 0 {
		t.Fatal("bob sees ann's accounts")
	}
	ann.want(200, "GET", "/api/accounts/"+acc.ID, nil, nil) // still there

	// Signing out ends the session.
	bob.want(204, "POST", "/api/auth/signout", nil, nil)
	bob.want(401, "GET", "/api/me", nil, nil)
	ann.want(204, "DELETE", "/api/accesses/"+na.Access.ID, nil, nil)
	ann.want(204, "DELETE", "/api/accounts/"+acc.ID, nil, nil)

	// The account password is in no answer at all.
	for _, b := range h.bodies {
		if strings.Contains(b, accountPassword) {
			t.Fatalf("account password in an answer: %s", b)
		}
	}
}

func TestRequestChecks(t *testing.T) {
	h := newHarness(t)
	c := h.client()
	// Another site's page.
	req, _ := http.NewRequest("POST", h.srv.URL+"/api/auth/signin", strings.NewReader(`{}`))
	req.Header.Set(RequestHeader, "1")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatalf("cross-site %d", resp.StatusCode)
	}
	// More than 1 MB.
	var e apiErr
	big := `{"email": "` + strings.Repeat("a", 2<<20) + `"}`
	if st, _ := c.do("POST", "/api/auth/signin", big, &e); st != 413 || e.Code != "body_too_large" {
		t.Fatalf("%d %+v", st, e)
	}
	if st, _ := c.do("POST", "/api/auth/signin", "not json", &e); st != 400 || e.Code != "bad_json" {
		t.Fatalf("%d %+v", st, e)
	}
	if st, _ := c.do("GET", "/api/nothing", nil, &e); st != 404 || e.Code != "no_such_endpoint" {
		t.Fatalf("%d %+v", st, e)
	}
	if st, _ := c.do("GET", "/api/oauth/requests/x", nil, &e); st != 501 || e.Code != "oauth_unavailable" {
		t.Fatalf("%d %+v", st, e)
	}
}
