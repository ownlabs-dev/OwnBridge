// Package api is the HTTP front door of OwnBridge's web interface: it
// authenticates requests, decodes them, calls internal/control and encodes
// the result. Permissions are decided by internal/control, not here.
package api

// From ownmail internal/api/api.go (main), adapted: OwnBridge's cookie and
// header names, the request header on every changing request, a body
// limit on every request, every error with a code.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

// maxBodyBytes caps every request body.
const maxBodyBytes = 1 << 20

// The session secret is kept in SecureSessionCookie (see secureCookie): the
// prefix makes the browser insist on Secure, Path=/ and no Domain, so no
// other host or plain-HTTP page can set or overwrite it. Over plain HTTP to
// localhost (local development) or with InsecureHTTP it is SessionCookie.
const (
	SessionCookie       = "ownbridge_session"
	SecureSessionCookie = "__Host-ownbridge_session"
)

// RequestHeader must be sent (with value "1") on every changing request.
// Other sites cannot set custom headers without a CORS preflight, which
// this API never allows, so it stops cross-site requests, also to sign-in
// and setup.
const RequestHeader = "X-Ownbridge-Request"

// BuildHeader carries Server.Build on every API answer: the web app reloads
// itself when it changes (after an update).
const BuildHeader = "X-Ownbridge-Build"

// Server exposes internal/control over HTTP.
type Server struct {
	Control *control.Service
	// Build names the embedded web app (webui.Build); "" sends no
	// BuildHeader.
	Build string
	// TrustedProxies may set X-Forwarded-For and X-Forwarded-Proto (the
	// reverse proxy in front of OwnBridge). Requests from anywhere else are
	// taken as they are.
	TrustedProxies []netip.Prefix
	// InsecureHTTP lets the session cookie work over plain HTTP on any
	// host (a public URL with http://). Without it the cookie is Secure
	// with the __Host- prefix unless the request is for localhost or a
	// loopback address.
	InsecureHTTP bool
	// OAuthConsent serves /api/oauth/requests/{id} (internal/oauth); nil
	// answers 501.
	OAuthConsent http.Handler

	// lastUntrusted is when untrustedForward last logged (Unix seconds).
	lastUntrusted atomic.Int64
}

// routeGroups registers every group of routes; one file per area.
var routeGroups = []func(*Server, *http.ServeMux){
	(*Server).sessionRoutes,
	(*Server).userRoutes,
	(*Server).accountRoutes,
	(*Server).spaceRoutes,
	(*Server).pendingRoutes,
	(*Server).oauthRoutes,
}

// Handler returns the API routes (everything below /api/).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	for _, register := range routeGroups {
		register(s, mux)
	}
	// Anything else below /api/ is a JSON 404, like every other API error.
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "no_such_endpoint", "no such API endpoint")
	})
	return apiHeaders(s.Build, s.authenticate(mux))
}

// apiContentSecurityPolicy is sent with every API answer. They are data,
// never a page, so nothing in them may load or run and no page may frame
// them.
const apiContentSecurityPolicy = "default-src 'none'; frame-ancestors 'none'"

func apiHeaders(build string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", apiContentSecurityPolicy)
		h.Set("Cache-Control", "no-store")
		h.Set("X-Content-Type-Options", "nosniff")
		if build != "" {
			h.Set(BuildHeader, build)
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		next.ServeHTTP(w, r)
	})
}

type actorKey struct{}

// actorOf returns the authenticated actor, or the zero Actor (which
// internal/control refuses with Unauthenticated).
func actorOf(r *http.Request) control.Actor {
	a, _ := r.Context().Value(actorKey{}).(control.Actor)
	return a
}

// authenticate resolves the actor from the session cookie; a stale cookie
// just means nobody is signed in. Changing requests must come from the
// same site and carry RequestHeader.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && !sameHost(origin, r.Host) {
				writeError(w, http.StatusForbidden, "other_site", "requests from other web sites are not allowed")
				return
			}
			if r.Header.Get(RequestHeader) != "1" {
				writeError(w, http.StatusForbidden, "request_header_missing", "this request is missing the {header} header", "header", RequestHeader)
				return
			}
		}
		var actor control.Actor
		if secret := s.sessionSecret(w, r); secret != "" {
			a, err := s.Control.SessionActor(r.Context(), secret)
			if err == nil {
				actor = a
			} else if control.KindOf(err) != control.Unauthenticated {
				writeFailure(w, err)
				return
			}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), actorKey{}, actor)))
	})
}

