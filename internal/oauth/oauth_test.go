package oauth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/oauthserver"

	"github.com/ownlabs-dev/ownbridge/internal/api"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd/mcpdtest"
	"github.com/ownlabs-dev/ownbridge/internal/oauth"
	"github.com/ownlabs-dev/ownbridge/internal/store"
)

const redirectURI = "http://127.0.0.1:47123/callback"

type env struct {
	*mcpdtest.Env
	t      *testing.T
	url    string
	oa     *oauth.Server
	ann    control.Actor
	secret string // ann's session
	// skew moves the OAuth server's clock (nanoseconds).
	skew *atomic.Int64
}

func newEnv(t *testing.T) *env { return newEnvWith(t, nil) }

// newEnvWith sets the server up with opt applied to its options. The test
// client is a trusted proxy: requests set their client's address with
// X-Forwarded-For.
func newEnvWith(t *testing.T, opt func(*oauth.Options)) *env {
	t.Helper()
	srv := httptest.NewUnstartedServer(nil)
	base := "http://" + srv.Listener.Addr().String()
	var st *store.Store
	skew := &atomic.Int64{}
	o := oauth.Options{PublicURL: base, Spaces: func(ctx context.Context, slug string) (string, bool, error) {
		sp, err := st.SpaceBySlug(ctx, slug)
		if errors.Is(err, store.ErrNotFound) {
			return "", false, nil
		}
		return sp.Kind, err == nil, err
	}, Now: func() time.Time { return time.Now().Add(time.Duration(skew.Load())) }}
	if opt != nil {
		opt(&o)
	}
	oa, err := oauth.New(o)
	if err != nil {
		t.Fatal(err)
	}
	e := &env{Env: mcpdtest.New(t, base, oa.Plugin()), t: t, url: base, oa: oa, skew: skew}
	st = e.Store
	apiSrv := &api.Server{Control: e.Control, TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}}
	oa.Attach(e.Control, apiSrv.SessionSecret, apiSrv.ClientIP)
	apiSrv.OAuthConsent = oa.ConsentHandler(api.ActorOf)
	mux := http.NewServeMux()
	mux.Handle("/api/", apiSrv.Handler())
	oa.Mount(mux)
	mcpd.New(mcpd.Options{Control: e.Control, OAuth: oa, Backend: &mcpd.Backend{Mail: e.Mail, Accounts: e.Accounts},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}).Mount(mux)
	srv.Config.Handler = mux
	srv.Start()
	t.Cleanup(srv.Close)
	e.ann, e.secret = e.User("ann@example.com")
	return e
}

// noRedirect is a client that shows redirects instead of following them.
var noRedirect = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (e *env) do(method, path, secret string, body io.Reader, header map[string]string) (*http.Response, []byte) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.url+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if secret != "" {
		req.AddCookie(&http.Cookie{Name: api.SessionCookie, Value: secret})
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp, b
}

func (e *env) form(path string, v url.Values) (int, map[string]any) {
	e.t.Helper()
	resp, b := e.do("POST", path, "", strings.NewReader(v.Encode()), map[string]string{"Content-Type": "application/x-www-form-urlencoded"})
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

// register registers a program and returns its client id.
func (e *env) register() string {
	e.t.Helper()
	body := `{"client_name":"Claude","client_uri":"https://claude.ai","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"none"}`
	resp, b := e.do("POST", oauth.RegisterPath, "", strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusCreated {
		e.t.Fatalf("register: %d %s", resp.StatusCode, b)
	}
	var out struct {
		ClientID string `json:"client_id"`
	}
	json.Unmarshal(b, &out)
	return out.ClientID
}

type pkce struct{ verifier, challenge string }

func newPKCE() pkce {
	v := strings.Repeat("v", 20) + base64.RawURLEncoding.EncodeToString([]byte("a code verifier of enough length"))
	sum := sha256.Sum256([]byte(v))
	return pkce{v, base64.RawURLEncoding.EncodeToString(sum[:])}
}

func (e *env) authorizeURL(client, resource string, p pkce) string {
	q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirectURI}, "state": {"st4te"},
		"code_challenge": {p.challenge}, "code_challenge_method": {"S256"}, "resource": {resource}, "scope": {"mcp"}}
	return oauth.AuthorizePath + "?" + q.Encode()
}

