package service

import (
	"context"
	"errors"
	"io"
	"sort"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// fakeBlobStore records the keys Delete was asked to remove, so a test can
// assert the best-effort blob cleanup ran. Put/Open/URL are unused here.
type fakeBlobStore struct {
	deleted []string
}

func (b *fakeBlobStore) Put(_ context.Context, _, _ string, _ []byte) error { return nil }
func (b *fakeBlobStore) Open(_ context.Context, _ string) (io.ReadCloser, error) {
	return nil, nil
}
func (b *fakeBlobStore) URL(_ context.Context, _ string) (string, error) { return "", nil }
func (b *fakeBlobStore) Delete(_ context.Context, key string) error {
	b.deleted = append(b.deleted, key)
	return nil
}

// bulkItemFixture builds an ItemService over a fake holding the given items,
// with the clock pinned mid-2026 (so 2024 is sealed, 2026 live).
func bulkItemFixture(items map[string]*models.Item) (*ItemService, *fakeItemStore) {
	fake := &fakeItemStore{
		themes: []models.Theme{{ID: 1, Slug: "career", Name: "Career"}, {ID: 2, Slug: "open-source", Name: "Open source"}},
		items:  items,
	}
	return NewItemService(fake, liveEditions(fake), nil), fake
}

func item(id string, year, quarter int, status models.Status) *models.Item {
	return &models.Item{ID: id, RoadmapYear: year, TargetQuarter: quarter, ThemeID: 1, Status: status}
}

// TestItemBulkDeleteSkipsSealed deletes a mixed selection: live rows go, the
// sealed-edition row is skipped and reported, and the batch does not fail.
func TestItemBulkDeleteSkipsSealed(t *testing.T) {
	svc, fake := bulkItemFixture(map[string]*models.Item{
		"live-1":   item("live-1", 2026, 1, models.StatusPlanned),
		"live-2":   item("live-2", 2026, 2, models.StatusDone),
		"sealed-1": item("sealed-1", 2024, 1, models.StatusPlanned),
	})

	res, err := svc.BulkDelete(context.Background(), "user-1", 2026,
		[]string{"live-1", "live-2", "sealed-1"}, nil)
	if err != nil {
		t.Fatalf("BulkDelete: %v", err)
	}
	if res.Done != 2 {
		t.Errorf("done = %d, want 2", res.Done)
	}
	if len(res.Skipped) != 1 || res.Skipped[0].ID != "sealed-1" || res.Skipped[0].Reason != reasonSealed {
		t.Errorf("skipped = %+v, want [{sealed-1 sealed}]", res.Skipped)
	}
	if _, ok := fake.items["sealed-1"]; !ok {
		t.Error("sealed row must survive a bulk delete")
	}
	if _, ok := fake.items["live-1"]; ok {
		t.Error("live-1 should have been deleted")
	}
}

// TestItemBulkDeleteByFilterMatchesFilter checks the delete-by-filter path acts
// on exactly the set the filter query returns.
func TestItemBulkDeleteByFilterMatchesFilter(t *testing.T) {
	svc, fake := bulkItemFixture(map[string]*models.Item{
		"q1-a": item("q1-a", 2026, 1, models.StatusPlanned),
		"q1-b": item("q1-b", 2026, 1, models.StatusPlanned),
		"q2-a": item("q2-a", 2026, 2, models.StatusPlanned),
	})
	q1 := 1

	res, err := svc.BulkDelete(context.Background(), "user-1", 2026, nil, &ItemBulkFilter{Quarter: &q1})
	if err != nil {
		t.Fatalf("BulkDelete by filter: %v", err)
	}
	if res.Done != 2 {
		t.Errorf("done = %d, want 2 (both Q1 items)", res.Done)
	}
	if _, ok := fake.items["q2-a"]; !ok {
		t.Error("the Q2 item must be untouched by a Q1 filter")
	}
	if _, ok := fake.items["q1-a"]; ok {
		t.Error("q1-a should have been deleted")
	}
}

// TestItemBulkDeleteRejectsIdsAndFilter rejects a selection that is both ids and
// a filter (or neither).
func TestItemBulkDeleteRejectsIdsAndFilter(t *testing.T) {
	svc, _ := bulkItemFixture(map[string]*models.Item{"a": item("a", 2026, 1, models.StatusPlanned)})
	q1 := 1

	if _, err := svc.BulkDelete(context.Background(), "user-1", 2026, []string{"a"}, &ItemBulkFilter{Quarter: &q1}); !errors.Is(err, ErrValidation) {
		t.Errorf("ids+filter: error = %v, want ErrValidation", err)
	}
	if _, err := svc.BulkDelete(context.Background(), "user-1", 2026, nil, nil); !errors.Is(err, ErrValidation) {
		t.Errorf("neither ids nor filter: error = %v, want ErrValidation", err)
	}
}

// TestItemBulkSetStatusAllOrNothing checks a sealed row and an unknown/not-owned
// id each reject the whole batch, changing nothing.
func TestItemBulkSetStatusAllOrNothing(t *testing.T) {
	ctx := context.Background()

	// A sealed row in the selection rejects with ErrSealed.
	svc, fake := bulkItemFixture(map[string]*models.Item{
		"live-1":   item("live-1", 2026, 1, models.StatusPlanned),
		"sealed-1": item("sealed-1", 2024, 1, models.StatusPlanned),
	})
	if _, err := svc.BulkSetStatus(ctx, "user-1", []string{"live-1", "sealed-1"}, models.StatusDone); !errors.Is(err, ErrSealed) {
		t.Errorf("sealed in selection: error = %v, want ErrSealed", err)
	}
	if fake.items["live-1"].Status != models.StatusPlanned {
		t.Error("all-or-nothing: live-1 must not change when the batch is rejected")
	}

	// An id that is not the user's rejects with ErrForbidden.
	svc2, _ := bulkItemFixture(map[string]*models.Item{"live-1": item("live-1", 2026, 1, models.StatusPlanned)})
	if _, err := svc2.BulkSetStatus(ctx, "user-1", []string{"live-1", "ghost"}, models.StatusDone); !errors.Is(err, ErrForbidden) {
		t.Errorf("not-owned id: error = %v, want ErrForbidden", err)
	}
}

// TestItemBulkSetStatusApplies applies a status to a valid live selection.
func TestItemBulkSetStatusApplies(t *testing.T) {
	svc, fake := bulkItemFixture(map[string]*models.Item{
		"a": item("a", 2026, 1, models.StatusPlanned),
		"b": item("b", 2026, 2, models.StatusInProgress),
	})
	res, err := svc.BulkSetStatus(context.Background(), "user-1", []string{"a", "b"}, models.StatusDone)
	if err != nil {
		t.Fatalf("BulkSetStatus: %v", err)
	}
	if res.Done != 2 {
		t.Errorf("done = %d, want 2", res.Done)
	}
	if fake.items["a"].Status != models.StatusDone || fake.items["b"].Status != models.StatusDone {
		t.Error("both items should be marked done")
	}
}

// bulkRecordFixture builds a RecordService over a fake with the given records
// and blob keys, clock pinned mid-2026, and the fake blob store returned so a
// test can assert blob cleanup.
func bulkRecordFixture(records map[string]*models.Record, keys map[string][]string) (*RecordService, *fakeRecordStore, *fakeBlobStore) {
	fake := &fakeRecordStore{
		themes:     []models.Theme{{ID: 1, Slug: "career", Name: "Career"}, {ID: 2, Slug: "open-source", Name: "Open source"}},
		records:    records,
		attachKeys: keys,
	}
	eds := NewEditionService(fake, nil)
	eds.now = at(2026, time.June, 1)
	blobs := &fakeBlobStore{}
	return NewRecordService(fake, eds, nil, blobs), fake, blobs
}

func record(id string, year int, source models.RecordSource) *models.Record {
	return &models.Record{ID: id, RoadmapYear: year, Source: source, Kind: models.RecordContribution,
		OccurredOn: date(year, time.March, 1)}
}

// TestRecordBulkDeleteCleansBlobsAndDeletesSynced deletes a manual and a synced
// record, leaves an unselected record, and best-effort removes the attachments'
// blobs.
func TestRecordBulkDeleteCleansBlobsAndDeletesSynced(t *testing.T) {
	svc, fake, blobs := bulkRecordFixture(
		map[string]*models.Record{
			"rec-a": record("rec-a", 2026, models.SourceGitHub),
			"rec-b": record("rec-b", 2026, models.SourceManual),
			"rec-c": record("rec-c", 2026, models.SourceManual),
		},
		map[string][]string{"rec-a": {"k1", "k2"}, "rec-b": {"k3"}},
	)

	res, err := svc.BulkDelete(context.Background(), "user-1", 2026, []string{"rec-a", "rec-b"}, nil)
	if err != nil {
		t.Fatalf("BulkDelete: %v", err)
	}
	if res.Done != 2 {
		t.Errorf("done = %d, want 2 (synced + manual both deletable)", res.Done)
	}
	if _, ok := fake.records["rec-c"]; !ok {
		t.Error("the unselected record must survive")
	}
	if _, ok := fake.records["rec-a"]; ok {
		t.Error("the synced record should have been deleted")
	}
	got := append([]string(nil), blobs.deleted...)
	sort.Strings(got)
	want := []string{"k1", "k2", "k3"}
	if len(got) != len(want) {
		t.Fatalf("deleted blobs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("deleted blobs = %v, want %v", got, want)
		}
	}
}

// TestRecordBulkDeleteSkipsSealed skips a sealed-edition record and reports it.
func TestRecordBulkDeleteSkipsSealed(t *testing.T) {
	svc, fake, _ := bulkRecordFixture(
		map[string]*models.Record{
			"live":   record("live", 2026, models.SourceManual),
			"sealed": record("sealed", 2024, models.SourceManual),
		}, nil)

	res, err := svc.BulkDelete(context.Background(), "user-1", 2026, []string{"live", "sealed"}, nil)
	if err != nil {
		t.Fatalf("BulkDelete: %v", err)
	}
	if res.Done != 1 || len(res.Skipped) != 1 || res.Skipped[0].ID != "sealed" {
		t.Errorf("result = %+v, want done 1 + skipped [sealed]", res)
	}
	if _, ok := fake.records["sealed"]; !ok {
		t.Error("sealed record must survive")
	}
}

// TestRecordBulkSetThemeAllOrNothing rejects the batch if any record is sealed,
// and applies when all are live.
func TestRecordBulkSetThemeAllOrNothing(t *testing.T) {
	ctx := context.Background()

	svc, fake, _ := bulkRecordFixture(map[string]*models.Record{
		"live":   record("live", 2026, models.SourceManual),
		"sealed": record("sealed", 2024, models.SourceManual),
	}, nil)
	if _, err := svc.BulkSetTheme(ctx, "user-1", []string{"live", "sealed"}, 2); !errors.Is(err, ErrSealed) {
		t.Errorf("sealed in selection: error = %v, want ErrSealed", err)
	}
	if fake.records["live"].ThemeID != nil {
		t.Error("all-or-nothing: live record theme must not change when rejected")
	}

	svc2, fake2, _ := bulkRecordFixture(map[string]*models.Record{
		"a": record("a", 2026, models.SourceManual),
		"b": record("b", 2026, models.SourceManual),
	}, nil)
	res, err := svc2.BulkSetTheme(ctx, "user-1", []string{"a", "b"}, 2)
	if err != nil {
		t.Fatalf("BulkSetTheme: %v", err)
	}
	if res.Done != 2 {
		t.Errorf("done = %d, want 2", res.Done)
	}
	if fake2.records["a"].ThemeID == nil || *fake2.records["a"].ThemeID != 2 {
		t.Error("record a should be re-themed to 2")
	}
}
