package webui

import (
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestHandler(t *testing.T) {
	app := fstest.MapFS{
		"index.html":    {Data: []byte("<html>app</html>")},
		"assets/app.js": {Data: []byte("js")},
	}
	h := Handler(app)
	for _, c := range []struct {
		path, want, cache string
		code              int
	}{
		{"/", "app", "no-cache", 200},
		{"/spaces/abc", "app", "no-cache", 200},
		{"/accounts", "app", "no-cache", 200},
		{"/assets/app.js", "js", "immutable", 200},
		{"/assets/gone.js", "", "", 404},
		{"/api", "", "", 404},
		{"/api/me", "", "", 404},
		{"/mcp", "", "", 404},
		{"/mcp/all", "", "", 404},
		{"/oauth/authorize", "", "", 404},
		{"/.well-known/oauth-protected-resource", "", "", 404},
		{"/healthz", "", "", 404},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
		if rec.Code != c.code || !strings.Contains(rec.Body.String(), c.want) || !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s: %d %q %q", c.path, rec.Code, rec.Body, rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("%s: no CSP", c.path)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("POST", "/", nil))
	if rec.Code != 405 {
		t.Fatalf("POST %d", rec.Code)
	}
	if Build(app) == "" || Build(nil) != "" {
		t.Fatal("build")
	}
}

func TestPlaceholder(t *testing.T) {
	h := Handler(nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "not included") {
		t.Fatalf("%d %q", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/spaces", nil))
	if rec.Code != 404 {
		t.Fatalf("%d", rec.Code)
	}
	// Without index.html it is no app either.
	if Handler(fstest.MapFS{"x.js": {Data: []byte("x")}}) == nil {
		t.Fatal("nil handler")
	}
}