// consentID follows the authorization to the consent page and returns the
// request's id there.
func (e *env) consentID(path, secret string) string {
	e.t.Helper()
	for range 3 {
		resp, b := e.do("GET", path, secret, nil, nil)
		if resp.StatusCode != http.StatusFound {
			e.t.Fatalf("%s: %d %s", path, resp.StatusCode, b)
		}
		loc := resp.Header.Get("Location")
		if id, ok := strings.CutPrefix(loc, "/#/connect/"); ok {
			return id
		}
		path = loc
	}
	e.t.Fatal("no consent page")
	return ""
}

func (e *env) consent(id, secret string) (int, map[string]any) {
	e.t.Helper()
	resp, b := e.do("GET", "/api/oauth/requests/"+id, secret, nil, nil)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return resp.StatusCode, out
}

func (e *env) answer(id, secret string, approve, readOnly bool) (int, string) {
	e.t.Helper()
	body := `{"approve":` + boolStr(approve) + `,"read_only":` + boolStr(readOnly) + `,"no_send":false}`
	resp, b := e.do("POST", "/api/oauth/requests/"+id, secret, strings.NewReader(body),
		map[string]string{"Content-Type": "application/json", api.RequestHeader: "1"})
	var out struct {
		Redirect string `json:"redirect"`
	}
	json.Unmarshal(b, &out)
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, string(b)
	}
	return resp.StatusCode, out.Redirect
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// token exchanges the code in a redirect.
func (e *env) token(client, redirect, resource string, p pkce) (access, refresh string) {
	e.t.Helper()
	u, err := url.Parse(redirect)
	if err != nil || !strings.HasPrefix(redirect, redirectURI) {
		e.t.Fatalf("redirect %q", redirect)
	}
	if u.Query().Get("state") != "st4te" || u.Query().Get("iss") != e.url {
		e.t.Fatalf("redirect %q", redirect)
	}
	code, out := e.form(oauth.TokenPath, url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")},
		"code_verifier": {p.verifier}, "client_id": {client}, "redirect_uri": {redirectURI}, "resource": {resource}})
	if code != http.StatusOK {
		e.t.Fatalf("token: %d %v", code, out)
	}
	return out["access_token"].(string), out["refresh_token"].(string)
}

