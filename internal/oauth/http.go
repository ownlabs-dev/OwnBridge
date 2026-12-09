package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/ownlabs-dev/ablage"
	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/oauthserver"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

// Mount registers the authorization server's addresses on mux (see the
// package comment). The MCP endpoints are internal/mcpd's.
func (s *Server) Mount(mux *http.ServeMux) {
	mux.HandleFunc(ServerMetadataPath, s.serverMetadata)
	spaces := oauthserver.ProtectOptions{Scopes: []string{Scope}, Name: "OwnBridge space",
		ResourceFunc: func(r *http.Request) string { return s.Resource(r.PathValue("slug"), false) }}
	accounts := oauthserver.ProtectOptions{Scopes: []string{Scope}, Name: "OwnBridge account",
		ResourceFunc: func(r *http.Request) string { return s.Resource(r.PathValue("slug"), true) }}
	mux.Handle(ResourceWellKnown+"/mcp/{slug}", s.plugin.ResourceMetadata(spaces))
	mux.Handle(ResourceWellKnown+"/mcp/a/{slug}", s.plugin.ResourceMetadata(accounts))
	mux.HandleFunc("GET "+AuthorizePath, s.authorize)
	mux.HandleFunc(TokenPath, s.token)
	mux.HandleFunc(RevokePath, s.revoke)
	mux.HandleFunc(RegisterPath, s.register)
	mux.HandleFunc("GET "+ConsentPath, s.consentRedirect)
}

// serverMetadata is sesam's metadata document with OwnBridge's addresses
// of the endpoints. Introspection is not offered: the only resource server
// is OwnBridge itself.
func (s *Server) serverMetadata(w http.ResponseWriter, r *http.Request) {
	sesam.AllowAnyOrigin(w)
	switch r.Method {
	case http.MethodOptions:
		w.WriteHeader(http.StatusNoContent)
		return
	case http.MethodGet, http.MethodHead:
	default:
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	m := s.plugin.MetadataDocument()
	base := s.o.PublicURL
	m["authorization_endpoint"] = base + AuthorizePath
	m["token_endpoint"] = base + TokenPath
	m["revocation_endpoint"] = base + RevokePath
	m["registration_endpoint"] = base + RegisterPath
	delete(m, "introspection_endpoint")
	delete(m, "introspection_endpoint_auth_methods_supported")
	w.Header().Set("Cache-Control", "no-store")
	sesam.WriteJSON(w, http.StatusOK, m)
}

// sesamRequest is r for sesam's handler at its own path below
// Config.BasePath, with the client's address as RemoteAddr (sesam limits
// registrations by it, and OwnBridge may sit behind a proxy).
func (s *Server) sesamRequest(r *http.Request, ctx context.Context, path string) *http.Request {
	r2 := r.Clone(ctx)
	r2.URL.Path = s.auth.Config().BasePath + path
	r2.URL.RawPath = ""
	r2.RequestURI = ""
	if s.clientIP != nil {
		if ip := s.clientIP(r); ip != "" {
			r2.RemoteAddr = net.JoinHostPort(ip, "0")
		}
	}
	return r2
}

// token is sesam's token endpoint, after the limit on programs learnt
// from their metadata document.
func (s *Server) token(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w) {
		return
	}
	form, ok := peekForm(w, r)
	if !ok {
		return
	}
	if !s.metadataClientAllowed(w, r, formClientID(r, form), false) {
		return
	}
	s.auth.Handler().ServeHTTP(w, s.sesamRequest(r, r.Context(), "/oauth2/token"))
}

func (s *Server) ready(w http.ResponseWriter) bool {
	if s.auth == nil {
		http.Error(w, "signing in programs is not available", http.StatusServiceUnavailable)
		return false
	}
	return true
}

// peekForm reads a form-encoded POST body (at most 64 KiB, as sesam takes)
// and puts it back for sesam. Other requests have no form (nil); false
// means the answer was written.
func peekForm(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	if r.Method != http.MethodPost || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		return nil, true
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, "the request could not be read", http.StatusBadRequest)
		return nil, false
	}
	r.Body = io.NopCloser(strings.NewReader(string(body)))
	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, true // sesam answers it
	}
	return form, true
}

