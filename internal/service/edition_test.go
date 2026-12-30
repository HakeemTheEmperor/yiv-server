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

// at returns a clock pinned to noon UTC on the given date, for tests that need
// the edition state to land on a known side of the grace boundary.
func at(year int, month time.Month, day int) func() time.Time {
	return func() time.Time { return time.Date(year, month, day, 12, 0, 0, 0, time.UTC) }
}

// fakeEditionStore is an in-memory EditionStore: one roadmap per year, created
// on demand.
type fakeEditionStore struct {
	roadmaps map[int]*models.Roadmap
}

func (f *fakeEditionStore) ListEditions(_ context.Context, _ store.DBTX, _ string) ([]models.Roadmap, error) {
	var out []models.Roadmap
	for _, r := range f.roadmaps {
		out = append(out, *r)
	}
	return out, nil
}

func (f *fakeEditionStore) GetRoadmap(_ context.Context, _ store.DBTX, _ string, year int) (*models.Roadmap, error) {
	if r, ok := f.roadmaps[year]; ok {
		return r, nil
	}
	return nil, store.ErrNoRows
}

func (f *fakeEditionStore) GetOrCreateRoadmap(_ context.Context, _ store.DBTX, userID string, year int) (*models.Roadmap, error) {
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

// TestStateForBoundary checks the live/grace/sealed derivation across the Jan-1
// grace boundary.
func TestStateForBoundary(t *testing.T) {
	const cur = 2026
	june := time.Date(2026, time.June, 1, 0, 0, 0, 0, time.UTC)
	janEarly := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		year int
		now  time.Time
		want models.EditionState
	}{
		{"current year is live", 2026, june, models.EditionLive},
		{"future planning year is live", 2027, june, models.EditionLive},
		{"just-closed year in January is grace", 2025, janEarly, models.EditionGrace},
		{"closed year past grace is sealed", 2025, june, models.EditionSealed},
	}
	for _, c := range cases {
		if got := models.StateFor(c.year, cur, c.now); got != c.want {
			t.Errorf("%s: StateFor(%d, %d, %s) = %q, want %q", c.name, c.year, cur, c.now.Format("2006-01-02"), got, c.want)
		}
	}
}

// TestCreateWindow checks the creation window: the floor and ceiling are
// allowed, anything outside is a validation error.
func TestCreateWindow(t *testing.T) {
	svc := NewEditionService(&fakeEditionStore{}, nil)
	svc.now = at(2026, time.June, 1) // window 2024–2036

	for _, year := range []int{2024, 2026, 2036} {
		if _, err := svc.Create(context.Background(), "user-1", year); err != nil {
			t.Errorf("Create(%d) in window: unexpected error %v", year, err)
		}
	}
	for _, year := range []int{2023, 2037} {
		_, err := svc.Create(context.Background(), "user-1", year)
		if !errors.Is(err, ErrValidation) {
			t.Errorf("Create(%d) out of window: error = %v, want ErrValidation", year, err)
		}
	}
}

// TestCreateRejectsDuplicate checks that re-creating an existing edition is a
// conflict (the API maps this to 409).
func TestCreateRejectsDuplicate(t *testing.T) {
	svc := NewEditionService(&fakeEditionStore{}, nil)
	svc.now = at(2026, time.June, 1)

	if _, err := svc.Create(context.Background(), "user-1", 2026); err != nil {
		t.Fatalf("first Create: %v", err)
	}
	_, err := svc.Create(context.Background(), "user-1", 2026)
	if !errors.Is(err, ErrConflict) {
		t.Errorf("duplicate Create: error = %v, want ErrConflict", err)
	}
}

// TestMustBeMutable checks the seal guard: a sealed year blocks a plan write
// (ErrConflict), while live and grace years pass.
func TestMustBeMutable(t *testing.T) {
	svc := NewEditionService(&fakeEditionStore{}, nil)

	svc.now = at(2026, time.June, 1)
	if err := svc.MustBeMutable(2025); !errors.Is(err, ErrSealed) {
		t.Errorf("sealed year: error = %v, want ErrSealed", err)
	}
	if err := svc.MustBeMutable(2026); err != nil {
		t.Errorf("live year: unexpected error %v", err)
	}

	svc.now = at(2026, time.January, 15)
	if err := svc.MustBeMutable(2025); err != nil {
		t.Errorf("grace year: unexpected error %v", err)
	}
}