func (e *env) mcpStatus(path, token string) int {
	e.t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`
	resp, _ := e.do("POST", path, "", strings.NewReader(body), map[string]string{"Content-Type": "application/json",
		"Accept": "application/json, text/event-stream", "Authorization": "Bearer " + token})
	return resp.StatusCode
}

func TestMetadata(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	sp := e.Space(e.ann, "Work", control.SpaceAccount{AccountID: acc.ID})

	resp, b := e.do("GET", oauth.ServerMetadataPath, "", nil, nil)
	var md map[string]any
	json.Unmarshal(b, &md)
	if resp.StatusCode != 200 || md["issuer"] != e.url || md["authorization_endpoint"] != e.url+"/oauth/authorize" ||
		md["token_endpoint"] != e.url+"/oauth/token" || md["registration_endpoint"] != e.url+"/oauth/register" ||
		md["revocation_endpoint"] != e.url+"/oauth/revoke" || md["introspection_endpoint"] != nil ||
		md["client_id_metadata_document_supported"] != true {
		t.Fatalf("server metadata: %d %v", resp.StatusCode, md)
	}
	for _, c := range []struct {
		path, resource string
	}{
		{"/.well-known/oauth-protected-resource/mcp/" + sp.Slug, e.url + "/mcp/" + sp.Slug},
		{"/.well-known/oauth-protected-resource/mcp/a/" + acc.SpaceSlug, e.url + "/mcp/a/" + acc.SpaceSlug},
	} {
		resp, b := e.do("GET", c.path, "", nil, nil)
		var rm map[string]any
		json.Unmarshal(b, &rm)
		if resp.StatusCode != 200 || rm["resource"] != c.resource || !slices.Equal(toStrings(rm["authorization_servers"]), []string{e.url}) {
			t.Fatalf("%s: %d %s", c.path, resp.StatusCode, b)
		}
	}
	// Unknown spaces and the wrong form have none.
	for _, p := range []string{"/.well-known/oauth-protected-resource/mcp/nope", "/.well-known/oauth-protected-resource/mcp/a/" + sp.Slug,
		"/.well-known/oauth-protected-resource/mcp/" + acc.SpaceSlug} {
		if resp, _ := e.do("GET", p, "", nil, nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
	// The MCP endpoint's 401 names the space's metadata.
	resp, _ = e.do("POST", "/mcp/"+sp.Slug, "", strings.NewReader("{}"), map[string]string{"Content-Type": "application/json"})
	if want := `resource_metadata="` + e.url + `/.well-known/oauth-protected-resource/mcp/` + sp.Slug + `"`; resp.StatusCode != 401 ||
		!strings.Contains(resp.Header.Get("WWW-Authenticate"), want) {
		t.Fatalf("401: %d %q", resp.StatusCode, resp.Header.Get("WWW-Authenticate"))
	}
}

func toStrings(v any) []string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		s, _ := x.(string)
		out = append(out, s)
	}
	return out
}

// The whole flow as a program and a person go through it: register,
// authorize (not signed in yet), sign in, consent with narrowing, token,
// MCP calls; then the person disconnects the program.
func TestFullFlow(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	sp := e.Space(e.ann, "Work", control.SpaceAccount{AccountID: acc.ID, Drafts: true, Send: true})
	other := e.Space(e.ann, "Home", control.SpaceAccount{AccountID: acc.ID})
	resource := e.url + "/mcp/" + sp.Slug
	client := e.register()
	p := newPKCE()

	// Not signed in: the browser goes to the consent page, which signs
	// the person in first.
	id := e.consentID(e.authorizeURL(client, resource, p), "")
	if code, _ := e.consent(id, ""); code != http.StatusUnauthorized {
		t.Fatalf("consent without sign-in: %d", code)
	}
	code, v := e.consent(id, e.secret)
	if code != http.StatusOK || v["client_name"] != "Claude" || v["client_uri"] != "https://claude.ai" || v["redirect_host"] != "127.0.0.1:47123" {
		t.Fatalf("consent: %d %v", code, v)
	}
	space, _ := v["space"].(map[string]any)
	accounts, _ := space["accounts"].([]any)
	if space["name"] != "Work" || len(accounts) != 1 || accounts[0].(map[string]any)["address"] != "ann@example.org" {
		t.Fatalf("consent space: %v", space)
	}
	// Someone else signed in does not see it.
	_, bobSecret := e.User("bob@example.com")
	if code, _ := e.consent(id, bobSecret); code != http.StatusNotFound {
		t.Fatalf("bob: %d", code)
	}

	code, redirect := e.answer(id, e.secret, true, true)
	if code != http.StatusOK {
		t.Fatalf("approve: %d %s", code, redirect)
	}
	if code, _ := e.answer(id, e.secret, true, true); code != http.StatusNotFound {
		t.Fatalf("answered twice: %d", code)
	}
	access, refresh := e.token(client, redirect, resource, p)

	// The access is listed with the space, narrowed to read only.
	list, err := e.Control.Accesses(context.Background(), e.ann, sp.ID)
	if err != nil || len(list) != 1 || list[0].Kind != "oauth" || !list[0].ReadOnly || list[0].ClientName != "Claude" {
		t.Fatalf("accesses: %+v %v", list, err)
	}

	// MCP works with the token at exactly this address, read only.
	cs, err := mcpdtest.Connect(t, e.url+"/mcp/"+sp.Slug, access)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name == "save_draft" || tool.Name == "send_message" {
			t.Fatalf("read only access lists %s", tool.Name)
		}
	}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "list_mailboxes", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_mailboxes: %v %+v", err, res)
	}
	// Refused at every other address.
	for _, p := range []string{"/mcp/" + other.Slug, "/mcp", "/mcp/a/" + acc.SpaceSlug, "/mcp/a/" + sp.Slug} {
		if s := e.mcpStatus(p, access); s != http.StatusUnauthorized {
			t.Fatalf("token at %s: %d", p, s)
		}
	}

	// Signed in, the same program for the same space goes back at once.
	p2 := newPKCE()
	resp, b := e.do("GET", e.authorizeURL(client, resource, p2), e.secret, nil, nil)
	if loc := resp.Header.Get("Location"); resp.StatusCode != http.StatusFound || !strings.HasPrefix(loc, redirectURI) {
		t.Fatalf("again: %d %q %s", resp.StatusCode, loc, b)
	}

	// Disconnecting in the web interface ends it all at once.
	if err := e.Control.DeleteAccess(context.Background(), e.ann, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if s := e.mcpStatus("/mcp/"+sp.Slug, access); s != http.StatusUnauthorized {
		t.Fatalf("after disconnect: %d", s)
	}
	if code, out := e.form(oauth.TokenPath, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}, "client_id": {client}}); code != http.StatusBadRequest {
		t.Fatalf("refresh after disconnect: %d %v", code, out)
	}
	// And the next authorization asks again.
	id = e.consentID(e.authorizeURL(client, resource, newPKCE()), e.secret)
	if code, _ := e.consent(id, e.secret); code != http.StatusOK {
		t.Fatalf("consent again: %d", code)
	}
	code, redirect = e.answer(id, e.secret, false, false)
	if u, _ := url.Parse(redirect); code != http.StatusOK || u.Query().Get("error") != "access_denied" {
		t.Fatalf("deny: %d %s", code, redirect)
	}
}

func TestResourceChecks(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	client := e.register()

	// A resource that is not a space's address goes back to the program.
	for _, res := range []string{"https://evil.example/mcp/" + acc.SpaceSlug, e.url + "/mcp/" + acc.SpaceSlug, e.url + "/mcp/nope", e.url + "/mcp"} {
		resp, _ := e.do("GET", e.authorizeURL(client, res, newPKCE()), e.secret, nil, nil)
		u, _ := url.Parse(resp.Header.Get("Location"))
		if resp.StatusCode != http.StatusFound || u.Query().Get("error") != "invalid_target" {
			t.Fatalf("%s: %d %s", res, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
	// No resource at all: the person is told to use a space's address.
	q := url.Values{"response_type": {"code"}, "client_id": {client}, "redirect_uri": {redirectURI}, "code_challenge": {newPKCE().challenge},
		"code_challenge_method": {"S256"}}
	if resp, _ := e.do("GET", oauth.AuthorizePath+"?"+q.Encode(), e.secret, nil, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("no resource: %d", resp.StatusCode)
	}

	// Another person's space: the consent page does not show it.
	bob, bobSecret := e.User("bob@example.com")
	bobAcc := e.Account(bob, "bob@example.org", mcpdtest.Servers{})
	id := e.consentID(e.authorizeURL(client, e.url+"/mcp/a/"+bobAcc.SpaceSlug, newPKCE()), e.secret)
	if code, _ := e.consent(id, e.secret); code != http.StatusNotFound {
		t.Fatalf("ann at bob's space: %d", code)
	}
	_ = bobSecret

	// A token for one space with a resource of another at the token
	// endpoint is refused.
	p := newPKCE()
	resource := e.url + "/mcp/a/" + acc.SpaceSlug
	id = e.consentID(e.authorizeURL(client, resource, p), e.secret)
	_, redirect := e.answer(id, e.secret, true, false)
	u, _ := url.Parse(redirect)
	code, out := e.form(oauth.TokenPath, url.Values{"grant_type": {"authorization_code"}, "code": {u.Query().Get("code")},
		"code_verifier": {p.verifier}, "client_id": {client}, "redirect_uri": {redirectURI}, "resource": {e.url + "/mcp/a/" + bobAcc.SpaceSlug}})
	if code != http.StatusBadRequest || out["error"] != "invalid_target" {
		t.Fatalf("other resource at the token endpoint: %d %v", code, out)
	}
}

// Revoking the refresh token at the revocation endpoint ends the grant
// and removes the access.
func TestRevokeEndsAccess(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	client := e.register()
	p := newPKCE()
	resource := e.url + "/mcp/a/" + acc.SpaceSlug
	id := e.consentID(e.authorizeURL(client, resource, p), e.secret)
	_, redirect := e.answer(id, e.secret, true, false)
	access, refresh := e.token(client, redirect, resource, p)
	if s := e.mcpStatus("/mcp/a/"+acc.SpaceSlug, access); s != http.StatusOK {
		t.Fatalf("before: %d", s)
	}
	if code, out := e.form(oauth.RevokePath, url.Values{"token": {refresh}, "client_id": {client}}); code != http.StatusOK {
		t.Fatalf("revoke: %d %v", code, out)
	}
	if s := e.mcpStatus("/mcp/a/"+acc.SpaceSlug, access); s != http.StatusUnauthorized {
		t.Fatalf("after: %d", s)
	}
	list, _ := e.Control.Accesses(context.Background(), e.ann, acc.SpaceID)
	if len(list) != 0 {
		t.Fatalf("access left: %+v", list)
	}
}

func TestRegistrationLimit(t *testing.T) {
	e := newEnv(t)
	for i := 0; i < 20; i++ {
		e.register()
	}
	body := `{"client_name":"x","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"none"}`
	resp, _ := e.do("POST", oauth.RegisterPath, "", strings.NewReader(body), map[string]string{"Content-Type": "application/json"})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("21st registration: %d", resp.StatusCode)
	}
}

