// Package oauth lets MCP programs connect to a space by signing in (OAuth
// 2.1 with PKCE): claude.ai, ChatGPT and others that only know a space's
// address. It is sesam's oauthserver plugin on the sesam instance of
// sign-in (control.Config.AuthPlugins), with OwnBridge's own addresses:
//
//	/.well-known/oauth-authorization-server              the server's metadata (RFC 8414)
//	/.well-known/oauth-protected-resource/mcp/{slug}     a space's metadata (RFC 9728)
//	/.well-known/oauth-protected-resource/mcp/a/{slug}   an account space's metadata
//	/oauth/authorize, /oauth/token, /oauth/revoke, /oauth/register
//	/oauth/consent                                       sends the browser to the consent page
//
// The consent page is the web interface's (/#/connect/<id>), which reads
// and answers the request through /api/oauth/requests/{id} (ConsentHandler,
// mounted by internal/api after its checks).
//
// Resources (RFC 8707) are the spaces' addresses, exactly
// <public-url>/mcp/<slug> and <public-url>/mcp/a/<slug> of existing spaces
// of the matching kind (ResourceAllowed). A token is bound to one of them.
//
// What a program may do is not its scope (there is one, "mcp") but the
// space's rights narrowed by the access the person approved on the consent
// page: approving creates a control access bound to the grant, and the MCP
// endpoint resolves every request through it (control.ResolveOAuth). A
// grant is one person, one program and one space address (GrantID).
// Deleting the access in the web interface ends the grant: its tokens are
// removed and the access row is gone, so they stop working at once.
package oauth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/ownlabs-dev/ablage"
	"github.com/ownlabs-dev/sesam/v2"
	"github.com/ownlabs-dev/sesam/v2/plugins/oauthserver"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

// Scope is the one scope offered; rights are on the space and the access.
const Scope = "mcp"

// Paths OwnBridge serves.
const (
	AuthorizePath      = "/oauth/authorize"
	TokenPath          = "/oauth/token"
	RevokePath         = "/oauth/revoke"
	RegisterPath       = "/oauth/register"
	ConsentPath        = "/oauth/consent"
	ServerMetadataPath = "/.well-known/oauth-authorization-server"
	ResourceWellKnown  = "/.well-known/oauth-protected-resource"
	// consentPage is the web interface's consent screen; the request id
	// follows.
	consentPage = "/#/connect/"
)

// Limits.
const (
	// registerPerHour bounds dynamic registrations per client network
	// (clientNet).
	registerPerHour = 20
	// metadataPerHour bounds, per client network, the programs identified
	// by the address of their metadata document that OwnBridge learns
	// about: each one becomes a row, like a registration.
	metadataPerHour = 20
	// unusedClient: programs that registered themselves or were learnt
	// from their metadata document and were never approved are removed
	// after this.
	unusedClient = 24 * time.Hour
	// spaceTTL is how long ResourceAllowed trusts what it looked up about a
	// slug (it runs on every MCP request with an OAuth token). Deleting a
	// space or changing its slug reaches it within this time; the MCP
	// endpoint resolves the space on every request anyway.
	spaceTTL = 15 * time.Second
	// maxCachedSlugs bounds that cache; beyond it, it starts over.
	maxCachedSlugs = 10000
	// signInTTL, maxSignIns and maxSignInsPerNet bound the requests of
	// people who were not signed in yet when the program sent them (see
	// signIns); maxAuthorizeQuery bounds an authorization request's query,
	// so all of them together stay small.
	signInTTL         = 10 * time.Minute
	maxSignIns        = 1000
	maxSignInsPerNet  = 20
	maxAuthorizeQuery = 8 << 10
)

// SpaceKind looks up the kind of the space with the slug; ok false when
// there is none. It is called with a short cache, see spaceTTL.
type SpaceKind func(ctx context.Context, slug string) (kind string, ok bool, err error)

// Options configure New.
type Options struct {
	// PublicURL is -public-url without a trailing slash, e.g.
	// "https://bridge.example.com": the issuer and the base of every
	// resource. Required.
	PublicURL string
	// Spaces looks up a slug's space. Required.
	Spaces SpaceKind
	// Now is the clock of the caches; nil means time.Now.
	Now func() time.Time
	// HTTPClient fetches client metadata documents; nil uses sesam's
	// default (public addresses only, small answers, short timeout).
	HTTPClient *http.Client
}

