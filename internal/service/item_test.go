package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// fakeItemStore is an in-memory ItemStore for unit tests — no database. It
// holds a single item and records every timeline entry written.
type fakeItemStore struct {
	item          *models.Item
	themes        []models.Theme
	recorded      []models.Update
	nextUpdateSeq int
	items         map[string]*models.Item // bulk tests (v1.6); keyed by id
}

func (f *fakeItemStore) WithTx(ctx context.Context, fn func(store.DBTX) error) error {
	return fn(nil) // fake methods ignore the querier
}

func (f *fakeItemStore) GetOrCreateRoadmap(_ context.Context, _ store.DBTX, userID string, year int) (*models.Roadmap, error) {
	return &models.Roadmap{ID: "rm-1", UserID: userID, Year: year}, nil
}

// EditionStore methods — so the fake can back the EditionService the ItemService
// now consults for the seal guard.
func (f *fakeItemStore) GetRoadmap(_ context.Context, _ store.DBTX, userID string, year int) (*models.Roadmap, error) {
	return &models.Roadmap{ID: "rm-1", UserID: userID, Year: year}, nil
}

func (f *fakeItemStore) ListEditions(_ context.Context, _ store.DBTX, _ string) ([]models.Roadmap, error) {
	return nil, nil
}

// liveEditions is an EditionService over the fake with the clock pinned to a
// year where 2026 is live, so item mutations aren't blocked by the seal guard.
func liveEditions(fake *fakeItemStore) *EditionService {
	eds := NewEditionService(fake, nil)
	eds.now = at(2026, time.June, 1)
	return eds
}

func (f *fakeItemStore) GetItem(_ context.Context, _ store.DBTX, _ , id string) (*models.Item, error) {
	if f.item == nil || f.item.ID != id {
		return nil, store.ErrNoRows
	}
	cp := *f.item
	cp.Updates = append([]models.Update(nil), f.item.Updates...)
	return &cp, nil
}

func (f *fakeItemStore) ListItemsByQuarter(_ context.Context, _ store.DBTX, _ string, quarter int) ([]models.Item, error) {
	if f.item != nil && f.item.TargetQuarter == quarter {
		return []models.Item{*f.item}, nil
	}
	return nil, nil
}

func (f *fakeItemStore) ListThemes(_ context.Context, _ store.DBTX) ([]models.Theme, error) {
	return f.themes, nil
}

func (f *fakeItemStore) InsertItem(_ context.Context, _ store.DBTX, it *models.Item) (*models.Item, error) {
	cp := *it
	cp.ID = "item-1"
	f.item = &cp
	return &cp, nil
}

func (f *fakeItemStore) UpdateItemFields(_ context.Context, _ store.DBTX, _ string, title, description *string, themeID *int) error {
	if title != nil {
		f.item.Title = *title
	}
	if description != nil {
		f.item.Description = *description
	}
	if themeID != nil {
		f.item.ThemeID = *themeID
	}
	return nil
}

func (f *fakeItemStore) SetItemQuarterDate(_ context.Context, _ store.DBTX, _ string, newQuarter *int, setDate bool, date *time.Time) error {
	if newQuarter != nil {
		f.item.TargetQuarter = *newQuarter
	}
	if setDate {
		f.item.TargetDate = date
	}
	return nil
}

func (f *fakeItemStore) SetItemStatus(_ context.Context, _ store.DBTX, _ string, status models.Status) error {
	f.item.Status = status
	return nil
}

func (f *fakeItemStore) InsertUpdate(_ context.Context, _ store.DBTX, u *models.Update) (*models.Update, error) {
	f.nextUpdateSeq++
	cp := *u
	cp.ID = "upd-" + string(rune('0'+f.nextUpdateSeq))
	cp.CreatedAt = time.Now()
	f.recorded = append(f.recorded, cp)
	if f.item != nil && f.item.ID == u.ItemID {
		f.item.Updates = append(f.item.Updates, cp)
	}
	return &cp, nil
}

func (f *fakeItemStore) ListUpdates(_ context.Context, _ store.DBTX, _ string) ([]models.Update, error) {
	return f.recorded, nil
}

func (f *fakeItemStore) ReorderQuarter(_ context.Context, _ store.DBTX, _ string, _ int, _ []string) error {
	return nil
}

func (f *fakeItemStore) DeleteItem(_ context.Context, _ store.DBTX, _, _ string) error {
	f.item = nil
	return nil
}

// --- bulk (v1.6) — operate on the items map ---------------------------------

