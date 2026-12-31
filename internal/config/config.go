// Package config loads the server's runtime configuration from the
// environment. It depends on nothing else in the module (decisions/0009).
package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// tokenKeyBytes is the required length of the decoded TOKEN_ENC_KEY (AES-256).
// Kept as a literal here so config depends on nothing (decisions/0009); it must
// match internal/crypto.KeySize.
const tokenKeyBytes = 32

// Config is the fully-resolved server configuration.
type Config struct {
	// DatabaseURL is the Postgres connection string (pgx).
	DatabaseURL string
	// GitHubClientID / GitHubClientSecret are the GitHub OAuth app credentials.
	GitHubClientID     string
	GitHubClientSecret string
	// GitHubGraphQLEndpoint overrides the GraphQL endpoint used by v1.5 sync
	// (GITHUB_GRAPHQL_ENDPOINT). Empty uses GitHub's default; set it for GitHub
	// Enterprise or a test stub.
	GitHubGraphQLEndpoint string
	// SessionSecret signs the session cookie. Must be non-empty.
	SessionSecret string
	// TokenEncKey is the 32-byte AES-256 key that encrypts stored GitHub OAuth
	// tokens at rest (decisions/0018), decoded from TOKEN_ENC_KEY (base64 of 32
	// bytes). Required at boot; a single static key with no rotation in v1.5 —
	// losing or changing it makes every stored token undecryptable.
	TokenEncKey []byte
	// Addr is the listen address, e.g. ":8080". In prod on Render (decisions/0023)
	// the platform injects a dynamic PORT and routes to it; PORT takes precedence
	// over YIV_ADDR so the first deploy binds the right port and passes the health
	// check.
	Addr string
	// BaseURL is this API's public base URL (used to build the OAuth callback).
	BaseURL string
	// AppOrigin is the SPA origin allowed by CORS, e.g. "https://app.yiv.dev".
	AppOrigin string
	// CookieDomain scopes the session cookie in prod (e.g. ".yiv.app" so it is
	// first-party across app/api subdomains — decisions/0008). Empty in dev,
	// where the cookie is host-only behind the Vite proxy.
	CookieDomain string

	// Image storage (decisions/0011). StorageBackend selects the blob driver:
	// "local" (dev, files under BlobLocalRoot) or "s3" (any S3-compatible store).
	StorageBackend string
	BlobLocalRoot  string
	// The S3 set is read whenever StorageBackend == "s3". S3Endpoint is empty for
	// AWS S3 (then S3Region applies) and set to the provider endpoint for R2 /
	// MinIO / other S3-compatible stores. S3PublicBase, when set, serves objects
	// from a CDN/public base instead of presigned URLs. Secrets come from env.
	S3Endpoint        string
	S3Region          string
	S3Bucket          string
	S3AccessKeyID     string
	S3SecretAccessKey string
	S3PublicBase      string
	S3ForcePathStyle  bool

	// Wrapped thresholds (v2, decisions/0021). The content state the aggregation
	// endpoint reports is chosen by these: a year with ≥ WrappedFullMinRecords
	// records across ≥ WrappedFullMinThemes themes is "full", one with at least a
	// visible scene but below that bar is "quieter", and the headline scene needs
	// ≥ WrappedMinRecords records to show. Start conservative, tune later.
	WrappedFullMinRecords int
	WrappedFullMinThemes  int
	WrappedMinRecords     int
}

// CookieSecure reports whether the session cookie should carry the Secure
// attribute — true whenever the API is served over HTTPS (prod).
func (c *Config) CookieSecure() bool {
	return strings.HasPrefix(c.BaseURL, "https://")
}