// formClientID is the client id of a token or revocation request, as sesam
// reads it: from HTTP Basic or the form.
func formClientID(r *http.Request, form url.Values) string {
	if id, _, ok := r.BasicAuth(); ok {
		id, _ = url.QueryUnescape(id)
		return id
	}
	return form.Get("client_id")
}

// metadataClientAllowed applies metadataPerHour when clientID is the
// address of a metadata document OwnBridge does not know yet: sesam would
// fetch it and keep the program as a row. false means the answer (429)
// was written; page answers with a plain page for the browser instead of
// OAuth's JSON.
func (s *Server) metadataClientAllowed(w http.ResponseWriter, r *http.Request, clientID string, page bool) bool {
	if !strings.HasPrefix(clientID, "https://") || len(clientID) > 2048 {
		return true
	}
	ctx := r.Context()
	_, err := s.plugin.Client(ctx, clientID)
	if err == nil {
		return true
	}
	if errors.Is(err, sesam.ErrNotFound) {
		err = s.auth.Limit(ctx, "ownbridge:oauth-metadata:"+s.clientNet(r), metadataPerHour, time.Hour)
	}
	var rl *sesam.RateLimitError
	switch {
	case err == nil:
		return true
	case errors.Is(err, sesam.ErrRateLimited), errors.As(err, &rl):
		w.Header().Set("Retry-After", "3600")
		if page {
			plainPage(w, http.StatusTooManyRequests, "Too many programs connected from this address; try again later.")
			return false
		}
		sesam.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "invalid_request",
			"error_description": "Too many programs connected from this address; try again later."})
		return false
	}
	slog.Error("oauth: program limit", "err", err)
	http.Error(w, "something went wrong on the server", http.StatusInternalServerError)
	return false
}

// clientNet is the network of the request's client (see clientNet).
func (s *Server) clientNet(r *http.Request) string {
	if s.clientIP == nil {
		return ""
	}
	return clientNet(s.clientIP(r))
}

// register limits dynamic registrations per client network before sesam
// takes it.
func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w) {
		return
	}
	if r.Method == http.MethodPost {
		key := "ownbridge:oauth-register:" + s.clientNet(r)
		err := s.auth.Limit(r.Context(), key, registerPerHour, time.Hour)
		var rl *sesam.RateLimitError
		if errors.Is(err, sesam.ErrRateLimited) || errors.As(err, &rl) {
			w.Header().Set("Retry-After", "3600")
			sesam.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "invalid_request",
				"error_description": "Too many programs registered from this address; try again later."})
			return
		}
		if err != nil {
			slog.Error("oauth: registration limit", "err", err)
			http.Error(w, "something went wrong on the server", http.StatusInternalServerError)
			return
		}
	}
	s.auth.Handler().ServeHTTP(w, s.sesamRequest(r, r.Context(), "/oauth2/register"))
}

// revoke is sesam's revocation endpoint. Revoking a refresh token ends the
// grant: then the access goes too, so the program disappears from the
// space's accesses.
func (s *Server) revoke(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w) {
		return
	}
	form, ok := peekForm(w, r)
	if !ok {
		return
	}
	if !s.metadataClientAllowed(w, r, formClientID(r, form), false) {
		return
	}
	var before *tokenInfo
	if form != nil {
		before = s.tokenInfo(r.Context(), form.Get("token"))
	}
	s.auth.Handler().ServeHTTP(w, s.sesamRequest(r, r.Context(), "/oauth2/revoke"))
	if before == nil || before.kind != "refresh" {
		return
	}
	if s.tokenInfo(r.Context(), before.token) != nil {
		return // not revoked (another program's token)
	}
	if err := s.svc.DeleteOAuthAccessByGrant(context.WithoutCancel(r.Context()), GrantID(before.user, before.client, before.resource)); err != nil {
		slog.Warn("oauth: could not remove the access of a revoked grant", "err", err)
	}
}

type tokenInfo struct {
	token, kind, user, client, resource string
}

// tokenInfo looks up a token in sesam's table (only its hash is stored).
func (s *Server) tokenInfo(ctx context.Context, token string) *tokenInfo {
	if token == "" || len(token) > 256 {
		return nil
	}
	rows, err := s.auth.Store().Find(ctx, oauthserver.TableTokens, ablage.Query{Where: ablage.Eq("id", sesam.HashToken(token)), Limit: 1})
	if err != nil || len(rows) == 0 {
		return nil
	}
	str := func(k string) string { v, _ := rows[0][k].(string); return v }
	return &tokenInfo{token: token, kind: str("kind"), user: str("user_id"), client: str("client_id"), resource: str("resource")}
}

