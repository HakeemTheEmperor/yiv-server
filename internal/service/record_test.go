package service

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeRecordStore is an in-memory RecordStore + EditionStore for unit tests —
// no database. It holds records by id, roadmaps by year, and an optional
// linked item.
type fakeRecordStore struct {
	records    map[string]*models.Record
	roadmaps   map[int]*models.Roadmap
	themes     []models.Theme
	item       *models.Item        // the one item GetItem will return (user-scoped)
	seq        int
	attachKeys map[string][]string // bulk tests (v1.6): record id -> blob keys
}

func (f *fakeRecordStore) InsertRecord(_ context.Context, _ store.DBTX, re *models.Record) (*models.Record, error) {
	if f.records == nil {
		f.records = map[string]*models.Record{}
	}
	f.seq++
	cp := *re
	cp.ID = "rec-" + strconv.Itoa(f.seq)
	cp.RoadmapYear = re.OccurredOn.Year()
	f.records[cp.ID] = &cp
	return &cp, nil
}

func (f *fakeRecordStore) GetRecord(_ context.Context, _ store.DBTX, _, id string) (*models.Record, error) {
	re, ok := f.records[id]
	if !ok {
		return nil, store.ErrNoRows
	}
	cp := *re
	return &cp, nil
}

func (f *fakeRecordStore) ListRecords(_ context.Context, _ store.DBTX, _ string, flt store.RecordFilter) ([]models.Record, error) {
	var out []models.Record
	for _, re := range f.records {
		if flt.Year != nil && re.OccurredOn.Year() != *flt.Year {
			continue
		}
		if flt.Kind != nil && string(re.Kind) != *flt.Kind {
			continue
		}
		if flt.ThemeID != nil && (re.ThemeID == nil || *re.ThemeID != *flt.ThemeID) {
			continue
		}
		out = append(out, *re)
	}
	return out, nil
}

func (f *fakeRecordStore) UpdateRecord(_ context.Context, _ store.DBTX, re *models.Record) error {
	cp := *re
	f.records[re.ID] = &cp
	return nil
}

func (f *fakeRecordStore) DeleteRecord(_ context.Context, _ store.DBTX, _, id string) error {
	if _, ok := f.records[id]; !ok {
		return store.ErrNoRows
	}
	delete(f.records, id)
	return nil
}

func (f *fakeRecordStore) ListThemes(_ context.Context, _ store.DBTX) ([]models.Theme, error) {
	return f.themes, nil
}

func (f *fakeRecordStore) GetItem(_ context.Context, _ store.DBTX, _, id string) (*models.Item, error) {
	if f.item == nil || f.item.ID != id {
		return nil, store.ErrNoRows
	}
	cp := *f.item
	return &cp, nil
}

func (f *fakeRecordStore) WithTx(ctx context.Context, fn func(store.DBTX) error) error {
	return fn(nil)
}

// --- bulk (v1.6) ------------------------------------------------------------

func (f *fakeRecordStore) ListRecordRefs(_ context.Context, _ store.DBTX, _ string, ids []string) ([]store.BulkRef, error) {
	var refs []store.BulkRef
	for _, id := range ids {
		if re, ok := f.records[id]; ok {
			refs = append(refs, store.BulkRef{ID: id, Year: re.RoadmapYear})
		}
	}
	return refs, nil
}

