package web

import (
	"net/http"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/auth"
)

// connectStateCookie holds the short-lived OAuth state for the connect flow,
// distinct from the sign-in state cookie so one callback can tell them apart.
const connectStateCookie = "yiv_connect_state"

// handleGitHubConnection reports the user's GitHub connection (decisions/0017).
func (s *Server) handleGitHubConnection(w http.ResponseWriter, r *http.Request) {
	st, err := s.conns.Status(r.Context(), userID(r.Context()))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	status := "disconnected"
	if st.Connected {
		status = "connected"
		if st.NeedsReconnect {
			status = "needs_reconnect"
		}
	}
	writeJSON(w, http.StatusOK, connectionDTO{
		Connected:    st.Connected,
		Scopes:       st.Scopes,
		GitHubLogin:  st.GitHubLogin,
		LastSyncedAt: formatTimePtr(st.LastSyncedAt),
		Status:       status,
	})
}

// handleGitHubConnect starts the connect OAuth round-trip: mint a state, stash
// it in a short-lived cookie, and return GitHub's authorize URL for the SPA to
// navigate to. The callback (handleCallback) stores the token (p-701).
func (s *Server) handleGitHubConnect(w http.ResponseWriter, r *http.Request) {
	state, err := auth.NewState()
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     connectStateCookie,
		Value:    state,
		Path:     "/auth",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((10 * time.Minute).Seconds()),
	})
	writeJSON(w, http.StatusOK, map[string]string{"authorizeUrl": s.github.AuthCodeURL(state)})
}

// handleConnectCallback completes the connect flow (reached from handleCallback
// when the connect-state cookie is present): verify state, require a session,
// capture the token, and store the connection. The sign-in session is left as
// it is — connecting does not re-authenticate the app session.
func (s *Server) handleConnectCallback(w http.ResponseWriter, r *http.Request, stateCookie string) {
	// The connect state is single-use; clear it either way.
	http.SetCookie(w, &http.Cookie{Name: connectStateCookie, Path: "/auth", MaxAge: -1})

	if stateCookie == "" || stateCookie != r.URL.Query().Get("state") {
		writeErrorCode(w, http.StatusBadRequest, "validation", "invalid OAuth state")
		return
	}
	uid, ok := s.sessions.Get(r)
	if !ok {
		writeErrorCode(w, http.StatusUnauthorized, "unauthorized", "sign in before connecting GitHub")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		writeErrorCode(w, http.StatusBadRequest, "validation", "missing code")
		return
	}

	user, conn, err := s.github.AuthenticateConnect(r.Context(), code)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	if err := s.conns.Connect(r.Context(), uid, conn.AccessToken, user.GitHubLogin, conn.Scopes); err != nil {
		writeError(w, s.logger, err)
		return
	}
	http.Redirect(w, r, s.cfg.AppOrigin, http.StatusFound)
}

// handleGitHubDisconnect removes the connection (and best-effort revokes the
// token). Idempotent: disconnecting when not connected still returns 204.
func (s *Server) handleGitHubDisconnect(w http.ResponseWriter, r *http.Request) {
	if err := s.conns.Disconnect(r.Context(), userID(r.Context())); err != nil {
		writeError(w, s.logger, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type syncReq struct {
	Year int `json:"year"`
}

// handleGitHubSync runs SyncYear for the posted year, returning the summary.
// needs-reconnect → 409, cooldown → 429 (mapped in writeError).
func (s *Server) handleGitHubSync(w http.ResponseWriter, r *http.Request) {
	var req syncReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, s.logger, err)
		return
	}
	if req.Year < 2000 || req.Year > 3000 {
		writeErrorCode(w, http.StatusBadRequest, "validation", "year must be a 4-digit year")
		return
	}
	res, err := s.sync.SyncYear(r.Context(), userID(r.Context()), req.Year)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, syncResultDTO{Added: res.Added, Updated: res.Updated, Skipped: res.Skipped})
}
