// Package webui serves the web interface: a single-page app built from
// web/ into dist/. The built app is only embedded with the "webui" build
// tag, so plain `go build` and `go test` work without running the web
// build first; without it "/" answers a short note.
package webui

// From ownmail internal/webui (main), adapted: one app instead of two,
// OwnBridge's reserved paths.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

const indexFile = "index.html"

// reserved are path prefixes other handlers answer (the API, the MCP
// endpoints, OAuth). Should a request for one of them reach this handler
// anyway, it gets 404 and never the app's page, so a mistyped API or MCP
// address doesn't answer with HTML.
var reserved = []string{"/api", "/mcp", "/oauth", "/.well-known", "/healthz"}

func isReserved(p string) bool {
	for _, r := range reserved {
		if p == r || strings.HasPrefix(p, r+"/") {
			return true
		}
	}
	return false
}

// ContentSecurityPolicy is sent with every answer of the web interface.
// Scripts and style sheets only come from OwnBridge itself; index.html has
// no inline script.
const ContentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; " +
	"img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; " +
	"base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// placeholder is the page while no web interface is built in.
const placeholder = "OwnBridge is running. The web interface is not included in this build; the API is available under /api.\n"

// Build names the built web app: a short hash of its index file, which
// lists every script and style sheet by their content-hashed names, so it
// changes whenever the app does. The API sends it with every answer; a
// page that sees a different one than it started with reloads itself. ""
// when no app is built in.
func Build(fsys fs.FS) string {
	if fsys == nil {
		return ""
	}
	b, err := fs.ReadFile(fsys, indexFile)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Handler serves fsys as a single-page app: existing files as they are,
// every other page address gets index.html, so deep links survive a
// reload. Reserved paths are never answered here. A nil fsys, or one
// without index.html, means no app is built in: "/" answers a short note.
func Handler(fsys fs.FS) http.Handler {
	if fsys != nil && !isFile(fsys, indexFile) {
		fsys = nil
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", ContentSecurityPolicy)

		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if isReserved(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		if fsys == nil {
			if r.URL.Path != "/" {
				http.NotFound(w, r)
				return
			}
			h.Set("Content-Type", "text/plain; charset=utf-8")
			h.Set("Cache-Control", "no-cache")
			io.WriteString(w, placeholder)
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" || !isFile(fsys, name) {
			// A script or style sheet that is gone (an older page after an
			// update) is not a page: no app in its place.
			if strings.HasPrefix(name, "assets/") {
				http.NotFound(w, r)
				return
			}
			name = indexFile
		}
		switch {
		case name == indexFile:
			h.Set("Cache-Control", "no-cache")
		case strings.HasPrefix(name, "assets/"):
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		serveFile(w, r, fsys, name)
	})
}

func isFile(fsys fs.FS, name string) bool {
	info, err := fs.Stat(fsys, name)
	return err == nil && info.Mode().IsRegular()
}

func serveFile(w http.ResponseWriter, r *http.Request, fsys fs.FS, name string) {
	f, err := fsys.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	rs, ok := f.(io.ReadSeeker)
	if !ok {
		b, err := io.ReadAll(f)
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		rs = bytes.NewReader(b)
	}
	// ServeContent sets the content type from the extension and handles HEAD
	// and conditional requests; it never lists directories.
	http.ServeContent(w, r, name, time.Time{}, rs)
}