func (f *fakeRecordStore) ListRecordIDsByFilter(_ context.Context, _ store.DBTX, _ string, flt store.RecordFilter) ([]string, error) {
	var ids []string
	for id, re := range f.records {
		if flt.Year != nil && re.RoadmapYear != *flt.Year {
			continue
		}
		if flt.Kind != nil && string(re.Kind) != *flt.Kind {
			continue
		}
		if flt.ThemeID != nil && (re.ThemeID == nil || *re.ThemeID != *flt.ThemeID) {
			continue
		}
		if flt.Source != nil && string(re.Source) != *flt.Source {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (f *fakeRecordStore) ListAttachmentKeysForRecords(_ context.Context, _ store.DBTX, recordIDs []string) ([]string, error) {
	var keys []string
	for _, id := range recordIDs {
		keys = append(keys, f.attachKeys[id]...)
	}
	return keys, nil
}

func (f *fakeRecordStore) DeleteRecordsByIDs(_ context.Context, _ store.DBTX, _ string, ids []string) (int64, error) {
	var n int64
	for _, id := range ids {
		if _, ok := f.records[id]; ok {
			delete(f.records, id)
			n++
		}
	}
	return n, nil
}

func (f *fakeRecordStore) SetRecordsTheme(_ context.Context, _ store.DBTX, _ string, ids []string, themeID int) error {
	tid := themeID
	for _, id := range ids {
		if re, ok := f.records[id]; ok {
			re.ThemeID = &tid
		}
	}
	return nil
}

func (f *fakeRecordStore) ListEditions(_ context.Context, _ store.DBTX, _ string) ([]models.Roadmap, error) {
	var out []models.Roadmap
	for _, r := range f.roadmaps {
		out = append(out, *r)
	}
	return out, nil
}

func (f *fakeRecordStore) GetRoadmap(_ context.Context, _ store.DBTX, _ string, year int) (*models.Roadmap, error) {
	if r, ok := f.roadmaps[year]; ok {
		return r, nil
	}
	return nil, store.ErrNoRows
}

func (f *fakeRecordStore) GetOrCreateRoadmap(_ context.Context, _ store.DBTX, userID string, year int) (*models.Roadmap, error) {
	if f.roadmaps == nil {
		f.roadmaps = map[int]*models.Roadmap{}
	}
	if r, ok := f.roadmaps[year]; ok {
		return r, nil
	}
	r := &models.Roadmap{ID: "rm-" + strconv.Itoa(year), UserID: userID, Year: year}
	f.roadmaps[year] = r
	return r, nil
}

// newRecordSvc wires a RecordService over a fresh fake with the clock pinned to
// mid-2026 (so 2024 is sealed, 2025 sealed, 2026 live).
func newRecordSvc() (*RecordService, *fakeRecordStore) {
	fake := &fakeRecordStore{
		themes: []models.Theme{
			{ID: 1, Slug: "career", Name: "Career"},
			{ID: 2, Slug: "open-source", Name: "Open source"},
		},
	}
	eds := NewEditionService(fake, nil)
	eds.now = at(2026, time.June, 1)
	return NewRecordService(fake, eds, nil, nil), fake
}

func date(year int, month time.Month, day int) time.Time {
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

// TestCreateAndListByKind creates two records and lists one kind back.
func TestCreateAndListByKind(t *testing.T) {
	svc, _ := newRecordSvc()
	ctx := context.Background()

	if _, err := svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordJob, Title: "Senior backend engineer", OccurredOn: date(2026, time.March, 1),
	}); err != nil {
		t.Fatalf("Create job: %v", err)
	}
	if _, err := svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordProject, Title: "Shipped YIV", OccurredOn: date(2026, time.May, 1),
	}); err != nil {
		t.Fatalf("Create project: %v", err)
	}

	jobKind := string(models.RecordJob)
	got, err := svc.List(ctx, "user-1", nil, &jobKind, nil)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 1 || got[0].Kind != models.RecordJob {
		t.Fatalf("list by kind=job = %+v, want exactly the job record", got)
	}
}

// TestCreateLinksToItemSameYear links a record to a roadmap item of the same
// year, and rejects a link to an item from a different year.
func TestCreateLinksToItemSameYear(t *testing.T) {
	svc, fake := newRecordSvc()
	fake.item = &models.Item{ID: "item-1", RoadmapYear: 2026}
	ctx := context.Background()
	link := "item-1"

	rec, err := svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordContribution, Title: "Merged a PR",
		OccurredOn: date(2026, time.April, 1), RoadmapItemID: &link,
	})
	if err != nil {
		t.Fatalf("Create linked (same year): %v", err)
	}
	if rec.RoadmapItemID == nil || *rec.RoadmapItemID != "item-1" {
		t.Errorf("roadmapItemId = %v, want item-1", rec.RoadmapItemID)
	}

	_, err = svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordContribution, Title: "Dated the wrong year",
		OccurredOn: date(2025, time.April, 1), RoadmapItemID: &link,
	})
	if !errors.Is(err, ErrValidation) {
		t.Errorf("link across years: error = %v, want ErrValidation", err)
	}
}

// TestRecordBindsToOccurredYear checks a record dated in another year binds to
// that year's edition, not the current one.
func TestRecordBindsToOccurredYear(t *testing.T) {
	svc, fake := newRecordSvc()
	ctx := context.Background()

	rec, err := svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordJob, Title: "Backfilled last year", OccurredOn: date(2025, time.July, 1),
	})
	if err != nil {
		t.Fatalf("Create (backfill 2025): %v", err)
	}
	if rec.RoadmapID != "rm-2025" {
		t.Errorf("roadmapId = %q, want rm-2025 (bound to occurred-on year)", rec.RoadmapID)
	}
	if _, ok := fake.roadmaps[2025]; !ok {
		t.Error("the 2025 edition was not created for the backfilled record")
	}
}

// TestSealedAppendButNoEdit confirms a new record may be appended to a sealed
// edition, but editing an existing record there is blocked with ErrConflict.
func TestSealedAppendButNoEdit(t *testing.T) {
	svc, _ := newRecordSvc() // clock mid-2026 → 2024 is sealed
	ctx := context.Background()

	rec, err := svc.Create(ctx, "user-1", CreateRecordInput{
		Kind: models.RecordJob, Title: "Late entry for 2024", OccurredOn: date(2024, time.February, 1),
	})
	if err != nil {
		t.Fatalf("append to sealed edition should be allowed, got %v", err)
	}

	newTitle := "edited"
	_, err = svc.Edit(ctx, "user-1", rec.ID, EditRecordInput{Title: &newTitle})
	if !errors.Is(err, ErrSealed) {
		t.Errorf("edit on sealed edition: error = %v, want ErrSealed", err)
	}
}
