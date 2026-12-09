package api

import (
	"net/http"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

// oauthRoutes are the consent screen's routes for programs connecting
// with OAuth:
//
//	GET  /api/oauth/requests/{id}  {client_name, client_uri, space:{name, accounts}, redirect_host}
//	POST /api/oauth/requests/{id}  {approve, read_only, no_send} → {redirect}
//
// internal/oauth implements them as Server.OAuthConsent; requests reach it
// after this package's checks (request header, same site) with the actor
// in the context (ActorOf). Until it is set they answer 501.
func (s *Server) oauthRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/oauth/requests/{id}", s.oauthConsent)
	mux.HandleFunc("POST /api/oauth/requests/{id}", s.oauthConsent)
}

func (s *Server) oauthConsent(w http.ResponseWriter, r *http.Request) {
	if s.OAuthConsent == nil {
		writeError(w, http.StatusNotImplemented, "oauth_unavailable", "connecting programs by signing in is not available on this server")
		return
	}
	s.OAuthConsent.ServeHTTP(w, r)
}

// ActorOf returns the signed-in person of a request that went through
// Handler (the zero Actor when nobody is signed in), for OAuthConsent.
func ActorOf(r *http.Request) control.Actor { return actorOf(r) }
