package web

import "net/http"

// handleListEditions returns the user's editions with their derived state plus
// the creation window (decisions/0013).
func (s *Server) handleListEditions(w http.ResponseWriter, r *http.Request) {
	editions, err := s.editions.List(r.Context(), userID(r.Context()))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	cur := s.editions.CurrentYear()
	out := make([]editionDTO, 0, len(editions))
	for _, e := range editions {
		out = append(out, toEditionDTO(e, cur))
	}
	min, max := s.editions.Window()
	writeJSON(w, http.StatusOK, map[string]any{
		"editions": out,
		"window":   map[string]int{"min": min, "max": max},
	})
}

type createEditionReq struct {
	Year int `json:"year"`
}

// handleCreateEdition opens a new edition, validating the creation window
// (400 out of range) and rejecting a year that already exists (409 conflict).
func (s *Server) handleCreateEdition(w http.ResponseWriter, r *http.Request) {
	var req createEditionReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	ed, err := s.editions.Create(r.Context(), userID(r.Context()), req.Year)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toEditionDTO(*ed, s.editions.CurrentYear()))
}