// registerFrom registers a program from the client address ip.
func (e *env) registerFrom(ip string) int {
	e.t.Helper()
	body := `{"client_name":"x","redirect_uris":["` + redirectURI + `"],"token_endpoint_auth_method":"none"}`
	resp, _ := e.do("POST", oauth.RegisterPath, "", strings.NewReader(body),
		map[string]string{"Content-Type": "application/json", "X-Forwarded-For": ip})
	return resp.StatusCode
}

// Registrations count per IPv6 /64, not per address: one host has
// billions of addresses.
func TestRegistrationLimitPerNetwork(t *testing.T) {
	e := newEnv(t)
	for i := 1; i <= 20; i++ {
		if code := e.registerFrom("2001:db8:1:2::" + strconv.FormatInt(int64(i), 16)); code != http.StatusCreated {
			t.Fatalf("registration %d: %d", i, code)
		}
	}
	if code := e.registerFrom("2001:db8:1:2:ffff::1"); code != http.StatusTooManyRequests {
		t.Fatalf("21st registration from the same /64: %d", code)
	}
	if code := e.registerFrom("2001:db8:1:3::1"); code != http.StatusCreated {
		t.Fatalf("another /64: %d", code)
	}
}

// An authorization request with a huge query is refused instead of being
// kept for someone to sign in.
func TestAuthorizeQueryLimit(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	client := e.register()
	path := e.authorizeURL(client, e.url+"/mcp/a/"+acc.SpaceSlug, newPKCE())
	if resp, _ := e.do("GET", path+"&x="+strings.Repeat("a", 9<<10), "", nil, nil); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("long query: %d", resp.StatusCode)
	}
	if resp, _ := e.do("GET", path+"&x="+strings.Repeat("a", 4<<10), "", nil, nil); resp.StatusCode != http.StatusFound {
		t.Fatalf("query of 4 KB: %d", resp.StatusCode)
	}
}

