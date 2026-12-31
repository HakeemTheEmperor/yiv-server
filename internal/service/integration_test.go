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

// TestRoundTripAgainstPostgres is an integration smoke test: user → roadmap →
// item → update, read back grouped by quarter. It runs only when
// TEST_DATABASE_URL points at a disposable Postgres; otherwise it skips.
func TestRoundTripAgainstPostgres(t *testing.T) {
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
	items := NewItemService(ps, editions, ps.DB())
	roadmaps := NewRoadmapService(ps, ps.DB())

	// A unique GitHub identity per run; cleaned up (cascades) at the end.
	ghID := time.Now().UnixNano()
	name, avatar := "Octo Cat", "https://example.test/a.png"
	user, err := ps.EnsureUser(ctx, ps.DB(), ghID, "octocat", &name, &avatar)
	if err != nil {
		t.Fatalf("EnsureUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `delete from users where id = $1::uuid`, user.ID)
	})

	// Create in Q1, add a note, then slip to Q2.
	created, err := items.Create(ctx, user.ID, 2026, CreateItemInput{
		Title:         "First merged open-source PR",
		Description:   "Land a real fix in a major project.",
		ThemeID:       2, // open-source
		TargetQuarter: 1,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Theme == nil || created.Theme.Slug != "open-source" {
		t.Fatalf("created item theme = %+v, want slug open-source", created.Theme)
	}

	if _, err := items.AddNote(ctx, user.ID, created.ID, "Merged upstream after two rounds."); err != nil {
		t.Fatalf("AddNote: %v", err)
	}
	q2 := 2
	if _, err := items.Move(ctx, user.ID, created.ID, MoveInput{TargetQuarter: &q2}); err != nil {
		t.Fatalf("Move: %v", err)
	}

	// Read the roadmap back, grouped by quarter.
	view, err := roadmaps.View(ctx, user.ID, 2026)
	if err != nil {
		t.Fatalf("View: %v", err)
	}
	if n := len(view.Quarters[0]); n != 0 {
		t.Errorf("Q1 has %d items, want 0 after the move", n)
	}
	if n := len(view.Quarters[1]); n != 1 {
		t.Fatalf("Q2 has %d items, want 1", n)
	}

	got := view.Quarters[1][0]
	if got.OriginalQuarter != 1 || got.TargetQuarter != 2 || got.SlipDelta() != 1 {
		t.Errorf("slip: original=%d target=%d delta=%d, want 1/2/1", got.OriginalQuarter, got.TargetQuarter, got.SlipDelta())
	}
	if got.Theme == nil || got.Theme.Slug != "open-source" {
		t.Errorf("theme = %+v, want open-source", got.Theme)
	}

	var notes, quarterChanges int
	for _, u := range got.Updates {
		switch u.Kind {
		case models.UpdateNote:
			notes++
		case models.UpdateQuarterChange:
			quarterChanges++
		}
	}
	if notes != 1 || quarterChanges != 1 {
		t.Errorf("timeline: notes=%d quarterChanges=%d, want 1/1 (total %d)", notes, quarterChanges, len(got.Updates))
	}

	// Themes vocabulary round-trips.
	themes, err := roadmaps.Themes(ctx)
	if err != nil {
		t.Fatalf("Themes: %v", err)
	}
	if len(themes) != 9 {
		t.Errorf("themes = %d, want 9", len(themes))
	}
}
