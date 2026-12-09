package main

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/api"
	"github.com/ownlabs-dev/ownbridge/internal/control"
	"github.com/ownlabs-dev/ownbridge/internal/mcpd"
	"github.com/ownlabs-dev/ownbridge/internal/oauth"
)

// Time limits of the HTTP server, so a slow or stalled client cannot hold
// a connection forever (from ownmail internal/timeouts, main; kept here
// until OwnBridge has its own package for them). OwnBridge normally sits
// behind a reverse proxy with its own limits; these are the second line.
const (
	// readHeaderTimeout bounds reading the request headers.
	readHeaderTimeout = 10 * time.Second
	// readTimeout bounds reading a whole request; API bodies are at most
	// 1 MB, MCP requests 32 MB.
	readTimeout = 2 * time.Minute
	// writeTimeout bounds a request from the end of its headers until the
	// answer is written, including the work on remote servers (a search
	// stops after 10 s, a connection test after 90 s).
	writeTimeout = 5 * time.Minute
	// idleTimeout is longer than the 2 minutes common reverse proxies keep
	// idle connections to their upstream, so the proxy, not OwnBridge,
	// closes them.
	idleTimeout = 3 * time.Minute
	// maxHeaderBytes bounds the request line and headers (Go's default is
	// 1 MB): an OAuth authorization request is at most 8 KB
	// (internal/oauth), and nothing else needs long headers either.
	maxHeaderBytes = 64 << 10
)

func newHTTPServer(addr string, h http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}
}

// mountDeps are what the layers mounted later need from serve.
type mountDeps struct {
	Control *control.Service
	API     *api.Server
	// PublicURL is -public-url without a trailing slash ("" when unset).
	PublicURL string
	// AllowPrivateHosts is -allow-private-hosts (internal/netguard).
	AllowPrivateHosts bool
	Version           string
	// MCP serves the MCP endpoints; nil leaves them unmounted (404).
	MCP *mcpd.Handler
	// OAuth is the authorization server; nil (no -public-url) answers 404
	// below /oauth/ and /.well-known/.
	OAuth *oauth.Server
}

// mounts register the handlers of the other layers on the main mux:
//
//	/mcp, /mcp/{slug}, /mcp/a/{slug}   internal/mcpd
//	/oauth/…, /.well-known/…           internal/oauth (and the protected
//	                                   resource metadata per space address)
var mounts = []func(mux *http.ServeMux, d mountDeps){mountMCP, mountOAuth}

func mountMCP(mux *http.ServeMux, d mountDeps) {
	if d.MCP != nil {
		d.MCP.Mount(mux)
	}
}

func mountOAuth(mux *http.ServeMux, d mountDeps) {
	// Not the web interface: programs look for documents here.
	mux.Handle("/oauth/", http.NotFoundHandler())
	mux.Handle("/.well-known/", http.NotFoundHandler())
	if d.OAuth != nil {
		d.OAuth.Mount(mux)
	}
}

// handler routes the main HTTP listener:
//
//	/healthz      200 "ok" when the database answers (no sign-in)
//	/api/...      the web interface's API
//	(mounts)      MCP endpoints, OAuth
//	everything    the web interface
func handler(d mountDeps, ui http.Handler) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", healthz(d.Control))
	mux.Handle("/api/", d.API.Handler())
	mux.Handle("/api", http.RedirectHandler("/api/", http.StatusMovedPermanently))
	for _, m := range mounts {
		m(mux, d)
	}
	mux.Handle("/", ui)
	return mux
}

// healthz answers 200 "ok" when the database answers, 503 otherwise, for
// container health checks. It says nothing else about the server.
func healthz(svc *control.Service) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if err := svc.Health(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, "unavailable\n")
			return
		}
		io.WriteString(w, "ok\n")
	}
}
