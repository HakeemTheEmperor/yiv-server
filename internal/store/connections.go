package store

import (
	"context"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// --- github connections (v1.5 sync — decisions/0018) ------------------------

// UpsertGitHubConnection inserts or replaces a user's GitHub connection (one
// per user). On reconnect it refreshes the token, scopes, login, and
// connected_at, and clears last_error; last_synced_at is preserved. token_enc
// is the already-sealed bytes (the store never sees plaintext).
func (s *PostgresStore) UpsertGitHubConnection(ctx context.Context, db DBTX, c *models.GitHubConnection) (*models.GitHubConnection, error) {
	const q = `
		insert into github_connections (user_id, token_enc, scopes, github_login)
		values ($1::uuid, $2, $3, $4)
		on conflict (user_id) do update
			set token_enc    = excluded.token_enc,
			    scopes       = excluded.scopes,
			    github_login = excluded.github_login,
			    connected_at = now(),
			    last_error   = null
		returning user_id::text, token_enc, scopes, github_login,
		          last_synced_at, last_error, connected_at`
	var out models.GitHubConnection
	if err := db.QueryRow(ctx, q, c.UserID, c.TokenEnc, c.Scopes, c.GitHubLogin).Scan(
		&out.UserID, &out.TokenEnc, &out.Scopes, &out.GitHubLogin,
		&out.LastSyncedAt, &out.LastError, &out.ConnectedAt,
	); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetGitHubConnection loads a user's connection, or ErrNoRows if none exists.
func (s *PostgresStore) GetGitHubConnection(ctx context.Context, db DBTX, userID string) (*models.GitHubConnection, error) {
	const q = `
		select user_id::text, token_enc, scopes, github_login,
		       last_synced_at, last_error, connected_at
		from github_connections where user_id = $1::uuid`
	var c models.GitHubConnection
	if err := db.QueryRow(ctx, q, userID).Scan(
		&c.UserID, &c.TokenEnc, &c.Scopes, &c.GitHubLogin,
		&c.LastSyncedAt, &c.LastError, &c.ConnectedAt,
	); err != nil {
		return nil, err
	}
	return &c, nil
}

// DeleteGitHubConnection removes a user's connection. A missing row is not an
// error (idempotent disconnect).
func (s *PostgresStore) DeleteGitHubConnection(ctx context.Context, db DBTX, userID string) error {
	_, err := db.Exec(ctx, `delete from github_connections where user_id = $1::uuid`, userID)
	return err
}

// TouchGitHubSync records a sync attempt's outcome: on success pass a non-nil
// syncedAt and nil lastErr; on failure pass a non-nil lastErr (syncedAt stays
// as it was). A nil syncedAt leaves last_synced_at unchanged.
func (s *PostgresStore) TouchGitHubSync(ctx context.Context, db DBTX, userID string, syncedAt *time.Time, lastErr *string) error {
	const q = `
		update github_connections
		set last_synced_at = coalesce($2, last_synced_at),
		    last_error     = $3
		where user_id = $1::uuid`
	_, err := db.Exec(ctx, q, userID, syncedAt, lastErr)
	return err
}