// signedIn returns the sesam session and user of the web interface's
// session cookie.
func (s *Server) signedIn(r *http.Request) (sesam.Session, sesam.User, bool) {
	if s.session == nil {
		return sesam.Session{}, sesam.User{}, false
	}
	secret := s.session(r)
	if secret == "" {
		return sesam.Session{}, sesam.User{}, false
	}
	sess, u, err := s.auth.Session(r.Context(), secret)
	if err != nil {
		return sesam.Session{}, sesam.User{}, false
	}
	return sess, u, true
}

// authorize is the start of the flow in the browser. A program must name a
// space's address as resource. People who are signed in go on to sesam,
// which sends them to the consent page (or back to the program at once if
// they approved it for this space already and the access is still there);
// the others go to the consent page, which asks them to sign in first.
func (s *Server) authorize(w http.ResponseWriter, r *http.Request) {
	if !s.ready(w) {
		return
	}
	if len(r.URL.RawQuery) > maxAuthorizeQuery {
		plainPage(w, http.StatusBadRequest, "This program's request is too long to be read.")
		return
	}
	q := r.URL.Query()
	if len(q["resource"]) == 0 {
		plainPage(w, http.StatusBadRequest, "This program did not say which space it wants to use. "+
			"Connect it with the address of a space as OwnBridge shows it, e.g. "+s.Resource("<space>", false)+".")
		return
	}
	if !s.metadataClientAllowed(w, r, q.Get("client_id"), true) {
		return
	}
	sess, u, ok := s.signedIn(r)
	if !ok {
		if q.Get("prompt") == "none" {
			// sesam answers the program login_required.
			s.auth.Handler().ServeHTTP(w, s.sesamRequest(r, r.Context(), "/oauth2/authorize"))
			return
		}
		id, ok := s.signIns.put(q, s.clientNet(r), s.o.Now())
		if !ok {
			plainPage(w, http.StatusServiceUnavailable, "Too many programs are connecting right now; try again in a few minutes.")
			return
		}
		http.Redirect(w, r, consentPage+id, http.StatusFound)
		return
	}
	s.forceConsent(r.Context(), q, u.ID)
	r2 := s.sesamRequest(r, sesam.WithCurrent(r.Context(), sesam.Current{Session: sess, User: u}), "/oauth2/authorize")
	r2.URL.RawQuery = q.Encode()
	s.auth.Handler().ServeHTTP(w, r2)
}

// forceConsent asks for the consent page unless the person approved this
// program for this space and the access is still there: sesam remembers
// consent per program, not per space, and an access deleted in the web
// interface must be approved again.
func (s *Server) forceConsent(ctx context.Context, q url.Values, authUserID string) {
	res, ok := canonical(q.Get("resource"))
	slug, _, okSlug := s.parseResource(res)
	if ok && okSlug {
		if _, err := s.svc.ResolveOAuth(ctx, GrantID(authUserID, q.Get("client_id"), res), slug); err == nil {
			return
		}
	}
	q.Set("prompt", "consent")
}

// canonical is sesam's canonical form of a resource: lowercase scheme and
// host, no lone trailing slash.
func canonical(s string) (string, bool) {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Fragment != "" || u.User != nil {
		return "", false
	}
	u.Scheme, u.Host = strings.ToLower(u.Scheme), strings.ToLower(u.Host)
	if u.Path == "/" {
		u.Path = ""
	}
	return u.String(), true
}

// consentRedirect is sesam's ConsentURL: it sends the browser to the web
// interface's consent page, or shows why the request cannot go on.
func (s *Server) consentRedirect(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if id := q.Get("request"); id != "" && len(id) <= 256 {
		http.Redirect(w, r, consentPage+url.PathEscape(id), http.StatusFound)
		return
	}
	msg := "This program cannot be connected."
	if d := q.Get("error_description"); d != "" && len(d) <= 300 {
		msg += " " + d
	}
	plainPage(w, http.StatusBadRequest, msg)
}

func plainPage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// ---- Consent (/api/oauth/requests/{id}) ----