// Server is the authorization server. Make it with New, pass Plugin to
// control.Config.AuthPlugins, then Attach the control service.
type Server struct {
	o      Options
	plugin *oauthserver.Plugin

	svc      *control.Service
	auth     *sesam.Auth
	session  func(*http.Request) string
	clientIP func(*http.Request) string

	slugMu sync.Mutex
	slugs  map[string]slugEntry

	signIns signIns
}

type slugEntry struct {
	kind string
	ok   bool
	at   time.Time
}

// New makes the server. It needs the control service later (Attach): the
// plugin has to be part of the sesam instance control.New sets up.
func New(o Options) (*Server, error) {
	o.PublicURL = strings.TrimRight(o.PublicURL, "/")
	if o.PublicURL == "" {
		return nil, errors.New("oauth: no public address")
	}
	if o.Spaces == nil {
		return nil, errors.New("oauth: no space lookup")
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	s := &Server{o: o, slugs: map[string]slugEntry{}}
	s.signIns.m = map[string]signIn{}
	s.plugin = oauthserver.New(oauthserver.Options{
		// Never reached: OwnBridge only runs the authorize endpoint for
		// people who are signed in (authorize sends the others to the
		// consent page, which asks them to sign in first).
		LoginURL:          "/",
		ConsentURL:        ConsentPath,
		Scopes:            map[string]string{Scope: "Use a space of OwnBridge"},
		DefaultScopes:     []string{Scope},
		ResourceAllowed:   s.ResourceAllowed,
		Issuer:            o.PublicURL,
		AllowRegistration: true,
		HTTPClient:        o.HTTPClient,
	})
	return s, nil
}

// Plugin is the sesam plugin, for control.Config.AuthPlugins.
func (s *Server) Plugin() sesam.Plugin { return s.plugin }

// Attach connects the server to the control service whose sesam instance
// runs the plugin. session returns the session secret of a request (the
// web interface's cookie, api.Server.SessionSecret); clientIP the
// client's address behind trusted proxies (api.Server.ClientIP).
func (s *Server) Attach(svc *control.Service, session, clientIP func(*http.Request) string) {
	s.svc, s.auth, s.session, s.clientIP = svc, svc.Auth(), session, clientIP
	svc.OnOAuthAccessDeleted(s.endGrant)
}

// ---- Resources ----

// Resource is the address of a space: the resource its tokens are bound
// to. account: a space of kind account (/mcp/a/{slug}).
func (s *Server) Resource(slug string, account bool) string {
	if account {
		return s.o.PublicURL + "/mcp/a/" + slug
	}
	return s.o.PublicURL + "/mcp/" + slug
}

// ResourceMetadataURL is the address of a space's protected resource
// metadata, for the WWW-Authenticate answer of the MCP endpoint.
func (s *Server) ResourceMetadataURL(slug string, account bool) string {
	if account {
		return s.o.PublicURL + ResourceWellKnown + "/mcp/a/" + slug
	}
	return s.o.PublicURL + ResourceWellKnown + "/mcp/" + slug
}

// parseResource reads a space address made by Resource.
func (s *Server) parseResource(res string) (slug string, account bool, ok bool) {
	rest, found := strings.CutPrefix(res, s.o.PublicURL+"/mcp/")
	if !found {
		return "", false, false
	}
	if a, isAccount := strings.CutPrefix(rest, "a/"); isAccount {
		rest, account = a, true
	}
	if control.ValidateSlug(rest) != nil {
		return "", false, false
	}
	return rest, account, true
}

// ResourceAllowed accepts exactly the addresses of existing spaces, of
// the kind their form names. It is sesam's Options.ResourceAllowed and
// runs on every check of a token, so what it learns about a slug is kept
// for spaceTTL.
func (s *Server) ResourceAllowed(ctx context.Context, resource string) bool {
	slug, account, ok := s.parseResource(resource)
	if !ok {
		return false
	}
	kind, ok := s.spaceKind(ctx, slug)
	if !ok {
		return false
	}
	return (kind == control.KindAccount) == account
}

func (s *Server) spaceKind(ctx context.Context, slug string) (string, bool) {
	now := s.o.Now()
	s.slugMu.Lock()
	e, found := s.slugs[slug]
	s.slugMu.Unlock()
	if found && now.Sub(e.at) < spaceTTL && now.Sub(e.at) >= 0 {
		return e.kind, e.ok
	}
	kind, ok, err := s.o.Spaces(ctx, slug)
	if err != nil {
		// Not cached: the next request asks again.
		slog.Warn("oauth: could not look up a space", "err", err)
		return "", false
	}
	s.slugMu.Lock()
	if len(s.slugs) >= maxCachedSlugs {
		s.slugs = map[string]slugEntry{}
	}
	s.slugs[slug] = slugEntry{kind: kind, ok: ok, at: now}
	s.slugMu.Unlock()
	return kind, ok
}

// ---- Grants ----

// grant is one person (sesam user), one program and one space address.
type grant struct {
	User     string `json:"u"`
	Client   string `json:"c"`
	Resource string `json:"r"`
}

// GrantID is the id of a grant as control stores it with the access
// (OAuthGrantID). It can be read back (parseGrant), so ending a grant can
// remove exactly its tokens.
func GrantID(authUserID, clientID, resource string) string {
	b, _ := json.Marshal(grant{User: authUserID, Client: clientID, Resource: resource})
	return "g1." + base64.RawURLEncoding.EncodeToString(b)
}

func parseGrant(id string) (grant, bool) {
	raw, ok := strings.CutPrefix(id, "g1.")
	if !ok {
		return grant{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return grant{}, false
	}
	var g grant
	if json.Unmarshal(b, &g) != nil || g.User == "" || g.Client == "" {
		return grant{}, false
	}
	return g, true
}

// ErrInvalidToken: the token is unknown, expired, revoked or for another
// address.
var ErrInvalidToken = errors.New("the access token is not valid or has expired")

// Verify checks an OAuth access token for a space address (Resource) and
// returns the grant, for control.ResolveOAuth.
func (s *Server) Verify(ctx context.Context, token, resource string) (grantID string, err error) {
	if s.auth == nil {
		return "", ErrInvalidToken
	}
	acc, err := s.plugin.Verify(ctx, token, resource)
	if errors.Is(err, oauthserver.ErrInvalidToken) {
		return "", ErrInvalidToken
	}
	if err != nil {
		return "", err
	}
	return GrantID(acc.User.ID, acc.ClientID, acc.Resource), nil
}

// endGrant removes what is left of a grant whose access was deleted: its
// tokens and codes. It is control's OnOAuthAccessDeleted.
func (s *Server) endGrant(ctx context.Context, grantID string) {
	g, ok := parseGrant(grantID)
	if !ok {
		return
	}
	where := ablage.And(ablage.Eq("user_id", g.User), ablage.Eq("client_id", g.Client), ablage.Eq("resource", g.Resource))
	for _, table := range []string{oauthserver.TableTokens, oauthserver.TableCodes} {
		if _, err := s.auth.Store().Delete(ctx, table, where); err != nil {
			slog.Error("oauth: could not remove the tokens of a disconnected program", "err", err)
		}
	}
}

// ---- Cleaning up ----

// Run removes programs that registered themselves (or were learnt from
// their metadata document) and were never approved, now and then, until ctx ends. Expired tokens are removed by
// control's cleanup (sesam's DeleteExpired).
func (s *Server) Run(ctx context.Context) {
	for {
		if err := s.pruneClients(ctx); err != nil && ctx.Err() == nil {
			slog.Warn("could not remove unused programs", "err", err)
		}
		s.signIns.sweep(s.o.Now())
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

func (s *Server) pruneClients(ctx context.Context) error {
	if s.auth == nil {
		return nil
	}
	clients, err := s.plugin.Clients(ctx)
	if err != nil {
		return err
	}
	now := s.o.Now()
	var old []oauthserver.Client
	for _, c := range clients {
		if (c.Kind == oauthserver.KindDynamic || c.Kind == oauthserver.KindMetadata) && now.Sub(c.CreatedAt) >= unusedClient {
			old = append(old, c)
		}
	}
	if len(old) == 0 {
		return nil
	}
	used := map[string]bool{}
	for offset := 0; ; offset += 100 {
		users, err := s.auth.Users(ctx, sesam.ListOptions{Limit: 100, Offset: offset})
		if err != nil {
			return err
		}
		for _, u := range users {
			consents, err := s.plugin.Consents(ctx, u.ID)
			if err != nil {
				return err
			}
			for _, c := range consents {
				used[c.Client.ID] = true
			}
		}
		if len(users) < 100 {
			break
		}
	}
	for _, c := range old {
		if used[c.ID] {
			continue
		}
		if err := s.plugin.DeleteClient(ctx, c.ID); err != nil && !errors.Is(err, sesam.ErrNotFound) {
			return err
		}
	}
	return nil
}

// clientNet is the unit OwnBridge limits programs and pending sign-ins
// in: the address for IPv4, the /64 for IPv6 (one host or customer
// usually has a whole /64 and could otherwise count as billions of
// clients).
func clientNet(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, err := a.Prefix(64)
	if err != nil {
		return ip
	}
	return p.String()
}

// ---- People not signed in yet ----

// signIns are authorization requests of people who were not signed in when
// the program sent them: the request is kept here under a random id and
// the browser goes to the consent page with it, which asks them to sign
// in first. Once they are, reading the request (ConsentHandler) runs the
// authorization for them and the id stands for sesam's request from then
// on.
//
// Anyone can send such requests, so they are bounded: only the parameters
// of an authorization request are kept (authorizeParams, from a query of
// at most maxAuthorizeQuery), at most maxSignInsPerNet per client network
// (a new one pushes out that network's oldest) and maxSignIns in all
// (when full, a network pushes out its own oldest; one without any is
// turned away), each for signInTTL.
// signInPrefix starts the ids of signIns; sesam's request ids are
// base64url and never contain a dot.
const signInPrefix = "si."

// authorizeParams are the parameters of an authorization request sesam
// reads; others are not kept.
var authorizeParams = []string{"response_type", "client_id", "redirect_uri", "state", "code_challenge",
	"code_challenge_method", "resource", "scope", "prompt"}

// keepParams returns only the authorization parameters of q.
func keepParams(q url.Values) url.Values {
	out := url.Values{}
	for _, k := range authorizeParams {
		if v, ok := q[k]; ok {
			out[k] = v
		}
	}
	return out
}

type signIns struct {
	mu sync.Mutex
	m  map[string]signIn
}

type signIn struct {
	params url.Values // the authorize request's parameters (keepParams)
	net    string     // the client's network (clientNet)
	// request is sesam's request id, once it was made for the person
	// (userID) who signed in.
	request string
	userID  string
	at      time.Time
}

func (si *signIns) put(params url.Values, net string, now time.Time) (string, bool) {
	si.mu.Lock()
	defer si.mu.Unlock()
	si.sweepLocked(now)
	oldest, n := "", 0
	for id, e := range si.m {
		if e.net != net {
			continue
		}
		n++
		if oldest == "" || e.at.Before(si.m[oldest].at) {
			oldest = id
		}
	}
	if n >= maxSignInsPerNet || (len(si.m) >= maxSignIns && n > 0) {
		delete(si.m, oldest)
	} else if len(si.m) >= maxSignIns {
		return "", false
	}
	id := signInPrefix + sesam.NewToken()
	si.m[id] = signIn{params: keepParams(params), net: net, at: now}
	return id, true
}

func (si *signIns) get(id string, now time.Time) (signIn, bool) {
	si.mu.Lock()
	defer si.mu.Unlock()
	e, ok := si.m[id]
	if !ok || now.Sub(e.at) >= signInTTL {
		return signIn{}, false
	}
	return e, true
}

func (si *signIns) set(id string, e signIn) {
	si.mu.Lock()
	defer si.mu.Unlock()
	if _, ok := si.m[id]; ok {
		si.m[id] = e
	}
}

func (si *signIns) drop(id string) {
	si.mu.Lock()
	defer si.mu.Unlock()
	delete(si.m, id)
}

func (si *signIns) sweep(now time.Time) {
	si.mu.Lock()
	defer si.mu.Unlock()
	si.sweepLocked(now)
}

func (si *signIns) sweepLocked(now time.Time) {
	for id, e := range si.m {
		if now.Sub(e.at) >= signInTTL {
			delete(si.m, id)
		}
	}
}
