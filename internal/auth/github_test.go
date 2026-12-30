package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"golang.org/x/oauth2"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeUserStore records the EnsureUser call and returns a canned user.
type fakeUserStore struct {
	gotGitHubID int64
	gotLogin    string
	gotName     *string
	gotAvatar   *string
}

func (f *fakeUserStore) EnsureUser(_ context.Context, _ store.DBTX, githubID int64, login string, name, avatarURL *string) (*models.User, error) {
	f.gotGitHubID = githubID
	f.gotLogin = login
	f.gotName = name
	f.gotAvatar = avatarURL
	return &models.User{ID: "user-abc", GitHubID: githubID, GitHubLogin: login, Name: name, AvatarURL: avatarURL}, nil
}

// stubGitHub stands in for GitHub's token and /user endpoints.
func stubGitHub(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"gho_test","token_type":"bearer"}`))
	})
	mux.HandleFunc("/user", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); !strings.Contains(got, "gho_test") {
			t.Errorf("/user Authorization = %q, want it to carry the token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":583231,"login":"octocat","name":"The Octocat","avatar_url":"https://example.test/a.png"}`))
	})
	return httptest.NewServer(mux)
}

func TestAuthenticateCreatesUser(t *testing.T) {
	ts := stubGitHub(t)
	defer ts.Close()

	users := &fakeUserStore{}
	g := &GitHub{
		conf: &oauth2.Config{
			ClientID:     "id",
			ClientSecret: "secret",
			Endpoint:     oauth2.Endpoint{AuthURL: ts.URL + "/auth", TokenURL: ts.URL + "/token"},
			RedirectURL:  "http://localhost:8080/auth/github/callback",
			Scopes:       []string{"read:user"},
		},
		users:      users,
		apiBaseURL: ts.URL,
	}

	user, err := g.Authenticate(context.Background(), "the-code")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if user.ID != "user-abc" || user.GitHubLogin != "octocat" {
		t.Errorf("user = %+v, want id user-abc login octocat", user)
	}
	if users.gotGitHubID != 583231 || users.gotLogin != "octocat" {
		t.Errorf("EnsureUser got id=%d login=%q, want 583231/octocat", users.gotGitHubID, users.gotLogin)
	}
	if users.gotName == nil || *users.gotName != "The Octocat" {
		t.Errorf("EnsureUser name = %v, want The Octocat", users.gotName)
	}
}

func TestAuthCodeURLCarriesStateAndScope(t *testing.T) {
	g := &GitHub{conf: &oauth2.Config{
		ClientID: "client-xyz",
		Endpoint: oauth2.Endpoint{AuthURL: "https://github.com/login/oauth/authorize"},
		Scopes:   []string{"read:user"},
	}}
	url := g.AuthCodeURL("state-token-42")
	for _, want := range []string{"client_id=client-xyz", "state=state-token-42", "read%3Auser"} {
		if !strings.Contains(url, want) {
			t.Errorf("authorize URL %q missing %q", url, want)
		}
	}
}