// consentView is what the consent page shows.
type consentView struct {
	ClientName   string        `json:"client_name"`
	ClientURI    string        `json:"client_uri"`
	Space        consentSpace  `json:"space"`
	RedirectHost string        `json:"redirect_host"`
	request      string        // sesam's request id
	spaceID      string        // the space
	client       string        // the program's id
	resource     string        // the space's address
	authUser     string        // the sesam user
	actor        control.Actor // the person
}

type consentSpace struct {
	Name     string                 `json:"name"`
	Accounts []control.SpaceAccount `json:"accounts"`
}

// consentAnswer is what the consent page posts.
type consentAnswer struct {
	Approve  bool `json:"approve"`
	ReadOnly bool `json:"read_only"`
	NoSend   bool `json:"no_send"`
}

// ConsentHandler serves GET and POST /api/oauth/requests/{id} for
// internal/api (api.Server.OAuthConsent), which checked the request header
// and the origin and put the person into the context; actor returns them
// (api.ActorOf).
//
//	GET  → {client_name, client_uri, space:{name, accounts}, redirect_host}
//	POST {approve, read_only, no_send} → {redirect}
//
// The request must be the signed-in person's, for a space of theirs;
// anything else is not found.
func (s *Server) ConsentHandler(actor func(*http.Request) control.Actor) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.auth == nil {
			apiError(w, http.StatusNotImplemented, "oauth_unavailable", "connecting programs by signing in is not available on this server")
			return
		}
		a := actor(r)
		sess, u, ok := s.signedIn(r)
		if a.UserID == "" || !ok {
			apiError(w, http.StatusUnauthorized, "sign_in_needed", "please sign in")
			return
		}
		id := r.PathValue("id")
		v, err := s.consent(r, a, sess, u, id)
		if err != nil {
			s.consentFailure(w, err)
			return
		}
		switch r.Method {
		case http.MethodGet:
			writeJSON(w, http.StatusOK, v)
		case http.MethodPost:
			var in consentAnswer
			dec := json.NewDecoder(r.Body)
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				apiError(w, http.StatusBadRequest, "invalid_json", `the request must be JSON like {"approve": true, "read_only": false, "no_send": false}`)
				return
			}
			to, err := s.decide(r.Context(), v, in)
			if err != nil {
				s.consentFailure(w, err)
				return
			}
			if strings.HasPrefix(id, signInPrefix) {
				s.signIns.drop(id)
			}
			writeJSON(w, http.StatusOK, map[string]string{"redirect": to})
		default:
			w.Header().Set("Allow", "GET, POST")
			apiError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
		}
	})
}

var errRequestNotFound = errors.New("request not found")

func (s *Server) consentFailure(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errRequestNotFound), errors.Is(err, oauthserver.ErrRequestExpired), errors.Is(err, sesam.ErrNotFound):
		apiError(w, http.StatusNotFound, "oauth_request_not_found", "this request has expired or was answered already; start connecting again in the program")
	case control.KindOf(err) == control.Conflict:
		apiError(w, http.StatusConflict, control.CodeOf(err), err.Error())
	default:
		slog.Error("oauth: consent", "err", err)
		apiError(w, http.StatusInternalServerError, "internal", "something went wrong on the server")
	}
}

// consent loads the request with the id for the signed-in person, and the
// space it is for.
func (s *Server) consent(r *http.Request, a control.Actor, sess sesam.Session, u sesam.User, id string) (consentView, error) {
	ctx := r.Context()
	if id == "" || len(id) > 256 {
		return consentView{}, errRequestNotFound
	}
	reqID := id
	if strings.HasPrefix(id, signInPrefix) {
		var err error
		if reqID, err = s.startSignedIn(r, sess, u, id); err != nil {
			return consentView{}, err
		}
	}
	req, err := s.plugin.PendingRequest(ctx, u.ID, reqID)
	if err != nil {
		return consentView{}, err
	}
	slug, account, ok := s.parseResource(req.Resource)
	if !ok {
		return consentView{}, errRequestNotFound
	}
	sp, err := s.ownSpace(ctx, a, slug, account)
	if err != nil {
		return consentView{}, err
	}
	name := programName(req.Client.Name)
	if name == "" {
		name = programName(req.Client.ID)
	}
	accounts := sp.Accounts
	if accounts == nil {
		accounts = []control.SpaceAccount{}
	}
	return consentView{ClientName: name, ClientURI: req.Client.URI, Space: consentSpace{Name: sp.Name, Accounts: accounts},
		RedirectHost: hostOf(req.RedirectURI), request: reqID, spaceID: sp.ID, client: req.Client.ID, resource: req.Resource,
		authUser: u.ID, actor: a}, nil
}