// Requests of people not signed in yet are kept per client network: one
// network pushes out its own oldest, not everybody else's.
func TestPendingSignInsPerNetwork(t *testing.T) {
	e := newEnv(t)
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	client := e.register()
	path := e.authorizeURL(client, e.url+"/mcp/a/"+acc.SpaceSlug, newPKCE())
	start := func(ip string) string {
		t.Helper()
		resp, b := e.do("GET", path, "", nil, map[string]string{"X-Forwarded-For": ip})
		id, ok := strings.CutPrefix(resp.Header.Get("Location"), "/#/connect/")
		if resp.StatusCode != http.StatusFound || !ok {
			t.Fatalf("from %s: %d %s", ip, resp.StatusCode, b)
		}
		return id
	}
	mine := start("198.51.100.7")
	var first, last string
	for i := range 30 {
		id := start("2001:db8:9:9::" + strconv.Itoa(i+1))
		if i == 0 {
			first = id
		}
		last = id
	}
	if code, _ := e.consent(first, e.secret); code != http.StatusNotFound {
		t.Fatalf("the network's oldest request: %d", code)
	}
	for _, id := range []string{last, mine} {
		if code, v := e.consent(id, e.secret); code != http.StatusOK {
			t.Fatalf("%s: %d %v", id, code, v)
		}
	}
}

