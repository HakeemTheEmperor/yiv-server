package web

import (
	"net/http"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/auth"
)

// oauthStateCookie is the short-lived cookie holding the OAuth state, compared
// against the callback's state to defend the flow against CSRF.
const oauthStateCookie = "yiv_oauth_state"

// handleLogin starts the OAuth flow: mint a state, stash it in a short-lived
// cookie, and redirect to GitHub's authorize page.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	state, err := auth.NewState()
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookie,
		Value:    state,
		Path:     "/auth",
		HttpOnly: true,
		Secure:   s.cfg.CookieSecure(),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int((10 * time.Minute).Seconds()),
	})
	http.Redirect(w, r, s.github.AuthCodeURL(state), http.StatusFound)
}

// handleCallback completes the flow: check the state, exchange the code, upsert
// the user, set the session cookie, and redirect to the app.
func (s *Server) handleCallback(w http.ResponseWriter, r *http.Request) {
	// A connect-state cookie means this is the "connect GitHub sync" round-trip,
	// not sign-in: store the token instead of (re)authenticating the session.
	if c, err := r.Cookie(connectStateCookie); err == nil && c.Value != "" {
		s.handleConnectCallback(w, r, c.Value)
		return
	}

	stateCookie, err := r.Cookie(oauthStateCookie)
	if err != nil || stateCookie.Value == "" || stateCookie.Value != r.URL.Query().Get("state") {
		writeErrorCode(w, http.StatusBadRequest, "validation", "invalid OAuth state")
		return
	}
	// The state is single-use; clear it.
	http.SetCookie(w, &http.Cookie{Name: oauthStateCookie, Path: "/auth", MaxAge: -1})

	code := r.URL.Query().Get("code")
	if code == "" {
		writeErrorCode(w, http.StatusBadRequest, "validation", "missing code")
		return
	}

	user, err := s.github.Authenticate(r.Context(), code)
	if err != nil {
		writeError(w, s.logger, err)
		return
	}

	s.sessions.Set(w, user.ID)
	http.Redirect(w, r, s.cfg.AppOrigin, http.StatusFound)
}

// handleLogout clears the session cookie.
func (s *Server) handleLogout(w http.ResponseWriter, _ *http.Request) {
	s.sessions.Clear(w)
	w.WriteHeader(http.StatusNoContent)
}

// handleMe returns the authenticated user.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	user, err := s.users.Get(r.Context(), userID(r.Context()))
	if err != nil {
		writeError(w, s.logger, err)
		return
	}
	writeJSON(w, http.StatusOK, meDTO{
		ID:          user.ID,
		GitHubLogin: user.GitHubLogin,
		Name:        user.Name,
		AvatarURL:   user.AvatarURL,
	})
}