func (f *fakeItemStore) ListItemRefs(_ context.Context, _ store.DBTX, _ string, ids []string) ([]store.BulkRef, error) {
	var refs []store.BulkRef
	for _, id := range ids {
		if it, ok := f.items[id]; ok {
			refs = append(refs, store.BulkRef{ID: id, Year: it.RoadmapYear})
		}
	}
	return refs, nil
}

func (f *fakeItemStore) ListItemIDsByFilter(_ context.Context, _ store.DBTX, _ string, year int, flt store.ItemBulkFilter) ([]string, error) {
	var ids []string
	for id, it := range f.items {
		if it.RoadmapYear != year {
			continue
		}
		if flt.Quarter != nil && it.TargetQuarter != *flt.Quarter {
			continue
		}
		if flt.ThemeID != nil && it.ThemeID != *flt.ThemeID {
			continue
		}
		if flt.Status != nil && string(it.Status) != *flt.Status {
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

func (f *fakeItemStore) DeleteItemsByIDs(_ context.Context, _ store.DBTX, _ string, ids []string) (int64, error) {
	var n int64
	for _, id := range ids {
		if _, ok := f.items[id]; ok {
			delete(f.items, id)
			n++
		}
	}
	return n, nil
}

func (f *fakeItemStore) SetItemsStatus(_ context.Context, _ store.DBTX, _ string, ids []string, status models.Status) error {
	for _, id := range ids {
		if it, ok := f.items[id]; ok {
			it.Status = status
		}
	}
	return nil
}

func (f *fakeItemStore) SetItemsTheme(_ context.Context, _ store.DBTX, _ string, ids []string, themeID int) error {
	for _, id := range ids {
		if it, ok := f.items[id]; ok {
			it.ThemeID = themeID
		}
	}
	return nil
}

// TestMoveRecordsSlipAndQuarterChange verifies that moving an item to a later
// quarter updates target_quarter (leaving original_quarter so the slip shows)
// and writes exactly one quarter_change timeline entry carrying the old and new
// quarters.
func TestMoveRecordsSlipAndQuarterChange(t *testing.T) {
	fake := &fakeItemStore{
		item: &models.Item{
			ID:              "item-1",
			RoadmapID:       "rm-1",
			ThemeID:         1,
			Title:           "Land a senior backend role",
			Status:          models.StatusInProgress,
			TargetQuarter:   1,
			OriginalQuarter: 1,
			RoadmapYear:     2026,
		},
		themes: []models.Theme{{ID: 1, Slug: "career", Name: "Career"}},
	}
	svc := NewItemService(fake, liveEditions(fake), nil)

	q3 := 3
	got, err := svc.Move(context.Background(), "user-1", "item-1", MoveInput{TargetQuarter: &q3})
	if err != nil {
		t.Fatalf("Move: %v", err)
	}

	if got.TargetQuarter != 3 {
		t.Errorf("targetQuarter = %d, want 3", got.TargetQuarter)
	}
	if got.OriginalQuarter != 1 {
		t.Errorf("originalQuarter = %d, want 1 (must not change on move)", got.OriginalQuarter)
	}
	if got.SlipDelta() != 2 || !got.Slipped() {
		t.Errorf("slipDelta = %d, slipped = %v; want 2, true", got.SlipDelta(), got.Slipped())
	}

	var changes []models.Update
	for _, u := range fake.recorded {
		if u.Kind == models.UpdateQuarterChange {
			changes = append(changes, u)
		}
	}
	if len(changes) != 1 {
		t.Fatalf("quarter_change rows = %d, want exactly 1", len(changes))
	}
	c := changes[0]
	if c.FromValue == nil || *c.FromValue != "1" || c.ToValue == nil || *c.ToValue != "3" {
		t.Errorf("quarter_change from/to = %v/%v, want 1/3", c.FromValue, c.ToValue)
	}
}

// TestMoveRejectsBadQuarter checks quarter validation surfaces as ErrValidation.
func TestMoveRejectsBadQuarter(t *testing.T) {
	fake := &fakeItemStore{item: &models.Item{ID: "item-1", TargetQuarter: 1, OriginalQuarter: 1, RoadmapYear: 2026}}
	svc := NewItemService(fake, liveEditions(fake), nil)

	bad := 9
	_, err := svc.Move(context.Background(), "user-1", "item-1", MoveInput{TargetQuarter: &bad})
	if err == nil {
		t.Fatal("expected a validation error for quarter 9")
	}
	if !errors.Is(err, ErrValidation) {
		t.Errorf("error %v is not an ErrValidation", err)
	}
}
