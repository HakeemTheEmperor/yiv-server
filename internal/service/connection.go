package service

import (
	"context"
	"errors"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/crypto"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// ConnectionStore is the slice of the store ConnectionService needs.
type ConnectionStore interface {
	UpsertGitHubConnection(ctx context.Context, db store.DBTX, c *models.GitHubConnection) (*models.GitHubConnection, error)
	GetGitHubConnection(ctx context.Context, db store.DBTX, userID string) (*models.GitHubConnection, error)
	DeleteGitHubConnection(ctx context.Context, db store.DBTX, userID string) error
	TouchGitHubSync(ctx context.Context, db store.DBTX, userID string, syncedAt *time.Time, lastErr *string) error
}

// TokenRevoker best-effort revokes an OAuth token at GitHub on disconnect
// (decisions/0018). Implemented by the auth layer; optional (nil → skip).
type TokenRevoker interface {
	RevokeToken(ctx context.Context, token string) error
}

// ConnectionService owns the GitHub connection lifecycle for v1.5 sync: storing
// the OAuth token encrypted at rest, loading + decrypting it at sync time,
// reporting status, and disconnecting (decisions/0017, 0018). The token is only
// ever plaintext in memory; the encryption key stays in this process.
type ConnectionService struct {
	store   ConnectionStore
	db      store.DBTX
	key     []byte
	revoker TokenRevoker
}

// NewConnectionService wires the service to a store, its pool querier, the
// 32-byte token-encryption key (config.TokenEncKey), and an optional revoker.
func NewConnectionService(st ConnectionStore, db store.DBTX, key []byte, revoker TokenRevoker) *ConnectionService {
	return &ConnectionService{store: st, db: db, key: key, revoker: revoker}
}

// ConnectionStatus is the connection view the API/UI needs: whether a
// connection exists, which account, when it last synced, and whether the last
// sync failed (surfaced as needs-reconnect).
type ConnectionStatus struct {
	Connected      bool
	GitHubLogin    string
	Scopes         string
	LastSyncedAt   *time.Time
	LastError      *string
	NeedsReconnect bool
}

// Connect stores (encrypting) the OAuth token for a user, upserting the
// connection row. Driven by the connect-OAuth callback (p-703).
func (s *ConnectionService) Connect(ctx context.Context, userID, token, login, scopes string) error {
	if token == "" {
		return validationf("missing github token")
	}
	sealed, err := crypto.Seal(s.key, []byte(token))
	if err != nil {
		return err
	}
	_, err = s.store.UpsertGitHubConnection(ctx, s.db, &models.GitHubConnection{
		UserID:      userID,
		TokenEnc:    sealed,
		Scopes:      scopes,
		GitHubLogin: login,
	})
	return err
}

// Token loads and decrypts the stored OAuth token for sync use (p-702). A
// missing connection maps to ErrNotFound.
func (s *ConnectionService) Token(ctx context.Context, userID string) (string, error) {
	c, err := s.store.GetGitHubConnection(ctx, s.db, userID)
	if err != nil {
		return "", mapNotFound(err)
	}
	plaintext, err := crypto.Open(s.key, c.TokenEnc)
	if err != nil {
		return "", err
	}
	return string(plaintext), nil
}

// Status reports a user's connection state. A missing row is simply "not
// connected", not an error.
func (s *ConnectionService) Status(ctx context.Context, userID string) (*ConnectionStatus, error) {
	c, err := s.store.GetGitHubConnection(ctx, s.db, userID)
	if errors.Is(err, store.ErrNoRows) {
		return &ConnectionStatus{Connected: false}, nil
	}
	if err != nil {
		return nil, err
	}
	return &ConnectionStatus{
		Connected:      true,
		GitHubLogin:    c.GitHubLogin,
		Scopes:         c.Scopes,
		LastSyncedAt:   c.LastSyncedAt,
		LastError:      c.LastError,
		NeedsReconnect: c.LastError != nil,
	}, nil
}

// Disconnect deletes the connection and best-effort revokes the token at
// GitHub. A missing connection is a no-op (idempotent).
func (s *ConnectionService) Disconnect(ctx context.Context, userID string) error {
	c, err := s.store.GetGitHubConnection(ctx, s.db, userID)
	if errors.Is(err, store.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if s.revoker != nil {
		if token, err := crypto.Open(s.key, c.TokenEnc); err == nil {
			_ = s.revoker.RevokeToken(ctx, string(token)) // best-effort; failure is non-fatal
		}
	}
	return s.store.DeleteGitHubConnection(ctx, s.db, userID)
}

// MarkSynced records a successful sync at time at, clearing any prior error.
func (s *ConnectionService) MarkSynced(ctx context.Context, userID string, at time.Time) error {
	return s.store.TouchGitHubSync(ctx, s.db, userID, &at, nil)
}

// MarkSyncError records a failed sync, leaving last_synced_at as it was.
func (s *ConnectionService) MarkSyncError(ctx context.Context, userID, msg string) error {
	return s.store.TouchGitHubSync(ctx, s.db, userID, nil, &msg)
}
