package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeConnectionStore holds one connection row in memory.
type fakeConnectionStore struct {
	conn *models.GitHubConnection
}

func (f *fakeConnectionStore) UpsertGitHubConnection(_ context.Context, _ store.DBTX, c *models.GitHubConnection) (*models.GitHubConnection, error) {
	cp := *c
	if f.conn != nil {
		cp.LastSyncedAt = f.conn.LastSyncedAt // preserve across reconnect
	}
	cp.LastError = nil
	cp.ConnectedAt = time.Now()
	f.conn = &cp
	out := cp
	return &out, nil
}

func (f *fakeConnectionStore) GetGitHubConnection(_ context.Context, _ store.DBTX, _ string) (*models.GitHubConnection, error) {
	if f.conn == nil {
		return nil, store.ErrNoRows
	}
	cp := *f.conn
	return &cp, nil
}

func (f *fakeConnectionStore) DeleteGitHubConnection(_ context.Context, _ store.DBTX, _ string) error {
	if f.conn == nil {
		return store.ErrNoRows
	}
	f.conn = nil
	return nil
}

func (f *fakeConnectionStore) TouchGitHubSync(_ context.Context, _ store.DBTX, _ string, syncedAt *time.Time, lastErr *string) error {
	if f.conn == nil {
		return store.ErrNoRows
	}
	if syncedAt != nil {
		f.conn.LastSyncedAt = syncedAt
	}
	f.conn.LastError = lastErr
	return nil
}

// fakeRevoker records the token it was asked to revoke.
type fakeRevoker struct {
	revoked string
	err     error
}

func (r *fakeRevoker) RevokeToken(_ context.Context, token string) error {
	r.revoked = token
	return r.err
}

func testKey(t *testing.T) []byte {
	t.Helper()
	k := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, k); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	return k
}

func TestConnectStoresCiphertextAndTokenDecrypts(t *testing.T) {
	ctx := context.Background()
	fs := &fakeConnectionStore{}
	rev := &fakeRevoker{}
	svc := NewConnectionService(fs, nil, testKey(t), rev)

	const token = "gho_the-secret-token"
	if err := svc.Connect(ctx, "user-1", token, "octocat", "read:user"); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// At rest it is ciphertext — never the plaintext token.
	if fs.conn == nil {
		t.Fatal("no connection stored")
	}
	if bytes.Contains(fs.conn.TokenEnc, []byte(token)) {
		t.Fatal("stored token_enc contains the plaintext token")
	}
	if fs.conn.GitHubLogin != "octocat" || fs.conn.Scopes != "read:user" {
		t.Fatalf("unexpected row: %+v", fs.conn)
	}

	// It decrypts back for sync use.
	got, err := svc.Token(ctx, "user-1")
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if got != token {
		t.Fatalf("decrypted token mismatch: got %q want %q", got, token)
	}
}

func TestConnectRejectsEmptyToken(t *testing.T) {
	svc := NewConnectionService(&fakeConnectionStore{}, nil, testKey(t), nil)
	if err := svc.Connect(context.Background(), "u", "", "octocat", ""); !errors.Is(err, ErrValidation) {
		t.Fatalf("empty token: got %v want ErrValidation", err)
	}
}

func TestTokenMissingIsNotFound(t *testing.T) {
	svc := NewConnectionService(&fakeConnectionStore{}, nil, testKey(t), nil)
	if _, err := svc.Token(context.Background(), "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing token: got %v want ErrNotFound", err)
	}
}

func TestStatus(t *testing.T) {
	ctx := context.Background()
	svc := NewConnectionService(&fakeConnectionStore{}, nil, testKey(t), nil)

	// Not connected.
	st, err := svc.Status(ctx, "u")
	if err != nil {
		t.Fatalf("Status (none): %v", err)
	}
	if st.Connected {
		t.Fatal("expected not connected")
	}

	// Connected, no error yet.
	if err := svc.Connect(ctx, "u", "tok", "octocat", ""); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	st, _ = svc.Status(ctx, "u")
	if !st.Connected || st.GitHubLogin != "octocat" || st.NeedsReconnect {
		t.Fatalf("unexpected status: %+v", st)
	}

	// A recorded sync error surfaces as needs-reconnect.
	if err := svc.MarkSyncError(ctx, "u", "401 from github"); err != nil {
		t.Fatalf("MarkSyncError: %v", err)
	}
	st, _ = svc.Status(ctx, "u")
	if !st.NeedsReconnect || st.LastError == nil {
		t.Fatalf("expected needs-reconnect, got %+v", st)
	}

	// A later success clears it and stamps last_synced_at.
	now := time.Now()
	if err := svc.MarkSynced(ctx, "u", now); err != nil {
		t.Fatalf("MarkSynced: %v", err)
	}
	st, _ = svc.Status(ctx, "u")
	if st.NeedsReconnect || st.LastError != nil || st.LastSyncedAt == nil {
		t.Fatalf("expected cleared+stamped, got %+v", st)
	}
}

func TestDisconnectRevokesAndDeletes(t *testing.T) {
	ctx := context.Background()
	fs := &fakeConnectionStore{}
	rev := &fakeRevoker{}
	svc := NewConnectionService(fs, nil, testKey(t), rev)

	if err := svc.Connect(ctx, "u", "tok-to-revoke", "octocat", ""); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	if err := svc.Disconnect(ctx, "u"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if rev.revoked != "tok-to-revoke" {
		t.Fatalf("revoker got %q want the plaintext token", rev.revoked)
	}
	if fs.conn != nil {
		t.Fatal("connection row not deleted")
	}

	// Idempotent: disconnecting again is a no-op, not an error.
	if err := svc.Disconnect(ctx, "u"); err != nil {
		t.Fatalf("second Disconnect: %v", err)
	}
}
