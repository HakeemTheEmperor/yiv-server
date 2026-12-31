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

// TestWrappedThemeInheritanceAgainstPostgres exercises the one piece of the
// wrapped that only SQL can: a record with no theme of its own inherits the
// theme of the roadmap item it fulfils (coalesce(records.theme_id,
// item.theme_id), decisions/0021). It runs only against a disposable Postgres.
func TestWrappedThemeInheritanceAgainstPostgres(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DATABASE_URL to a disposable Postgres to run the integration test")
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
	records := NewRecordService(ps, editions, ps.DB(), nil)
	wrapped := NewWrappedService(ps, editions, ps.DB(), defaultThresholds())

	user, err := ps.EnsureUser(ctx, ps.DB(), time.Now().UnixNano(), "octocat", nil, nil)
	if err != nil {
		t.Fatalf("EnsureUser: %v", err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `delete from users where id = $1::uuid`, user.ID)
	})

	year := time.Now().Year()
	const craftThemeID = 1 // an item theme the record will inherit

	item, err := items.Create(ctx, user.ID, year, CreateItemInput{
		Title:         "Ship the parser",
		ThemeID:       craftThemeID,
		TargetQuarter: 1,
	})
	if err != nil {
		t.Fatalf("Create item: %v", err)
	}

	// A record that fulfils the item but carries no theme of its own.
	if _, err := records.Create(ctx, user.ID, CreateRecordInput{
		Kind:          models.RecordProject,
		Title:         "Parser v1",
		OccurredOn:    time.Date(year, time.February, 10, 0, 0, 0, 0, time.UTC),
		RoadmapItemID: &item.ID,
	}); err != nil {
		t.Fatalf("Create fulfilling record: %v", err)
	}

	dist, err := ps.ThemeDistribution(ctx, ps.DB(), user.ID, year)
	if err != nil {
		t.Fatalf("ThemeDistribution: %v", err)
	}
	if len(dist) != 1 {
		t.Fatalf("distribution buckets = %d, want 1", len(dist))
	}
	got := dist[0]
	if got.ThemeID == nil || *got.ThemeID != craftThemeID {
		t.Fatalf("inherited themeID = %v, want %d", got.ThemeID, craftThemeID)
	}
	if got.Count != 1 {
		t.Errorf("count = %d, want 1", got.Count)
	}

	// The computed wrapped sees the one record and the plan's one item.
	wr, err := wrapped.For(ctx, user.ID, year)
	if err != nil {
		t.Fatalf("Wrapped.For: %v", err)
	}
	if n := scene(t, wr, sceneHeadline).Data.(HeadlineData).Moments; n != 1 {
		t.Errorf("headline moments = %d, want 1", n)
	}
	if p := scene(t, wr, scenePlan).Data.(PlanData); p.Planned != 1 {
		t.Errorf("plan planned = %d, want 1", p.Planned)
	}
}