func sameHost(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

// ParseTrustedProxies parses -trusted-proxies: CIDRs or single addresses,
// separated by commas.
func ParseTrustedProxies(v string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if p, err := netip.ParsePrefix(part); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(part)
		if err != nil {
			return nil, err
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

func (s *Server) trusted(ip netip.Addr) bool {
	ip = ip.Unmap()
	for _, p := range s.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func peerAddr(r *http.Request) (netip.Addr, bool) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap().WithZone(""), true
}

// untrustedWarnEvery is how often a request with forwarding headers from a
// peer that is not a trusted proxy is logged.
const untrustedWarnEvery = 10 * time.Minute

// untrustedForward logs, at most every untrustedWarnEvery, that a request
// with X-Forwarded-For or X-Forwarded-Proto came from a peer that is not a
// trusted proxy: every client then looks like the proxy and shares its
// sign-in limits.
func (s *Server) untrustedForward(r *http.Request, peer netip.Addr) {
	if r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Forwarded-Proto") == "" {
		return
	}
	now := time.Now().Unix()
	last := s.lastUntrusted.Load()
	if now-last < int64(untrustedWarnEvery/time.Second) || !s.lastUntrusted.CompareAndSwap(last, now) {
		return
	}
	slog.Warn("a request with X-Forwarded-For or X-Forwarded-Proto came from an address that is not a trusted proxy; "+
		"if OwnBridge runs behind a reverse proxy, set -trusted-proxies (OWNBRIDGE_TRUSTED_PROXIES) to its address", "peer", peer.String())
}

// ClientIP is the address of the client of r: the direct peer, or, when the
// peer is a trusted proxy, the right-most address in X-Forwarded-For that is
// not a trusted proxy itself.
func (s *Server) ClientIP(r *http.Request) string {
	peer, ok := peerAddr(r)
	if !ok {
		return r.RemoteAddr
	}
	if !s.trusted(peer) {
		s.untrustedForward(r, peer)
		return peer.String()
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil || ip.Zone() != "" {
			break
		}
		ip = ip.Unmap()
		if !s.trusted(ip) {
			return ip.String()
		}
	}
	return peer.String()
}

// IsHTTPS tells whether the client reached OwnBridge over HTTPS: directly,
// or through a trusted proxy that says so.
func (s *Server) IsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	peer, ok := peerAddr(r)
	return ok && s.trusted(peer) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// secureCookie tells whether the session cookie is Secure with the __Host-
// prefix: over HTTPS always, and over plain HTTP too unless the request is
// for localhost or a loopback address or InsecureHTTP is set.
func (s *Server) secureCookie(r *http.Request) bool {
	if s.IsHTTPS(r) {
		return true
	}
	return !s.InsecureHTTP && !localHost(r.Host)
}

// localHost: host (with or without port) is localhost, a name below
// .localhost or a loopback address.
func localHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), "."))
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Unmap().IsLoopback()
}

// sessionCookieName is the cookie that holds the session for r.
func (s *Server) sessionCookieName(r *http.Request) string {
	if s.secureCookie(r) {
		return SecureSessionCookie
	}
	return SessionCookie
}

// SessionSecret returns the session cookie value of r, or "" (for the
// OAuth consent, which needs to know who is signed in).
func (s *Server) SessionSecret(r *http.Request) string {
	c, err := r.Cookie(s.sessionCookieName(r))
	if err != nil {
		return ""
	}
	return c.Value
}

// sessionSecret is SessionSecret; where the cookie is secure, one under
// the plain name is ignored and removed: it was set without the
// protection of the prefix.
func (s *Server) sessionSecret(w http.ResponseWriter, r *http.Request) string {
	if s.secureCookie(r) {
		if _, err := r.Cookie(SessionCookie); err == nil {
			writeSessionCookie(w, SessionCookie, "", -1, true)
		}
	}
	return s.SessionSecret(r)
}

