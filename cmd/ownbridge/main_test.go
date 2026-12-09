package main

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ownlabs-dev/ablage/memstore"
	"github.com/ownlabs-dev/sesam/v2"

	"github.com/ownlabs-dev/ownbridge/internal/api"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd"
	"github.com/ownlabs-dev/ownbridge/internal/oauth"
	"github.com/ownlabs-dev/ownbridge/internal/secrets"
	"github.com/ownlabs-dev/ownbridge/internal/store"
	"github.com/ownlabs-dev/ownbridge/internal/webui"
)

func TestFlagsFromEnv(t *testing.T) {
	var f serveFlags
	fs := serveFlagSet(&f, io.Discard)
	env := map[string]string{"OWNBRIDGE_DATA": "/srv/x", "OWNBRIDGE_PUBLIC_URL": "https://b.example", "OWNBRIDGE_ALLOW_PRIVATE_HOSTS": "true"}
	lookup := func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	if err := parseFlags(fs, []string{"-data", "/cli"}, lookup); err != nil {
		t.Fatal(err)
	}
	if f.data != "/cli" || f.publicURL != "https://b.example" || !f.allowPrivateHosts || f.listen != ":8080" || f.logFormat != "text" {
		t.Fatalf("%+v", f)
	}
	env["OWNBRIDGE_ALLOW_PRIVATE_HOSTS"] = "maybe"
	if err := parseFlags(serveFlagSet(&f, io.Discard), nil, lookup); err == nil {
		t.Fatal("bad bool taken")
	}
	if envName("trusted-proxies") != "OWNBRIDGE_TRUSTED_PROXIES" {
		t.Fatal(envName("trusted-proxies"))
	}
}

func TestCleanPublicURL(t *testing.T) {
	for in, want := range map[string]string{"": "", "https://Bridge.Example.com/": "https://bridge.example.com", "http://localhost:8080": "http://localhost:8080"} {
		if got, err := cleanPublicURL(in); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	for _, bad := range []string{"bridge.example.com", "ftp://x", "https://x/path", "https://u@x", "https://x?q"} {
		if _, err := cleanPublicURL(bad); err == nil {
			t.Errorf("%q taken", bad)
		}
	}
	if _, err := logHandler("xml", io.Discard); err == nil {
		t.Fatal("bad log format taken")
	}
}

func TestHandler(t *testing.T) {
	st, _ := store.New(memstore.New())
	svc, err := control.New(context.Background(), control.Config{Store: st, Secrets: secrets.NewRandom()})
	if err != nil {
		t.Fatal(err)
	}
	h := handler(mountDeps{Control: svc, API: &api.Server{Control: svc}}, webui.Handler(nil))
	for path, want := range map[string]int{"/healthz": 200, "/api/setup": 200, "/": 200, "/mcp/all": 404, "/api/x": 404} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
	var out bytes.Buffer
	if err := run([]string{"version"}, &out, io.Discard); err != nil || out.String() != "ownbridge dev\n" {
		t.Fatalf("%q %v", out.String(), err)
	}
	if err := run([]string{"nope"}, io.Discard, io.Discard); err == nil {
		t.Fatal("unknown command")
	}
}

// With the MCP endpoint and OAuth mounted, their addresses answer as
// programs expect; without a public address OAuth's paths answer 404
// instead of the web interface.
func TestHandlerMounts(t *testing.T) {
	st, _ := store.New(memstore.New())
	var svc *control.Service
	oa, err := oauth.New(oauth.Options{PublicURL: "https://bridge.example.com", Spaces: spaceKind(&svc)})
	if err != nil {
		t.Fatal(err)
	}
	svc, err = control.New(context.Background(), control.Config{Store: st, Secrets: secrets.NewRandom(), PublicURL: "https://bridge.example.com",
		AuthPlugins: []sesam.Plugin{oa.Plugin()}})
	if err != nil {
		t.Fatal(err)
	}
	apiSrv := &api.Server{Control: svc}
	oa.Attach(svc, apiSrv.SessionSecret, apiSrv.ClientIP)
	apiSrv.OAuthConsent = oa.ConsentHandler(api.ActorOf)
	h := handler(mountDeps{Control: svc, API: apiSrv, MCP: mcpd.New(mcpd.Options{Control: svc, OAuth: oa}), OAuth: oa}, webui.Handler(nil))
	for _, c := range []struct {
		method, path string
		want         int
		body         string
	}{
		{"POST", "/mcp/all", 401, ""},
		{"POST", "/mcp", 401, ""},
		{"POST", "/mcp/a/x", 401, ""},
		{"GET", "/.well-known/oauth-authorization-server", 200, `"issuer":"https://bridge.example.com"`},
		{"GET", "/.well-known/oauth-protected-resource/mcp/all", 404, ""},
		{"GET", "/.well-known/other", 404, ""},
		{"GET", "/oauth/nope", 404, ""},
		{"GET", "/api/oauth/requests/x", 401, ""},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(c.method, c.path, strings.NewReader("{}")))
		if rec.Code != c.want || !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s %s: %d %s", c.method, c.path, rec.Code, rec.Body.String())
		}
	}
	h = handler(mountDeps{Control: svc, API: apiSrv}, webui.Handler(nil))
	for _, p := range []string{"/.well-known/oauth-authorization-server", "/oauth/authorize"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
		if rec.Code != 404 {
			t.Errorf("%s without OAuth: %d", p, rec.Code)
		}
	}
}
