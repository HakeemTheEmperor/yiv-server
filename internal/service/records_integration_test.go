package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
	"github.com/HakeemTheEmperor/yiv-server/migrations"
)

// TestRecordsRoundTripAgainstPostgres is an integration smoke test for the v1
// record side: user → record (bound to its occurred-on edition) → attachment,
// read back with the attachment attached. It runs only when TEST_DATABASE_URL
// points at a disposable Postgres; otherwise it skips.
func TestRecordsRoundTripAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the integration smoke test")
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
	editions := NewEditionService(ps, ps.DB())
	records := NewRecordService(ps, editions, ps.DB(), nil)

	ghID := time.Now().UnixNano()
	user, err := ps.EnsureUser(ctx, ps.DB(), ghID, "octocat", nil, nil)
	if err != nil {
		t.Fatalf("EnsureUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `delete from users where id = $1::uuid`, user.ID)
	})

	year := time.Now().Year()
	themeID := 2 // open-source
	rec, err := records.Create(ctx, user.ID, CreateRecordInput{
		Kind:        models.RecordContribution,
		Title:       "Merged a non-trivial PR",
		Description: "Upstream fix, two review rounds.",
		ThemeID:     &themeID,
		OccurredOn:  time.Date(year, time.March, 15, 0, 0, 0, 0, time.UTC),
		Details:     map[string]any{"repo": "acme/widgets", "prNumber": 42, "state": "merged"},
	})
	if err != nil {
		t.Fatalf("Create record: %v", err)
	}
	if rec.Source != models.SourceManual {
		t.Errorf("source = %q, want manual", rec.Source)
	}
	if rec.Theme == nil || rec.Theme.Slug != "open-source" {
		t.Errorf("theme = %+v, want open-source", rec.Theme)
	}
	if rec.Details["repo"] != "acme/widgets" {
		t.Errorf("details.repo = %v, want acme/widgets", rec.Details["repo"])
	}

	// Attach an image row (the upload pipeline lands in p-402; here we exercise
	// the store round-trip directly).
	w, h := 1200, 800
	if _, err := ps.InsertAttachment(ctx, ps.DB(), &models.Attachment{
		RecordID:    rec.ID,
		StorageKey:  "records/" + rec.ID + "/shot.png",
		ContentType: "image/png",
		ByteSize:    34567,
		Width:       &w,
		Height:      &h,
	}); err != nil {
		t.Fatalf("InsertAttachment: %v", err)
	}

	// Read the record back; it should carry its one attachment.
	got, err := records.Get(ctx, user.ID, rec.ID)
	if err != nil {
		t.Fatalf("Get record: %v", err)
	}
	if len(got.Attachments) != 1 {
		t.Fatalf("attachments = %d, want 1", len(got.Attachments))
	}
	a := got.Attachments[0]
	if a.ContentType != "image/png" || a.Width == nil || *a.Width != 1200 {
		t.Errorf("attachment = %+v, want png 1200w", a)
	}

	// It lists under its occurred-on year, filtered by kind.
	kind := string(models.RecordContribution)
	list, err := records.List(ctx, user.ID, &year, &kind, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("list = %d, want 1", len(list))
	}
}
