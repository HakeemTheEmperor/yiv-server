package auth

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HakeemTheEmperor/yiv-server/internal/config"
)

func testSessions() *Sessions {
	return NewSessions(&config.Config{
		SessionSecret: "a-sufficiently-long-test-secret",
		BaseURL:       "http://localhost:8080", // not https → cookie not Secure in dev
	})
}

// setAndReadBack sets a session for userID and returns a request carrying the
// resulting cookie, plus the raw cookie value.
func setAndReadBack(t *testing.T, s *Sessions, userID string) (*http.Request, string) {
	t.Helper()
	rr := httptest.NewRecorder()
	s.Set(rr, userID)

	cookies := rr.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != cookieName {
		t.Fatalf("expected one %s cookie, got %+v", cookieName, cookies)
	}
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(cookies[0])
	return req, cookies[0].Value
}

func TestSessionRoundTrip(t *testing.T) {
	s := testSessions()
	req, _ := setAndReadBack(t, s, "user-123")

	got, ok := s.Get(req)
	if !ok || got != "user-123" {
		t.Fatalf("Get = (%q, %v), want (user-123, true)", got, ok)
	}
}

func TestSessionRejectsTamperedSignature(t *testing.T) {
	s := testSessions()
	_, value := setAndReadBack(t, s, "user-123")

	// Flip the last character of the signature.
	last := value[len(value)-1]
	flipped := byte('a')
	if last == 'a' {
		flipped = 'b'
	}
	tampered := value[:len(value)-1] + string(flipped)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: tampered})
	if _, ok := s.Get(req); ok {
		t.Fatal("tampered signature was accepted")
	}
}

func TestSessionRejectsTamperedUserID(t *testing.T) {
	s := testSessions()
	_, value := setAndReadBack(t, s, "user-123")

	// Keep the signature, change the id it signed.
	i := strings.LastIndexByte(value, '.')
	tampered := "user-999" + value[i:]

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(&http.Cookie{Name: cookieName, Value: tampered})
	if _, ok := s.Get(req); ok {
		t.Fatal("tampered user id was accepted")
	}
}

func TestSessionGetNoCookie(t *testing.T) {
	s := testSessions()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if _, ok := s.Get(req); ok {
		t.Fatal("Get with no cookie reported ok")
	}
}

func TestSessionClearExpiresCookie(t *testing.T) {
	s := testSessions()
	rr := httptest.NewRecorder()
	s.Clear(rr)

	cookies := rr.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Clear set %d cookies, want 1", len(cookies))
	}
	c := cookies[0]
	if c.Name != cookieName || c.Value != "" || c.MaxAge >= 0 {
		t.Errorf("clear cookie = %+v, want empty value and negative MaxAge", c)
	}
}
