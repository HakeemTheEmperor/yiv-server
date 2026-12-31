// Package web is the HTTP layer (decisions/0009): router, middleware, and
// handlers. It only speaks HTTP — decode a request, call a service, map the
// result to a camelCase DTO or map a domain error to the { error } envelope.
// Business rules live in the services, never here. Shapes follow
// docs/api-contract.md; cookie/CORS follow decisions/0008.
package web

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/HakeemTheEmperor/yiv-server/internal/auth"
	"github.com/HakeemTheEmperor/yiv-server/internal/config"
	"github.com/HakeemTheEmperor/yiv-server/internal/service"
)

// Server holds the dependencies the handlers need and builds the router.
type Server struct {
	cfg         *config.Config
	sessions    *auth.Sessions
	github      *auth.GitHub
	roadmaps    *service.RoadmapService
	items       *service.ItemService
	users       *service.UserService
	editions    *service.EditionService
	records     *service.RecordService
	attachments *service.AttachmentService
	conns       *service.ConnectionService
	sync        *service.SyncService
	wrapped     *service.WrappedService
	logger      *slog.Logger
}

// NewServer wires the web layer to config, auth, and the services.
func NewServer(
	cfg *config.Config,
	sessions *auth.Sessions,
	github *auth.GitHub,
	roadmaps *service.RoadmapService,
	items *service.ItemService,
	users *service.UserService,
	editions *service.EditionService,
	records *service.RecordService,
	attachments *service.AttachmentService,
	conns *service.ConnectionService,
	sync *service.SyncService,
	wrapped *service.WrappedService,
	logger *slog.Logger,
) *Server {
	return &Server{
		cfg:         cfg,
		sessions:    sessions,
		github:      github,
		roadmaps:    roadmaps,
		items:       items,
		users:       users,
		editions:    editions,
		records:     records,
		attachments: attachments,
		conns:       conns,
		sync:        sync,
		wrapped:     wrapped,
		logger:      logger,
	}
}

// Handler builds the application's http.Handler: the route table wrapped in
// CORS. Every /api/* route requires a session (requireUser); /auth/* and
// /healthz are public.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealthz)

	// Auth (public).
	mux.HandleFunc("GET /auth/github/login", s.handleLogin)
	mux.HandleFunc("GET /auth/github/callback", s.handleCallback)
	mux.HandleFunc("POST /auth/logout", s.handleLogout)

	// API (session required).
	mux.HandleFunc("GET /api/me", s.requireUser(s.handleMe))
	mux.HandleFunc("GET /api/roadmap", s.requireUser(s.handleRoadmap))
	mux.HandleFunc("GET /api/themes", s.requireUser(s.handleThemes))
	mux.HandleFunc("POST /api/items", s.requireUser(s.handleCreateItem))
	mux.HandleFunc("PATCH /api/items/{id}", s.requireUser(s.handleEditItem))
	mux.HandleFunc("POST /api/items/{id}/move", s.requireUser(s.handleMoveItem))
	mux.HandleFunc("POST /api/items/{id}/status", s.requireUser(s.handleSetStatus))
	mux.HandleFunc("POST /api/items/{id}/notes", s.requireUser(s.handleAddNote))
	mux.HandleFunc("GET /api/items/{id}/updates", s.requireUser(s.handleUpdates))
	mux.HandleFunc("POST /api/quarters/{q}/reorder", s.requireUser(s.handleReorder))
	mux.HandleFunc("DELETE /api/items/{id}", s.requireUser(s.handleDeleteItem))

	// Bulk item operations (v1.6).
	mux.HandleFunc("POST /api/items/bulk-delete", s.requireUser(s.handleBulkDeleteItems))
	mux.HandleFunc("POST /api/items/bulk-status", s.requireUser(s.handleBulkSetStatus))
	mux.HandleFunc("POST /api/items/bulk-theme", s.requireUser(s.handleBulkSetItemTheme))

	// Editions (v1).
	mux.HandleFunc("GET /api/editions", s.requireUser(s.handleListEditions))
	mux.HandleFunc("POST /api/editions", s.requireUser(s.handleCreateEdition))

	// Records (v1).
	mux.HandleFunc("GET /api/records", s.requireUser(s.handleListRecords))
	mux.HandleFunc("POST /api/records", s.requireUser(s.handleCreateRecord))
	mux.HandleFunc("PATCH /api/records/{id}", s.requireUser(s.handleEditRecord))
	mux.HandleFunc("DELETE /api/records/{id}", s.requireUser(s.handleDeleteRecord))

	// Bulk record operations (v1.6).
	mux.HandleFunc("POST /api/records/bulk-delete", s.requireUser(s.handleBulkDeleteRecords))
	mux.HandleFunc("POST /api/records/bulk-theme", s.requireUser(s.handleBulkSetRecordTheme))

	// Attachments (v1).
	mux.HandleFunc("POST /api/records/{id}/attachments", s.requireUser(s.handleUploadAttachment))
	mux.HandleFunc("POST /api/records/{id}/attachments/reorder", s.requireUser(s.handleReorderAttachments))
	mux.HandleFunc("GET /api/attachments/{id}", s.requireUser(s.handleServeAttachment))
	mux.HandleFunc("DELETE /api/attachments/{id}", s.requireUser(s.handleDeleteAttachment))

	// GitHub sync (v1.5).
	mux.HandleFunc("GET /api/github/connection", s.requireUser(s.handleGitHubConnection))
	mux.HandleFunc("POST /api/github/connect", s.requireUser(s.handleGitHubConnect))
	mux.HandleFunc("DELETE /api/github/connection", s.requireUser(s.handleGitHubDisconnect))
	mux.HandleFunc("POST /api/github/sync", s.requireUser(s.handleGitHubSync))

	// The wrapped (v2).
	mux.HandleFunc("GET /api/wrapped", s.requireUser(s.handleWrapped))

	return s.withCORS(mux)
}

// handleHealthz is a liveness probe.
func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ok"))
}

// --- middleware -------------------------------------------------------------

type ctxKey int

const userIDKey ctxKey = iota

// requireUser verifies the session cookie, puts the user id in the request
// context, and calls next — or returns 401 for an absent/invalid session.
func (s *Server) requireUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := s.sessions.Get(r)
		if !ok {
			writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		ctx := context.WithValue(r.Context(), userIDKey, userID)
		next(w, r.WithContext(ctx))
	}
}

// userID retrieves the authenticated user id placed by requireUser.
func userID(ctx context.Context) string {
	id, _ := ctx.Value(userIDKey).(string)
	return id
}

// withCORS allows the configured app origin to make credentialed requests and
// answers preflight (decisions/0008).
func (s *Server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin != "" && origin == s.cfg.AppOrigin {
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Vary", "Origin")
			if r.Method == http.MethodOptions {
				h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, DELETE, OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
