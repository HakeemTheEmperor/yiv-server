// Package auth holds the GitHub OAuth web flow and the signed-cookie session
// (decisions/0005, 0008). It leans on config and store, and is wired into HTTP
// routes by the web layer (p-103).
package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/config"
)

// cookieName is the session cookie's name.
const cookieName = "yiv_session"

// sessionMaxAge is how long a session lasts.
const sessionMaxAge = 30 * 24 * time.Hour

// Sessions issues and verifies the session: a cookie holding the user id plus
// an HMAC-SHA256 signature over it (no server-side store for v0). A tampered id
// or signature fails verification. Cookie attributes follow decisions/0008:
// HttpOnly, SameSite=Lax, Secure + Domain in prod, relaxed in dev.
type Sessions struct {
	secret []byte
	domain string
	secure bool
}

// NewSessions builds the session manager from config.
func NewSessions(cfg *config.Config) *Sessions {
	return &Sessions{
		secret: []byte(cfg.SessionSecret),
		domain: cfg.CookieDomain,
		secure: cfg.CookieSecure(),
	}
}

// Set writes a signed session cookie for userID.
func (s *Sessions) Set(w http.ResponseWriter, userID string) {
	http.SetCookie(w, s.cookie(s.sign(userID), int(sessionMaxAge.Seconds())))
}

// Clear expires the session cookie.
func (s *Sessions) Clear(w http.ResponseWriter) {
	http.SetCookie(w, s.cookie("", -1))
}

// Get returns the user id from a valid session cookie, or ok=false when the
// cookie is absent, malformed, or its signature does not verify.
func (s *Sessions) Get(r *http.Request) (userID string, ok bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return "", false
	}
	return s.verify(c.Value)
}

// cookie builds a session cookie with the shared attributes.
func (s *Sessions) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName,
		Value:    value,
		Path:     "/",
		Domain:   s.domain,
		HttpOnly: true,
		Secure:   s.secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	}
}

// sign returns "userID.signature", the signature being base64url(HMAC(userID)).
func (s *Sessions) sign(userID string) string {
	return userID + "." + s.mac(userID)
}

// verify splits a cookie value and checks its signature in constant time. User
// ids are UUIDs (no dots), so the last dot cleanly separates id from signature.
func (s *Sessions) verify(value string) (string, bool) {
	i := strings.LastIndexByte(value, '.')
	if i <= 0 || i == len(value)-1 {
		return "", false
	}
	userID, sig := value[:i], value[i+1:]
	if hmac.Equal([]byte(sig), []byte(s.mac(userID))) {
		return userID, true
	}
	return "", false
}

// mac computes the base64url HMAC-SHA256 of msg under the secret.
func (s *Sessions) mac(msg string) string {
	h := hmac.New(sha256.New, s.secret)
	h.Write([]byte(msg))
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}
