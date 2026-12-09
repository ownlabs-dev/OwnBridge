package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

func (s *Server) accountRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/autodetect", s.autodetect)
	mux.HandleFunc("POST /api/accounts/test", s.testAccount)
	mux.HandleFunc("GET /api/accounts", s.listAccounts)
	mux.HandleFunc("POST /api/accounts", s.createAccount)
	mux.HandleFunc("GET /api/accounts/{id}", s.getAccount)
	mux.HandleFunc("PATCH /api/accounts/{id}", s.updateAccount)
	mux.HandleFunc("DELETE /api/accounts/{id}", s.deleteAccount)
}

const accountExample = `{"name": "…", "address": "…", "imap": {"host": "…", "port": 993, "tls": "tls", "user": "…"}, ` +
	`"smtp": {"host": "…", "port": 465, "tls": "tls"}, "passwords": {"imap": "…"}, "spaces": ["…"]}`

func (s *Server) autodetect(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Address string `json:"address"`
	}
	if !decodeJSON(w, r, &body, `{"address": "ann@example.com"}`) {
		return
	}
	v, err := s.Control.Autodetect(r.Context(), actorOf(r), body.Address)
	answer(w, http.StatusOK, v, err)
}

// testAccount tests the fields in the body. With "id", they are laid over
// that account as it is stored, like a change (updateAccount): {"id": …}
// alone tests the stored account, {"id": …, "pins": {"imap": …}} tests it
// with a certificate trusted in the form.
func (s *Server) testAccount(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request is larger than 1 MB")
			return
		}
		writeError(w, http.StatusBadRequest, "bad_json", "the request body must be JSON like {example}", "example", accountExample)
		return
	}
	var probe struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &probe) != nil {
		writeError(w, http.StatusBadRequest, "bad_json", "the request body must be JSON like {example}", "example", accountExample)
		return
	}
	a := actorOf(r)
	var body control.TestAccountInput
	if probe.ID != "" {
		in, err := s.Control.AccountInput(r.Context(), a, probe.ID)
		if err != nil {
			writeFailure(w, err)
			return
		}
		body.AccountInput = in
		body.Identities = nil
	}
	if json.Unmarshal(raw, &body) != nil {
		writeError(w, http.StatusBadRequest, "bad_json", "the request body must be JSON like {example}", "example", accountExample)
		return
	}
	v, err := s.Control.TestAccount(r.Context(), a, body)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) listAccounts(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Accounts(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) createAccount(w http.ResponseWriter, r *http.Request) {
	var body control.AccountInput
	if !decodeJSON(w, r, &body, accountExample) {
		return
	}
	v, err := s.Control.CreateAccount(r.Context(), actorOf(r), body)
	answer(w, http.StatusCreated, v, err)
}

func (s *Server) getAccount(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Account(r.Context(), actorOf(r), r.PathValue("id"))
	answer(w, http.StatusOK, v, err)
}

// updateAccount lays the fields in the body over the account as it is, so
// a change needs only what changes; passwords left out are kept.
func (s *Server) updateAccount(w http.ResponseWriter, r *http.Request) {
	a := actorOf(r)
	in, err := s.Control.AccountInput(r.Context(), a, r.PathValue("id"))
	if err != nil {
		writeFailure(w, err)
		return
	}
	// A list is replaced as a whole when given: decoding into the old one
	// would keep fields of old entries in new ones.
	identities := in.Identities
	in.Identities = nil
	if !decodeJSON(w, r, &in, accountExample) {
		return
	}
	if in.Identities == nil {
		in.Identities = identities
	}
	in.Spaces = nil
	v, err := s.Control.UpdateAccount(r.Context(), a, r.PathValue("id"), in)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) deleteAccount(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.DeleteAccount(r.Context(), actorOf(r), r.PathValue("id")))
}
