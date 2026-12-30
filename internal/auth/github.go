package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/github"

	"github.com/HakeemTheEmperor/yiv-server/internal/config"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// githubAPIBaseURL is GitHub's REST API root; overridable in tests.
const githubAPIBaseURL = "https://api.github.com"

// UserStore is the slice of the store the OAuth flow needs: upsert the signed-in
// GitHub identity. *store.PostgresStore satisfies it.
type UserStore interface {
	EnsureUser(ctx context.Context, db store.DBTX, githubID int64, login string, name, avatarURL *string) (*models.User, error)
}

// GitHub runs the OAuth web flow: build the authorize URL, exchange the code,
// fetch the GitHub user, and upsert it (decisions/0005). Scope is read:user for
// v0; sync scopes are added when that feature lands.
type GitHub struct {
	conf       *oauth2.Config
	users      UserStore
	db         store.DBTX
	apiBaseURL string
}

// NewGitHub wires the OAuth config from app config and the store.
func NewGitHub(cfg *config.Config, users UserStore, db store.DBTX) *GitHub {
	return &GitHub{
		conf: &oauth2.Config{
			ClientID:     cfg.GitHubClientID,
			ClientSecret: cfg.GitHubClientSecret,
			Endpoint:     github.Endpoint,
			RedirectURL:  cfg.BaseURL + "/auth/github/callback",
			Scopes:       []string{"read:user"},
		},
		users:      users,
		db:         db,
		apiBaseURL: githubAPIBaseURL,
	}
}

// AuthCodeURL is the GitHub authorize URL for a login redirect, carrying the
// opaque state the callback must echo back.
func (g *GitHub) AuthCodeURL(state string) string {
	return g.conf.AuthCodeURL(state)
}

// Authenticate completes the callback: exchange the code for a token, fetch the
// GitHub user, and upsert it — returning the local user.
func (g *GitHub) Authenticate(ctx context.Context, code string) (*models.User, error) {
	token, err := g.conf.Exchange(ctx, code)
	if err != nil {
		return nil, fmt.Errorf("auth: exchange code: %w", err)
	}
	gu, err := g.fetchUser(ctx, token)
	if err != nil {
		return nil, err
	}
	return g.users.EnsureUser(ctx, g.db, gu.ID, gu.Login, gu.Name, gu.AvatarURL)
}

// githubUser is the slice of GitHub's /user response we store.
type githubUser struct {
	ID        int64   `json:"id"`
	Login     string  `json:"login"`
	Name      *string `json:"name"`
	AvatarURL *string `json:"avatar_url"`
}

// fetchUser calls GET /user with the OAuth token.
func (g *GitHub) fetchUser(ctx context.Context, token *oauth2.Token) (*githubUser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiBaseURL+"/user", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := g.conf.Client(ctx, token).Do(req)
	if err != nil {
		return nil, fmt.Errorf("auth: fetch github user: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("auth: github /user returned %s", resp.Status)
	}

	var gu githubUser
	if err := json.NewDecoder(resp.Body).Decode(&gu); err != nil {
		return nil, fmt.Errorf("auth: decode github user: %w", err)
	}
	if gu.ID == 0 || gu.Login == "" {
		return nil, fmt.Errorf("auth: github user missing id or login")
	}
	return &gu, nil
}

// NewState returns a cryptographically-random opaque state string. The web
// layer stores it (a short-lived cookie) and checks the callback echoes it, to
// defend the flow against CSRF.
func NewState() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
