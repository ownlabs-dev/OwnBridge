package api

import (
	"net/http"
	"strconv"

	"github.com/ownlabs-dev/ownbridge/internal/control"
)

func (s *Server) sessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/setup", s.setupState)
	mux.HandleFunc("POST /api/setup", s.setup)
	mux.HandleFunc("POST /api/auth/signin", s.signIn)
	mux.HandleFunc("POST /api/auth/signout", s.signOut)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("PATCH /api/me", s.patchMe)
	mux.HandleFunc("POST /api/me/password", s.changePassword)
	mux.HandleFunc("GET /api/activity", s.activity)
}

func (s *Server) userRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users", s.listUsers)
	mux.HandleFunc("POST /api/users", s.createUser)
	mux.HandleFunc("PATCH /api/users/{id}", s.updateUser)
	mux.HandleFunc("DELETE /api/users/{id}", s.deleteUser)
}

func (s *Server) credentials(r *http.Request, email, password string) control.Credentials {
	return control.Credentials{Email: email, Password: password, ClientIP: s.ClientIP(r), UserAgent: r.UserAgent()}
}

// setupState tells whether the first-run setup is needed.
func (s *Server) setupState(w http.ResponseWriter, r *http.Request) {
	needed, err := s.Control.SetupRequired(r.Context())
	answer(w, http.StatusOK, map[string]bool{"needed": needed}, err)
}

// setup creates the first user with the setup code from the log and signs
// them in.
func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code     string `json:"code"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body, `{"code": "…", "email": "…", "password": "…"}`) {
		return
	}
	u, secret, err := s.Control.Setup(r.Context(), body.Code, s.credentials(r, body.Email, body.Password))
	if err != nil {
		writeFailure(w, err)
		return
	}
	s.setSessionCookie(w, r, secret)
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &body, `{"email": "…", "password": "…"}`) {
		return
	}
	u, secret, err := s.Control.SignIn(r.Context(), s.credentials(r, body.Email, body.Password))
	if err != nil {
		writeFailure(w, err)
		return
	}
	s.setSessionCookie(w, r, secret)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) signOut(w http.ResponseWriter, r *http.Request) {
	err := s.Control.SignOut(r.Context(), s.SessionSecret(r))
	s.clearSessionCookie(w, r)
	done(w, err)
}

// meBody is the signed-in user as GET /api/me answers it.
type meBody struct {
	ID       string `json:"id"`
	Email    string `json:"email"`
	Admin    bool   `json:"admin"`
	Language string `json:"language"`
}

func meOf(u control.User) meBody {
	return meBody{ID: u.ID, Email: u.Email, Admin: u.Admin, Language: u.Language}
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, err := s.Control.Me(r.Context(), actorOf(r))
	answer(w, http.StatusOK, meOf(u), err)
}

func (s *Server) patchMe(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Language *string `json:"language"`
	}
	if !decodeJSON(w, r, &body, `{"language": "de"}`) {
		return
	}
	a := actorOf(r)
	var u control.User
	var err error
	if body.Language != nil {
		u, err = s.Control.SetLanguage(r.Context(), a, *body.Language)
	} else {
		u, err = s.Control.Me(r.Context(), a)
	}
	answer(w, http.StatusOK, meOf(u), err)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decodeJSON(w, r, &body, `{"current": "…", "new": "…"}`) {
		return
	}
	done(w, s.Control.ChangePassword(r.Context(), actorOf(r), body.Current, body.New))
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	v, err := s.Control.Activities(r.Context(), actorOf(r), limit)
	answer(w, http.StatusOK, v, err)
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.Users(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Email    string `json:"email"`
		Password string `json:"password"`
		Admin    bool   `json:"admin"`
	}
	if !decodeJSON(w, r, &body, `{"email": "…", "password": "…", "admin": false}`) {
		return
	}
	u, err := s.Control.CreateUser(r.Context(), actorOf(r), body.Email, body.Password, body.Admin)
	answer(w, http.StatusCreated, u, err)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	var body control.UserUpdate
	if !decodeJSON(w, r, &body, `{"admin": false, "max_accounts": 0, "max_spaces": 0, "max_accesses": 0}`) {
		return
	}
	u, err := s.Control.UpdateUser(r.Context(), actorOf(r), r.PathValue("id"), body)
	answer(w, http.StatusOK, u, err)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.DeleteUser(r.Context(), actorOf(r), r.PathValue("id")))
}
