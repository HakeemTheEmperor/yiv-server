package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// currentYear is the default roadmap year a request targets (the current
// calendar year) when none is given.
func currentYear() int { return time.Now().Year() }

// resolveYear picks the roadmap year a plan write targets: the request's year
// when given — which must name an edition the user already has, unless it is
// the current year, which auto-provisions on first use (decisions/0013) — else
// the current year. It writes the error and returns ok=false on failure.
func (s *Server) resolveYear(w http.ResponseWriter, r *http.Request, want *int) (int, bool) {
	if want == nil {
		return currentYear(), true
	}
	n := *want
	if n < 2000 || n > 3000 {
		writeErrorCode(w, http.StatusBadRequest, "validation", "year must be a 4-digit year")
		return 0, false
	}
	if n != currentYear() {
		if err := s.editions.MustExist(r.Context(), userID(r.Context()), n); err != nil {
			writeError(w, s.logger, err)
			return 0, false
		}
	}
	return n, true
}

// handleRoadmap returns the user's roadmap for ?year=YYYY (default current),
// items grouped by quarter.
func (s *Server) handleRoadmap(w http.ResponseWriter, r *http.Request) {
	year := currentYear()
	if q := r.URL.Query().Get("year"); q != "" {
		n, err := strconv.Atoi(q)
		if err != nil || n < 2000 || n > 3000 {
			writeErrorCode(w, http.StatusBadRequest, "validation", "year must be a 4-digit year")
			return
		}
		// An explicit year must name an edition the user has (decisions/0013);
		// only the default (current year) is auto-created, on first view.
		if err := s.editions.MustExist(r.Context(), userID(r.Context()), n); err != nil {
			writeError(w, s.logger, err)
			return
		}
		year = n
	}

	view, err := s.roadmaps.View(r.Context(), userID(r.Context()), year)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	quarters := make([]quarterDTO, 0, 4)
	for q := 1; q <= 4; q++ {
		quarters = append(quarters, quarterDTO{
			N:      q,
			Label:  "Q" + strconv.Itoa(q),
			Months: quarterMonths[q],
			Items:  toItemDTOs(view.Quarters[q-1]),
		})
	}
	writeJSON(w, http.StatusOK, roadmapDTO{Year: view.Roadmap.Year, Quarters: quarters})
}

// handleThemes returns the active theme vocabulary.
func (s *Server) handleThemes(w http.ResponseWriter, r *http.Request) {
	themes, err := s.roadmaps.Themes(r.Context())
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]themeDTO, 0, len(themes))
	for _, t := range themes {
		out = append(out, toThemeDTO(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"themes": out})
}

type createItemReq struct {
	Title         string  `json:"title"`
	Description   string  `json:"description"`
	ThemeID       int     `json:"themeId"`
	TargetQuarter int     `json:"targetQuarter"`
	TargetDate    *string `json:"targetDate"`
	Year          *int    `json:"year"`
}

// handleCreateItem creates an item in the roadmap for the request's year
// (default: the current year), so the edition on screen is the one written to.
func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	var req createItemReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	in := service.CreateItemInput{
		Title:         req.Title,
		Description:   req.Description,
		ThemeID:       req.ThemeID,
		TargetQuarter: req.TargetQuarter,
	}
	if req.TargetDate != nil {
		d, err := parseDate(*req.TargetDate)
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		in.TargetDate = &d
	}

	year, ok := s.resolveYear(w, r, req.Year)
	if !ok {
		return
	}
	item, err := s.items.Create(r.Context(), userID(r.Context()), year, in)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toItemDTO(*item))
}

type editItemReq struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	ThemeID     *int    `json:"themeId"`
}

// handleEditItem applies a partial field edit.
func (s *Server) handleEditItem(w http.ResponseWriter, r *http.Request) {
	var req editItemReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	item, err := s.items.Edit(r.Context(), userID(r.Context()), r.PathValue("id"), service.EditItemInput{
		Title:       req.Title,
		Description: req.Description,
		ThemeID:     req.ThemeID,
	})
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemDTO(*item))
}

type moveItemReq struct {
	TargetQuarter *int            `json:"targetQuarter"`
	TargetDate    json.RawMessage `json:"targetDate"`
}

// handleMoveItem moves an item's quarter and/or date. An absent targetDate
// leaves the date; a present null clears it; a present value sets it.
func (s *Server) handleMoveItem(w http.ResponseWriter, r *http.Request) {
	var req moveItemReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	in := service.MoveInput{TargetQuarter: req.TargetQuarter}
	if req.TargetDate != nil {
		in.SetDate = true
		if string(req.TargetDate) != "null" {
			var ds string
			if err := json.Unmarshal(req.TargetDate, &ds); err != nil {
				writeErrorCode(w, http.StatusBadRequest, "validation", "targetDate must be a date string or null")
				return
			}
			d, err := parseDate(ds)
			if err != nil {
				writeError(w, s.logger, err)
				return
			}
			in.TargetDate = &d
		}
	}

	item, err := s.items.Move(r.Context(), userID(r.Context()), r.PathValue("id"), in)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemDTO(*item))
}

type statusReq struct {
	Status string `json:"status"`
}

// handleSetStatus changes an item's status.
func (s *Server) handleSetStatus(w http.ResponseWriter, r *http.Request) {
	var req statusReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	item, err := s.items.SetStatus(r.Context(), userID(r.Context()), r.PathValue("id"), models.Status(req.Status))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toItemDTO(*item))
}

type noteReq struct {
	Body string `json:"body"`
}

// handleAddNote appends a dated note to an item's timeline.
func (s *Server) handleAddNote(w http.ResponseWriter, r *http.Request) {
	var req noteReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	update, err := s.items.AddNote(r.Context(), userID(r.Context()), r.PathValue("id"), req.Body)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toUpdateDTO(*update))
}

// handleUpdates returns an item's timeline.
func (s *Server) handleUpdates(w http.ResponseWriter, r *http.Request) {
	updates, err := s.items.Updates(r.Context(), userID(r.Context()), r.PathValue("id"))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]updateDTO, 0, len(updates))
	for _, u := range updates {
		out = append(out, toUpdateDTO(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"updates": out})
}

type reorderReq struct {
	OrderedIDs []string `json:"orderedIds"`
	Year       *int     `json:"year"`
}

// handleReorder renumbers one quarter's items to match orderedIds.
func (s *Server) handleReorder(w http.ResponseWriter, r *http.Request) {
	quarter, err := strconv.Atoi(r.PathValue("q"))
	if err != nil {
		writeErrorCode(w, http.StatusBadRequest, "validation", "quarter must be 1..4")
		return
	}
	var req reorderReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	year, ok := s.resolveYear(w, r, req.Year)
	if !ok {
		return
	}
	if err := s.items.Reorder(r.Context(), userID(r.Context()), year, quarter, req.OrderedIDs); err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleDeleteItem removes an item.
func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	if err := s.items.Delete(r.Context(), userID(r.Context()), r.PathValue("id")); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