// metadataServer serves client metadata documents at /c/<n> over TLS.
func metadataServer(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"client_id": srv.URL + r.URL.Path, "client_name": "Doc",
			"redirect_uris": []string{redirectURI}, "token_endpoint_auth_method": "none"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

// Programs identified by the address of their metadata document become
// rows when OwnBridge first sees them: their number per client network is
// limited at every endpoint that takes a client id, and unused ones are
// removed like self-registered programs.
func TestMetadataClients(t *testing.T) {
	docs := metadataServer(t)
	e := newEnvWith(t, func(o *oauth.Options) { o.HTTPClient = docs.Client() })
	ip := map[string]string{"X-Forwarded-For": "203.0.113.50"}
	tokenStatus := func(client string) int {
		t.Helper()
		v := url.Values{"grant_type": {"authorization_code"}, "code": {"nope"}, "code_verifier": {newPKCE().verifier},
			"client_id": {client}, "redirect_uri": {redirectURI}}
		resp, _ := e.do("POST", oauth.TokenPath, "", strings.NewReader(v.Encode()),
			map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Forwarded-For": ip["X-Forwarded-For"]})
		return resp.StatusCode
	}
	for i := 1; i <= 20; i++ {
		if code := tokenStatus(docs.URL + "/c/" + strconv.Itoa(i)); code != http.StatusBadRequest {
			t.Fatalf("program %d: %d", i, code)
		}
	}
	if code := tokenStatus(docs.URL + "/c/21"); code != http.StatusTooManyRequests {
		t.Fatalf("21st program at the token endpoint: %d", code)
	}
	// Known programs go on.
	if code := tokenStatus(docs.URL + "/c/1"); code != http.StatusBadRequest {
		t.Fatalf("known program: %d", code)
	}
	v := url.Values{"token": {"x"}, "client_id": {docs.URL + "/c/22"}}
	resp, _ := e.do("POST", oauth.RevokePath, "", strings.NewReader(v.Encode()),
		map[string]string{"Content-Type": "application/x-www-form-urlencoded", "X-Forwarded-For": ip["X-Forwarded-For"]})
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("new program at the revocation endpoint: %d", resp.StatusCode)
	}
	acc := e.Account(e.ann, "ann@example.org", mcpdtest.Servers{})
	resp, _ = e.do("GET", e.authorizeURL(docs.URL+"/c/23", e.url+"/mcp/a/"+acc.SpaceSlug, newPKCE()), e.secret, nil, ip)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("new program at the authorization endpoint: %d", resp.StatusCode)
	}

	// After a day, the unused ones are gone.
	plugin := e.oa.Plugin().(*oauthserver.Plugin)
	if _, err := plugin.Client(context.Background(), docs.URL+"/c/1"); err != nil {
		t.Fatal(err)
	}
	e.skew.Store(int64(25 * time.Hour))
	if err := e.oa.PruneClients(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Client(context.Background(), docs.URL+"/c/1"); !errors.Is(err, sesam.ErrNotFound) {
		t.Fatalf("unused program still there: %v", err)
	}
}