// Load reads configuration from the environment, applies defaults, and
// validates what must be present. It returns an error naming every missing
// required value rather than failing on the first one.
func Load() (*Config, error) {
	c := &Config{
		DatabaseURL:        os.Getenv("DATABASE_URL"),
		GitHubClientID:        os.Getenv("GITHUB_CLIENT_ID"),
		GitHubClientSecret:    os.Getenv("GITHUB_CLIENT_SECRET"),
		GitHubGraphQLEndpoint: os.Getenv("GITHUB_GRAPHQL_ENDPOINT"),
		SessionSecret:      os.Getenv("SESSION_SECRET"),
		Addr:               listenAddr(),
		BaseURL:            os.Getenv("YIV_BASE_URL"),
		AppOrigin:          os.Getenv("APP_ORIGIN"),
		CookieDomain:       os.Getenv("COOKIE_DOMAIN"),

		StorageBackend:    getenv("STORAGE_BACKEND", "local"),
		BlobLocalRoot:     getenv("BLOB_LOCAL_ROOT", "./data/blobs"),
		S3Endpoint:        os.Getenv("S3_ENDPOINT"),
		S3Region:          os.Getenv("S3_REGION"),
		S3Bucket:          os.Getenv("S3_BUCKET"),
		S3AccessKeyID:     os.Getenv("S3_ACCESS_KEY_ID"),
		S3SecretAccessKey: os.Getenv("S3_SECRET_ACCESS_KEY"),
		S3PublicBase:      os.Getenv("S3_PUBLIC_BASE"),
		S3ForcePathStyle:  os.Getenv("S3_FORCE_PATH_STYLE") == "true",

		WrappedFullMinRecords: getenvInt("WRAPPED_FULL_MIN_RECORDS", 12),
		WrappedFullMinThemes:  getenvInt("WRAPPED_FULL_MIN_THEMES", 2),
		WrappedMinRecords:     getenvInt("WRAPPED_MIN_RECORDS", 3),
	}

	var missing []string
	if c.DatabaseURL == "" {
		missing = append(missing, "DATABASE_URL")
	}
	if c.SessionSecret == "" {
		missing = append(missing, "SESSION_SECRET")
	}
	switch raw := os.Getenv("TOKEN_ENC_KEY"); raw {
	case "":
		missing = append(missing, "TOKEN_ENC_KEY")
	default:
		key, err := base64.StdEncoding.DecodeString(raw)
		if err != nil || len(key) != tokenKeyBytes {
			return nil, fmt.Errorf("config: TOKEN_ENC_KEY must be base64 of a %d-byte key", tokenKeyBytes)
		}
		c.TokenEncKey = key
	}
	switch c.StorageBackend {
	case "local":
		// BlobLocalRoot has a default; nothing required.
	case "s3":
		for _, req := range []struct{ name, val string }{
			{"S3_BUCKET", c.S3Bucket},
			{"S3_ACCESS_KEY_ID", c.S3AccessKeyID},
			{"S3_SECRET_ACCESS_KEY", c.S3SecretAccessKey},
		} {
			if req.val == "" {
				missing = append(missing, req.name)
			}
		}
		if c.S3Endpoint == "" && c.S3Region == "" {
			missing = append(missing, "S3_REGION (or S3_ENDPOINT)")
		}
	default:
		return nil, fmt.Errorf("config: STORAGE_BACKEND must be \"local\" or \"s3\", got %q", c.StorageBackend)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("config: missing required env vars: %s", strings.Join(missing, ", "))
	}

	return c, nil
}

// listenAddr resolves the HTTP listen address. A platform-injected PORT (Render,
// decisions/0023) wins: it arrives as a bare number, so it is prefixed with ":";
// a PORT already shaped like an address is used as-is. Otherwise YIV_ADDR,
// default ":8080".
func listenAddr() string {
	if p := os.Getenv("PORT"); p != "" {
		if strings.HasPrefix(p, ":") {
			return p
		}
		return ":" + p
	}
	return getenv("YIV_ADDR", ":8080")
}

// getenv returns the environment value for key, or def when unset or empty.
func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// getenvInt returns the environment value for key parsed as an int, or def when
// unset, empty, or unparseable.
func getenvInt(key string, def int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}
