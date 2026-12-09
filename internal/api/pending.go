package api

import "net/http"

func (s *Server) pendingRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/pending", s.listPending)
	mux.HandleFunc("POST /api/pending/{id}/send", s.sendPending)
	mux.HandleFunc("POST /api/pending/{id}/discard", s.discardPending)
}

func (s *Server) listPending(w http.ResponseWriter, r *http.Request) {
	v, err := s.Control.PendingSends(r.Context(), actorOf(r))
	answer(w, http.StatusOK, v, err)
}

func (s *Server) sendPending(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.SendPending(r.Context(), actorOf(r), r.PathValue("id")))
}

func (s *Server) discardPending(w http.ResponseWriter, r *http.Request) {
	done(w, s.Control.DiscardPending(r.Context(), actorOf(r), r.PathValue("id")))
}
