package auth

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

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

// Authenticate completes the sign-in callback: exchange the code for a token,
// fetch the GitHub user, and upsert it — returning the local user. The token is
// discarded (sign-in stays tokenless — decisions/0005, 0018).
func (g *GitHub) Authenticate(ctx context.Context, code string) (*models.User, error) {
	user, _, err := g.exchangeAndEnsure(ctx, code)
	return user, err
}

// Connection carries the captured OAuth token after a connect flow, for the
// connection service to store encrypted (decisions/0018). AccessToken is the
// raw token; Scopes is the space-separated list GitHub granted.
type Connection struct {
	AccessToken string
	Scopes      string
}

// AuthenticateConnect completes the connect-sync callback: like Authenticate it
// exchanges the code and upserts the user, but also returns the OAuth token and
// granted scopes so the caller can persist the connection (decisions/0018). The
// connect flow reuses the read:user scope — no widening for v1.5.
func (g *GitHub) AuthenticateConnect(ctx context.Context, code string) (*models.User, *Connection, error) {
	user, token, err := g.exchangeAndEnsure(ctx, code)
	if err != nil {
		return nil, nil, err
	}
	scopes, _ := token.Extra("scope").(string)
	return user, &Connection{AccessToken: token.AccessToken, Scopes: scopes}, nil
}

// exchangeAndEnsure exchanges the OAuth code, fetches the GitHub user, and
// upserts the local identity — the shared core of sign-in and connect.
func (g *GitHub) exchangeAndEnsure(ctx context.Context, code string) (*models.User, *oauth2.Token, error) {
	token, err := g.conf.Exchange(ctx, code)
	if err != nil {
		return nil, nil, fmt.Errorf("auth: exchange code: %w", err)
	}
	gu, err := g.fetchUser(ctx, token)
	if err != nil {
		return nil, nil, err
	}
	user, err := g.users.EnsureUser(ctx, g.db, gu.ID, gu.Login, gu.Name, gu.AvatarURL)
	if err != nil {
		return nil, nil, err
	}
	return user, token, nil
}

// RevokeToken best-effort revokes an OAuth token at GitHub (decisions/0018),
// called on disconnect. It uses the OAuth app's client credentials as basic
// auth: DELETE /applications/{client_id}/token with the token in the body.
// Satisfies service.TokenRevoker.
func (g *GitHub) RevokeToken(ctx context.Context, token string) error {
	body := strings.NewReader(`{"access_token":` + strconv.Quote(token) + `}`)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete,
		g.apiBaseURL+"/applications/"+g.conf.ClientID+"/token", body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(g.conf.ClientID, g.conf.ClientSecret)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("auth: revoke token: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		return fmt.Errorf("auth: revoke token returned %s", resp.Status)
	}
	return nil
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
