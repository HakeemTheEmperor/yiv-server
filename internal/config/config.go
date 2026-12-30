// Package config loads the server's runtime configuration from the
// environment. It depends on nothing else in the module (decisions/0009).
package config

import (
	"fmt"
	"os"
	"strings"
)

// Config is the fully-resolved server configuration.
type Config struct {
	// DatabaseURL is the Postgres connection string (pgx).
	DatabaseURL string
	// GitHubClientID / GitHubClientSecret are the GitHub OAuth app credentials.
	GitHubClientID     string
	GitHubClientSecret string
	// SessionSecret signs the session cookie. Must be non-empty.
	SessionSecret string
	// Addr is the listen address, e.g. ":8080".
	Addr string
	// BaseURL is this API's public base URL (used to build the OAuth callback).
	BaseURL string
	// AppOrigin is the SPA origin allowed by CORS, e.g. "https://app.yiv.dev".
	AppOrigin string
}

// Load reads configuration from the environment, applies defaults, and
// validates what must be present. It returns an error naming every missing
// required value rather than failing on the first one.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		GitHubClientID:     os.Getenv("GITHUB_CLIENT_ID"),
		GitHubClientSecret: os.Getenv("GITHUB_CLIENT_SECRET"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		Addr:               getenv("YIV_ADDR", ":8080"),
		BaseURL:            os.Getenv("YIV_BASE_URL"),
		AppOrigin:          os.Getenv("APP_ORIGIN"),
	}

	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if c.SessionSecret == "" {
		missing = append(missing, "SESSION_SECRET")
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("config: missing required env vars: %s", strings.Join(missing, ", "))
	}

	return c, nil
}

// getenv returns the environment value for key, or def when unset or empty.
func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
