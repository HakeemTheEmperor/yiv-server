package service

import (
	"context"
	"errors"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// The creation window (decisions/0013): a user may open an edition for any year
// from currentYear−windowBack (backfill) to currentYear+windowFwd (planning).
// Viewing existing editions is uncapped; only creation is bounded.
const (
	windowBack = 2
	windowFwd  = 10
)

// EditionStore is the slice of the store EditionService needs.
type EditionStore interface {
	ListEditions(ctx context.Context, db store.DBTX, userID string) ([]models.Roadmap, error)
	GetRoadmap(ctx context.Context, db store.DBTX, userID string, year int) (*models.Roadmap, error)
	GetOrCreateRoadmap(ctx context.Context, db store.DBTX, userID string, year int) (*models.Roadmap, error)
}

// EditionService owns the year lifecycle: listing editions with their derived
// state, creating/resolving an edition within the window, and the mutability
// guard that freezes a sealed plan (decisions/0013). State is derived from the
// clock; now is injectable so tests can pin the boundary.
type EditionService struct {
	store EditionStore
	db    store.DBTX
	now   func() time.Time
}

// NewEditionService wires the service to a store and its pool querier.
func NewEditionService(st EditionStore, db store.DBTX) *EditionService {
	return &EditionService{store: st, db: db, now: time.Now}
}

// CurrentYear is the current calendar year per the service clock.
func (s *EditionService) CurrentYear() int { return s.now().Year() }

// Window returns the inclusive creation window [min, max] for the current year.
func (s *EditionService) Window() (min, max int) {
	cur := s.CurrentYear()
	return cur - windowBack, cur + windowFwd
}

// State returns a year's derived lifecycle state.
func (s *EditionService) State(year int) models.EditionState {
	return models.StateFor(year, s.CurrentYear(), s.now())
}

// validateWindow rejects a creation year outside currentYear−2 … +10.
func (s *EditionService) validateWindow(year int) error {
	cur := s.CurrentYear()
	if year < cur-windowBack || year > cur+windowFwd {
		return validationf("year %d is outside the creation window %d–%d", year, cur-windowBack, cur+windowFwd)
	}
	return nil
}

// List returns the user's editions, newest year first, each with its derived
// state.
func (s *EditionService) List(ctx context.Context, userID string) ([]models.Edition, error) {
	rms, err := s.store.ListEditions(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	editions := make([]models.Edition, 0, len(rms))
	for _, rm := range rms {
		editions = append(editions, models.Edition{
			ID:        rm.ID,
			Year:      rm.Year,
			CreatedAt: rm.CreatedAt,
			State:     s.State(rm.Year),
		})
	}
	return editions, nil
}

// Create opens a new edition for year, after window validation. A year that
// already has an edition is a conflict (the API returns 409).
func (s *EditionService) Create(ctx context.Context, userID string, year int) (*models.Edition, error) {
	if err := s.validateWindow(year); err != nil {
		return nil, err
	}
	if _, err := s.store.GetRoadmap(ctx, s.db, userID, year); err == nil {
		return nil, conflictf("the %d edition already exists", year)
	} else if !errors.Is(err, store.ErrNoRows) {
		return nil, err
	}
	rm, err := s.store.GetOrCreateRoadmap(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}
	return &models.Edition{ID: rm.ID, Year: rm.Year, CreatedAt: rm.CreatedAt, State: s.State(rm.Year)}, nil
}

// MustExist reports a missing edition as ErrNotFound — used by read endpoints
// that take an explicit ?year= (an edition the user never created is a 404,
// not an empty auto-created view).
func (s *EditionService) MustExist(ctx context.Context, userID string, year int) error {
	if _, err := s.store.GetRoadmap(ctx, s.db, userID, year); err != nil {
		return mapNotFound(err)
	}
	return nil
}

// ResolveForYear returns the user's roadmap for year, creating it if absent —
// but only within the creation window. This is the binding point for both
// opening an edition and filing a record under its occurred-on year.
func (s *EditionService) ResolveForYear(ctx context.Context, userID string, year int) (*models.Roadmap, error) {
	if err := s.validateWindow(year); err != nil {
		return nil, err
	}
	return s.store.GetOrCreateRoadmap(ctx, s.db, userID, year)
}

// MustBeMutable blocks a plan write to a sealed edition (returns ErrConflict).
// Record appends don't call this — new records stay allowed on a sealed year
// (decisions/0013); only record edits/deletes and all item writes consult it.
func (s *EditionService) MustBeMutable(year int) error {
	if s.State(year) == models.EditionSealed {
		return sealedf("the %d plan is sealed and can no longer be changed", year)
	}
	return nil
}