func writeSessionCookie(w http.ResponseWriter, name, value string, maxAge int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// setSessionCookie stores the session secret. The cookie may live as long
// as a session can; internal/control ends idle sessions earlier. Lax (not
// Strict) so the OAuth consent page, reached from a program's redirect,
// still knows who is signed in; changing requests are guarded by
// RequestHeader anyway.
func (s *Server) setSessionCookie(w http.ResponseWriter, r *http.Request, secret string) {
	writeSessionCookie(w, s.sessionCookieName(r), secret, int(control.SessionLifetime/time.Second), s.secureCookie(r))
}

func (s *Server) clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	writeSessionCookie(w, s.sessionCookieName(r), "", -1, s.secureCookie(r))
}

// decodeJSON reads a JSON body into v; on failure it answers 400 (or 413)
// with example as a hint and returns false.
func decodeJSON(w http.ResponseWriter, r *http.Request, v any, example string) bool {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request is larger than 1 MB")
			return false
		}
		writeError(w, http.StatusBadRequest, "bad_json", "the request body must be JSON like {example}", "example", example)
		return false
	}
	return true
}

// errorBody is an error answer: the message in English, a stable code and
// the message's named values, so a program (the web) can word it in the
// person's language.
type errorBody struct {
	Error  string            `json:"error"`
	Code   string            `json:"code"`
	Params map[string]string `json:"params"`
}

// writeFailure maps a service error to an HTTP answer. Internal errors are
// logged, never sent to the client.
func writeFailure(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch control.KindOf(err) {
	case control.NotFound:
		status = http.StatusNotFound
	case control.Invalid:
		status = http.StatusBadRequest
	case control.Conflict:
		status = http.StatusConflict
	case control.Forbidden:
		status = http.StatusForbidden
	case control.Unauthenticated:
		status = http.StatusUnauthorized
	case control.Throttled:
		status = http.StatusTooManyRequests
	case control.Unavailable:
		status = http.StatusBadGateway
	case control.TooLarge:
		status = http.StatusRequestEntityTooLarge
	default:
		slog.Error("request failed", "err", err)
		if control.CodeOf(err) == "" {
			writeError(w, status, "internal", "something went wrong on the server")
			return
		}
		// A coded internal error has a sentence meant for people and
		// nothing more (internal/control writes them so).
	}
	code := control.CodeOf(err)
	if code == "" {
		code = strings.ReplaceAll(control.KindOf(err).String(), " ", "_")
	}
	params := control.ParamsOf(err)
	if params == nil {
		params = map[string]string{}
	}
	writeJSON(w, status, errorBody{Error: capitalize(err.Error()), Code: code, Params: params})
}

// capitalize: messages are shown to people as they are; Go errors start
// lowercase.
func capitalize(msg string) string {
	if msg == "" {
		return msg
	}
	return strings.ToUpper(msg[:1]) + msg[1:]
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError answers an error of this package: text is its English
// message with values as {name}, params the names and values (name, value,
// …), like internal/control's coded errors. The code and text must be
// written out: internal/control's TestServerTexts collects them for the
// web.
func writeError(w http.ResponseWriter, status int, code, text string, params ...string) {
	m := map[string]string{}
	pairs := make([]string, 0, len(params))
	for i := 0; i+1 < len(params); i += 2 {
		m[params[i]] = params[i+1]
		pairs = append(pairs, "{"+params[i]+"}", params[i+1])
	}
	msg := strings.NewReplacer(pairs...).Replace(text)
	writeJSON(w, status, errorBody{Error: capitalize(msg), Code: code, Params: m})
}

// answer writes v, or the failure.
func answer(w http.ResponseWriter, status int, v any, err error) {
	if err != nil {
		writeFailure(w, err)
		return
	}
	writeJSON(w, status, v)
}

// done answers 204, or the failure.
func done(w http.ResponseWriter, err error) {
	if err != nil {
		writeFailure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
