package api

import (
	"net/http"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

func (s *Server) spaceRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/spaces", s.listSpaces)
	mux.HandleFunc("POST /api/spaces", s.createSpace)
	mux.HandleFunc("GET /api/spaces/{id}", s.getSpace)
	mux.HandleFunc("PATCH /api/spaces/{id}", s.updateSpace)
	mux.HandleFunc("DELETE /api/spaces/{id}", s.deleteSpace)
	mux.HandleFunc("GET /api/spaces/{id}/accesses", s.listAccesses)
	mux.HandleFunc("POST /api/spaces/{id}/accesses", s.createAccess)
	mux.HandleFunc("DELETE /api/accesses/{id}", s.deleteAccess)
}

const spaceExample = `{"name": "Work", "slug": "work", "accounts": [{"account_id": "…", "drafts": true, "send": false, ` +
	`"send_policy": "allowlist", "allowed_recipients": ["@example.com"], "calendar": "read", "contacts": "none"}]}`

func (s *Server) listSpaces(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Spaces(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) createSpace(w http.ResponseWriter, r *http.Request) {
	var body control.SpaceInput
	if !decodeJSON(w, r, &body, spaceExample) {
		return
	}
	v, err := s.Control.CreateSpace(r.Context(), actorOf(r), body)
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) getSpace(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Space(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

// updateSpace lays the fields in the body over the space as it is;
// "accounts", when given, replaces the whole list.
func (s *Server) updateSpace(w http.ResponseWriter, r *http.Request) {
	a := actorOf(r)
	in, err := s.Control.SpaceInput(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeFailure(w, err)
		return
	}
	accounts := in.Accounts
	in.Accounts = nil
	if !decodeJSON(w, r, &in, spaceExample) {
		return
	}
	if in.Accounts == nil {
		in.Accounts = accounts
	}
	v, err := s.Control.UpdateSpace(r.Context(), a, r.PathValue("id"), in)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) deleteSpace(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.DeleteSpace(r.Context(), actorOf(r), r.PathValue("id")))
}

func (s *Server) listAccesses(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Accesses(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

// createAccess answers {access, token}: the only time the token is shown.
func (s *Server) createAccess(w http.ResponseWriter, r *http.Request) {
	var body control.AccessInput
	if !decodeJSON(w, r, &body, `{"name": "Claude", "read_only": false, "no_send": true, "expires_in_days": 90}`) {
		return
	}
	v, err := s.Control.CreateAccess(r.Context(), actorOf(r), r.PathValue("id"), body)
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) deleteAccess(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.DeleteAccess(r.Context(), actorOf(r), r.PathValue("id")))
}
