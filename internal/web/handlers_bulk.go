package web

import (
	"net/http"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// Bulk endpoints (v1.6, decisions/0020). A selection is a list of ids or a
// filter ("select all matching"); delete is partial success (skips + reports
// sealed rows), mutations are all-or-nothing (a sealed row → 409 sealed, a
// not-owned row → 403). Shapes in docs/bulk-operations.md.

type bulkDeleteItemsReq struct {
	IDs    []string           `json:"ids"`
	Filter *itemBulkFilterReq `json:"filter"`
	Year   *int               `json:"year"`
}

type itemBulkFilterReq struct {
	Quarter *int    `json:"quarter"`
	ThemeID *int    `json:"themeId"`
	Status  *string `json:"status"`
}

type bulkStatusReq struct {
	IDs    []string `json:"ids"`
	Status string   `json:"status"`
}

type bulkThemeReq struct {
	IDs     []string `json:"ids"`
	ThemeID int      `json:"themeId"`
}

type bulkDeleteRecordsReq struct {
	IDs    []string             `json:"ids"`
	Filter *recordBulkFilterReq `json:"filter"`
	Year   *int                 `json:"year"`
}

type recordBulkFilterReq struct {
	Kind    *string `json:"kind"`
	ThemeID *int    `json:"themeId"`
	Source  *string `json:"source"`
}

// handleBulkDeleteItems deletes a set of items (ids) or all items matching a
// filter in the request's year.
func (s *Server) handleBulkDeleteItems(w http.ResponseWriter, r *http.Request) {
	var req bulkDeleteItemsReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	year, ok := s.resolveYear(w, r, req.Year)
	if !ok {
		return
	}
	var filter *service.ItemBulkFilter
	if req.Filter != nil {
		filter = &service.ItemBulkFilter{Quarter: req.Filter.Quarter, ThemeID: req.Filter.ThemeID, Status: req.Filter.Status}
	}
	res, err := s.items.BulkDelete(r.Context(), userID(r.Context()), year, req.IDs, filter)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toBulkResultDTO(res))
}

// handleBulkSetStatus sets the status of a set of items (all-or-nothing).
func (s *Server) handleBulkSetStatus(w http.ResponseWriter, r *http.Request) {
	var req bulkStatusReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	res, err := s.items.BulkSetStatus(r.Context(), userID(r.Context()), req.IDs, models.Status(req.Status))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toBulkResultDTO(res))
}

// handleBulkSetItemTheme re-themes a set of items (all-or-nothing).
func (s *Server) handleBulkSetItemTheme(w http.ResponseWriter, r *http.Request) {
	var req bulkThemeReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	res, err := s.items.BulkSetTheme(r.Context(), userID(r.Context()), req.IDs, req.ThemeID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toBulkResultDTO(res))
}

// handleBulkDeleteRecords deletes a set of records (ids) or all records matching
// a filter in the request's year.
func (s *Server) handleBulkDeleteRecords(w http.ResponseWriter, r *http.Request) {
	var req bulkDeleteRecordsReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	year, ok := s.resolveYear(w, r, req.Year)
	if !ok {
		return
	}
	var filter *service.RecordBulkFilter
	if req.Filter != nil {
		filter = &service.RecordBulkFilter{Kind: req.Filter.Kind, ThemeID: req.Filter.ThemeID, Source: req.Filter.Source}
	}
	res, err := s.records.BulkDelete(r.Context(), userID(r.Context()), year, req.IDs, filter)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toBulkResultDTO(res))
}

// handleBulkSetRecordTheme re-themes a set of records (all-or-nothing).
func (s *Server) handleBulkSetRecordTheme(w http.ResponseWriter, r *http.Request) {
	var req bulkThemeReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	res, err := s.records.BulkSetTheme(r.Context(), userID(r.Context()), req.IDs, req.ThemeID)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, toBulkResultDTO(res))
}

// --- DTO --------------------------------------------------------------------

type bulkSkipDTO struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type bulkResultDTO struct {
	Done    int           `json:"done"`
	Skipped []bulkSkipDTO `json:"skipped"`
}

func toBulkResultDTO(r service.BulkResult) bulkResultDTO {
	skipped := make([]bulkSkipDTO, 0, len(r.Skipped))
	for _, sk := range r.Skipped {
		skipped = append(skipped, bulkSkipDTO{ID: sk.ID, Reason: sk.Reason})
	}
	return bulkResultDTO{Done: r.Done, Skipped: skipped}
}
