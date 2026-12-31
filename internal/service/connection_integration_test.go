package service

import (
	"bytes"
	"context"
	"crypto/rand"
	"io"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/HakeemTheEmperor/yiv-server/internal/store"
	"github.com/HakeemTheEmperor/yiv-server/migrations"
)

// TestGitHubConnectionAgainstPostgres proves the token is ciphertext at rest in
// the real github_connections table and decrypts back for use. It runs only
// when TEST_DATABASE_URL points at a disposable Postgres; otherwise it skips.
func TestGitHubConnectionAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the connection integration test")
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	if err := store.Migrate(ctx, pool, migrations.FS); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	ps := store.New(pool)
	key := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		t.Fatalf("rand key: %v", err)
	}
	svc := NewConnectionService(ps, ps.DB(), key, nil)

	ghID := time.Now().UnixNano()
	user, err := ps.EnsureUser(ctx, ps.DB(), ghID, "octocat", nil, nil)
	if err != nil {
		t.Fatalf("EnsureUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `delete from users where id = $1::uuid`, user.ID)
	})

	const token = "gho_integration-secret-token"
	if err := svc.Connect(ctx, user.ID, token, "octocat", "read:user"); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Read the raw column straight from the table: it must not hold the plaintext.
	var raw []byte
	if err := pool.QueryRow(ctx,
		`select token_enc from github_connections where user_id = $1::uuid`, user.ID,
	).Scan(&raw); err != nil {
		t.Fatalf("read token_enc: %v", err)
	}
	if len(raw) == 0 {
		t.Fatal("token_enc is empty")
	}
	if bytes.Contains(raw, []byte(token)) {
		t.Fatal("token_enc at rest contains the plaintext token")
	}

	// And it decrypts back through the service.
	got, err := svc.Token(ctx, user.ID)
	if err != nil {
		t.Fatalf("Token: %v", err)
	}
	if got != token {
		t.Fatalf("decrypted token mismatch: got %q want %q", got, token)
	}

	// Status reflects the live connection; disconnect removes it.
	st, err := svc.Status(ctx, user.ID)
	if err != nil || !st.Connected || st.GitHubLogin != "octocat" {
		t.Fatalf("Status: %+v err=%v", st, err)
	}
	if err := svc.Disconnect(ctx, user.ID); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	st, _ = svc.Status(ctx, user.ID)
	if st.Connected {
		t.Fatal("still connected after Disconnect")
	}
}
