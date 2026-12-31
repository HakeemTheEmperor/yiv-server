package web

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// maxBodyBytes caps request bodies to keep decoding bounded.
const maxBodyBytes = 1 << 20 // 1 MiB

// --- wire helpers -----------------------------------------------------------

// writeJSON encodes v as the response body with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// decodeJSON reads a JSON request body into dst, rejecting unknown fields and
// oversized bodies. A malformed body surfaces as a validation error.
func decodeJSON(r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return &badRequestError{msg: "invalid JSON body: " + err.Error()}
	}
	return nil
}

// errorBody is the error envelope from the API contract.
type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// badRequestError is a web-level validation error (e.g. unparseable JSON),
// mapped to the same envelope as a service validation error.
type badRequestError struct{ msg string }

func (e *badRequestError) Error() string { return e.msg }

// writeError maps a domain or web error to the envelope + HTTP status. Unknown
// errors become a generic 500 and are logged.
func writeError(w http.ResponseWriter, logger *slog.Logger, err error) {
	switch {
	case errors.Is(err, service.ErrValidation):
		writeErrorCode(w, http.StatusBadRequest, "validation",
			strings.TrimPrefix(err.Error(), "validation: "))
	case errors.As(err, new(*badRequestError)):
		writeErrorCode(w, http.StatusBadRequest, "validation", err.Error())
	case errors.Is(err, service.ErrNotFound):
		writeErrorCode(w, http.StatusNotFound, "not_found", "resource not found")
	case errors.Is(err, service.ErrForbidden):
		writeErrorCode(w, http.StatusForbidden, "forbidden", "forbidden")
	case errors.Is(err, service.ErrSealed):
		writeErrorCode(w, http.StatusConflict, "sealed",
			strings.TrimPrefix(err.Error(), "sealed: "))
	case errors.Is(err, service.ErrConflict):
		writeErrorCode(w, http.StatusConflict, "conflict",
			strings.TrimPrefix(err.Error(), "conflict: "))
	case errors.Is(err, service.ErrNeedsReconnect):
		writeErrorCode(w, http.StatusConflict, "needs_reconnect",
			strings.TrimPrefix(err.Error(), "needs_reconnect: "))
	case errors.Is(err, service.ErrCooldown):
		writeErrorCode(w, http.StatusTooManyRequests, "cooldown",
			strings.TrimPrefix(err.Error(), "cooldown: "))
	default:
		if logger != nil {
			logger.Error("unhandled error", "error", err)
		}
		writeErrorCode(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// writeErrorCode writes an error envelope with an explicit code and message.
func writeErrorCode(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

// --- DTOs (camelCase wire shapes, per docs/api-contract.md) -----------------

type themeDTO struct {
	ID        int    `json:"id"`
	Slug      string `json:"slug"`
	Name      string `json:"name"`
	SortOrder int    `json:"sortOrder"`
}

// themeLiteDTO is the theme as embedded in an item (no sortOrder).
type themeLiteDTO struct {
	ID   int    `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type updateDTO struct {
	ID        string  `json:"id"`
	Kind      string  `json:"kind"`
	Body      string  `json:"body"`
	FromValue *string `json:"fromValue"`
	ToValue   *string `json:"toValue"`
	CreatedAt string  `json:"createdAt"`
}

type itemDTO struct {
	ID              string       `json:"id"`
	Title           string       `json:"title"`
	Description     string       `json:"description"`
	Theme           themeLiteDTO `json:"theme"`
	Status          string       `json:"status"`
	TargetQuarter   int          `json:"targetQuarter"`
	OriginalQuarter int          `json:"originalQuarter"`
	TargetDate      *string      `json:"targetDate"`
	SlipDelta       int          `json:"slipDelta"`
	SortOrder       int          `json:"sortOrder"`
	CreatedAt       string       `json:"createdAt"`
	UpdatedAt       string       `json:"updatedAt"`
	Updates         []updateDTO  `json:"updates"`
}

type quarterDTO struct {
	N      int       `json:"n"`
	Label  string    `json:"label"`
	Months string    `json:"months"`
	Items  []itemDTO `json:"items"`
}

type roadmapDTO struct {
	Year     int          `json:"year"`
	Quarters []quarterDTO `json:"quarters"`
}

type meDTO struct {
	ID          string  `json:"id"`
	GitHubLogin string  `json:"githubLogin"`
	Name        *string `json:"name"`
	AvatarURL   *string `json:"avatarUrl"`
}

// connectionDTO is the GitHub-connection view (docs/github-sync.md). status is
// "disconnected" | "connected" | "needs_reconnect".
type connectionDTO struct {
	Connected    bool    `json:"connected"`
	Scopes       string  `json:"scopes"`
	GitHubLogin  string  `json:"githubLogin"`
	LastSyncedAt *string `json:"lastSyncedAt"`
	Status       string  `json:"status"`
}

// syncResultDTO is the summary a sync returns.
type syncResultDTO struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Skipped int `json:"skipped"`
}

// quarterLabels/quarterMonths give each quarter its editorial heading.
var quarterMonths = map[int]string{
	1: "January – March",
	2: "April – June",
	3: "July – September",
	4: "October – December",
}

// --- mappers ----------------------------------------------------------------

const dateLayout = "2006-01-02"

// formatDatePtr renders a nullable date as a "YYYY-MM-DD" string or nil.
func formatDatePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(dateLayout)
	return &s
}

// formatTimePtr renders a nullable timestamp as an RFC3339 string or nil.
func formatTimePtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.Format(time.RFC3339)
	return &s
}

func toThemeDTO(t models.Theme) themeDTO {
	return themeDTO{ID: t.ID, Slug: t.Slug, Name: t.Name, SortOrder: t.SortOrder}
}

func toUpdateDTO(u models.Update) updateDTO {
	return updateDTO{
		ID:        u.ID,
		Kind:      string(u.Kind),
		Body:      u.Body,
		FromValue: u.FromValue,
		ToValue:   u.ToValue,
		CreatedAt: u.CreatedAt.Format(time.RFC3339),
	}
}

func toItemDTO(it models.Item) itemDTO {
	var theme themeLiteDTO
	if it.Theme != nil {
		theme = themeLiteDTO{ID: it.Theme.ID, Slug: it.Theme.Slug, Name: it.Theme.Name}
	} else {
		theme = themeLiteDTO{ID: it.ThemeID}
	}
	updates := make([]updateDTO, 0, len(it.Updates))
	for _, u := range it.Updates {
		updates = append(updates, toUpdateDTO(u))
	}
	return itemDTO{
		ID:              it.ID,
		Title:           it.Title,
		Description:     it.Description,
		Theme:           theme,
		Status:          string(it.Status),
		TargetQuarter:   it.TargetQuarter,
		OriginalQuarter: it.OriginalQuarter,
		TargetDate:      formatDatePtr(it.TargetDate),
		SlipDelta:       it.SlipDelta(),
		SortOrder:       it.SortOrder,
		CreatedAt:       it.CreatedAt.Format(time.RFC3339),
		UpdatedAt:       it.UpdatedAt.Format(time.RFC3339),
		Updates:         updates,
	}
}

func toItemDTOs(items []models.Item) []itemDTO {
	out := make([]itemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, toItemDTO(it))
	}
	return out
}

// parseDate parses a required "YYYY-MM-DD" string into a time, as a validation
// error on failure.
func parseDate(s string) (time.Time, error) {
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return time.Time{}, &badRequestError{msg: "targetDate must be YYYY-MM-DD"}
	}
	return t, nil
}
