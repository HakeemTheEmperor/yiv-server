package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// handleListRecords returns the user's records, optionally filtered by year,
// kind, and themeId. An explicit ?year= for an edition the user never created
// is a 404 (decisions/0013).
func (s *Server) handleListRecords(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()

	var year *int
	if v := q.Get("year"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeErrorCode(w, http.StatusBadRequest, "validation", "year must be a 4-digit year")
			return
		}
		if err := s.editions.MustExist(r.Context(), userID(r.Context()), n); err != nil {
			writeError(w, s.logger, err)
			return
		}
		year = &n
	}
	var kind *string
	if v := q.Get("kind"); v != "" {
		kind = &v
	}
	var themeID *int
	if v := q.Get("themeId"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			writeErrorCode(w, http.StatusBadRequest, "validation", "themeId must be a number")
			return
		}
		themeID = &n
	}

	records, err := s.records.List(r.Context(), userID(r.Context()), year, kind, themeID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	out := make([]recordDTO, 0, len(records))
	for _, re := range records {
		out = append(out, toRecordDTO(re))
	}
	writeJSON(w, http.StatusOK, map[string]any{"records": out})
}

type createRecordReq struct {
	Kind          string         `json:"kind"`
	Title         string         `json:"title"`
	Description   string         `json:"description"`
	ThemeID       *int           `json:"themeId"`
	URL           *string        `json:"url"`
	OccurredOn    string         `json:"occurredOn"`
	EndedOn       *string        `json:"endedOn"`
	RoadmapItemID *string        `json:"roadmapItemId"`
	Details       map[string]any `json:"details"`
}

// handleCreateRecord files a new record, binding it to the edition of its
// occurred-on year (auto-created within the window).
func (s *Server) handleCreateRecord(w http.ResponseWriter, r *http.Request) {
	var req createRecordReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	occurred, err := parseRecordDate(req.OccurredOn, "occurredOn")
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	in := service.CreateRecordInput{
		Kind:          models.RecordKind(req.Kind),
		Title:         req.Title,
		Description:   req.Description,
		ThemeID:       req.ThemeID,
		URL:           req.URL,
		OccurredOn:    occurred,
		RoadmapItemID: req.RoadmapItemID,
		Details:       req.Details,
	}
	if req.EndedOn != nil {
		d, err := parseRecordDate(*req.EndedOn, "endedOn")
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		in.EndedOn = &d
	}

	rec, err := s.records.Create(r.Context(), userID(r.Context()), in)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusCreated, toRecordDTO(*rec))
}

type editRecordReq struct {
	Title       *string        `json:"title"`
	Description *string        `json:"description"`
	ThemeID     *int           `json:"themeId"`
	URL         *string        `json:"url"`
	EndedOn     *string        `json:"endedOn"`
	Details     map[string]any `json:"details"`
}

// handleEditRecord applies a partial update. A pre-seal record in a sealed
// edition yields 409 sealed.
func (s *Server) handleEditRecord(w http.ResponseWriter, r *http.Request) {
	var req editRecordReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	in := service.EditRecordInput{
		Title:       req.Title,
		Description: req.Description,
		ThemeID:     req.ThemeID,
		URL:         req.URL,
		Details:     req.Details,
	}
	if req.EndedOn != nil {
		d, err := parseRecordDate(*req.EndedOn, "endedOn")
		if err != nil {
			writeError(w, s.logger, err)
			return
		}
		in.EndedOn = &d
	}

	rec, err := s.records.Edit(r.Context(), userID(r.Context()), r.PathValue("id"), in)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toRecordDTO(*rec))
}

// handleDeleteRecord removes a record (cascading its attachment rows; blobs are
// best-effort cleaned by the attachment service on explicit delete). A sealed
// edition yields 409 sealed.
func (s *Server) handleDeleteRecord(w http.ResponseWriter, r *http.Request) {
	if err := s.records.Delete(r.Context(), userID(r.Context()), r.PathValue("id")); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// parseRecordDate parses a required "YYYY-MM-DD" string, naming the field in a
// validation error.
func parseRecordDate(s, field string) (time.Time, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return time.Time{}, &badRequestError{msg: field + " must be YYYY-MM-DD"}
	}
	return t, nil
}