// startSignedIn runs the authorization request of someone who was not
// signed in when the program sent them, now that they are, and returns
// sesam's request id for it.
func (s *Server) startSignedIn(r *http.Request, sess sesam.Session, u sesam.User, id string) (string, error) {
	e, ok := s.signIns.get(id, s.o.Now())
	if !ok {
		return "", errRequestNotFound
	}
	if e.request != "" {
		if e.userID != u.ID {
			return "", errRequestNotFound
		}
		return e.request, nil
	}
	q := keepParams(e.params)
	// Always the consent page: the person is on it already.
	q.Set("prompt", "consent")
	r2 := s.sesamRequest(r, sesam.WithCurrent(r.Context(), sesam.Current{Session: sess, User: u}), "/oauth2/authorize")
	r2.Method, r2.Body, r2.ContentLength = http.MethodGet, http.NoBody, 0
	r2.URL.RawQuery = q.Encode()
	rec := httptest.NewRecorder()
	s.auth.Handler().ServeHTTP(rec, r2)
	loc, err := url.Parse(rec.Header().Get("Location"))
	if rec.Code != http.StatusFound || err != nil || loc.Path != ConsentPath || loc.Query().Get("request") == "" {
		return "", errRequestNotFound
	}
	e.request, e.userID = loc.Query().Get("request"), u.ID
	s.signIns.set(id, e)
	return e.request, nil
}

// ownSpace is the person's space with the slug, of the kind the address
// names.
func (s *Server) ownSpace(ctx context.Context, a control.Actor, slug string, account bool) (control.Space, error) {
	if account {
		accs, err := s.svc.Accounts(ctx, a)
		if err != nil {
			return control.Space{}, err
		}
		for _, acc := range accs {
			if acc.SpaceSlug == slug {
				return s.svc.Space(ctx, a, acc.SpaceID)
			}
		}
		return control.Space{}, errRequestNotFound
	}
	list, err := s.svc.Spaces(ctx, a)
	if err != nil {
		return control.Space{}, err
	}
	for _, sp := range list {
		if sp.Slug == slug && sp.Kind != control.KindAccount {
			return sp, nil
		}
	}
	return control.Space{}, errRequestNotFound
}

// decide answers the request. Approving records the access (with the
// narrowing chosen) bound to the grant before the program gets its code.
func (s *Server) decide(ctx context.Context, v consentView, in consentAnswer) (string, error) {
	if !in.Approve {
		return s.plugin.Decide(ctx, v.authUser, v.request, false)
	}
	if in.ReadOnly {
		in.NoSend = true
	}
	grantID := GrantID(v.authUser, v.client, v.resource)
	// Approved again (the program asked for consent once more): the new
	// answer replaces the old access.
	if err := s.svc.DeleteOAuthAccessByGrant(ctx, grantID); err != nil {
		return "", err
	}
	if _, err := s.svc.CreateOAuthAccess(ctx, v.actor.UserID, v.spaceID, v.client, grantID, v.ClientName, in.ReadOnly, in.NoSend); err != nil {
		return "", err
	}
	to, err := s.plugin.Decide(ctx, v.authUser, v.request, true)
	if err != nil {
		if derr := s.svc.DeleteOAuthAccessByGrant(context.WithoutCancel(ctx), grantID); derr != nil {
			slog.Error("oauth: could not remove an access after a failed consent", "err", derr)
		}
		return "", err
	}
	return to, nil
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	if p.Host == "" {
		return p.Scheme + ":"
	}
	return p.Host
}

// programName cleans a name a program gives itself: no control or format
// characters, at most 64 characters (from ownmail internal/control/oauth.go
// (67b3447)).
func programName(n string) string {
	n = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, n)
	n = strings.Join(strings.Fields(n), " ")
	if r := []rune(n); len(r) > 64 {
		n = string(r[:64]) + "…"
	}
	return n
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// apiError answers in the web API's format.
func apiError(w http.ResponseWriter, status int, code, msg string) {
	if msg != "" {
		msg = strings.ToUpper(msg[:1]) + msg[1:]
		if !strings.HasSuffix(msg, ".") {
			msg += "."
		}
	}
	writeJSON(w, status, map[string]string{"error": msg, "code": code})
}
