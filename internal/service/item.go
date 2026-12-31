package service

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// ItemStore is the slice of the store ItemService needs. *store.PostgresStore
// satisfies it; tests use an in-memory fake.
type ItemStore interface {
	WithTx(ctx context.Context, fn func(store.DBTX) error) error
	GetOrCreateRoadmap(ctx context.Context, db store.DBTX, userID string, year int) (*models.Roadmap, error)
	GetItem(ctx context.Context, db store.DBTX, userID, id string) (*models.Item, error)
	ListItemsByQuarter(ctx context.Context, db store.DBTX, roadmapID string, quarter int) ([]models.Item, error)
	ListThemes(ctx context.Context, db store.DBTX) ([]models.Theme, error)
	InsertItem(ctx context.Context, db store.DBTX, it *models.Item) (*models.Item, error)
	UpdateItemFields(ctx context.Context, db store.DBTX, id string, title, description *string, themeID *int) error
	SetItemQuarterDate(ctx context.Context, db store.DBTX, id string, newQuarter *int, setDate bool, date *time.Time) error
	SetItemStatus(ctx context.Context, db store.DBTX, id string, status models.Status) error
	InsertUpdate(ctx context.Context, db store.DBTX, u *models.Update) (*models.Update, error)
	ListUpdates(ctx context.Context, db store.DBTX, itemID string) ([]models.Update, error)
	ReorderQuarter(ctx context.Context, db store.DBTX, roadmapID string, quarter int, orderedIDs []string) error
	DeleteItem(ctx context.Context, db store.DBTX, userID, id string) error
	// Bulk (v1.6, decisions/0020).
	ListItemRefs(ctx context.Context, db store.DBTX, userID string, ids []string) ([]store.BulkRef, error)
	ListItemIDsByFilter(ctx context.Context, db store.DBTX, userID string, year int, f store.ItemBulkFilter) ([]string, error)
	DeleteItemsByIDs(ctx context.Context, db store.DBTX, userID string, ids []string) (int64, error)
	SetItemsStatus(ctx context.Context, db store.DBTX, userID string, ids []string, status models.Status) error
	SetItemsTheme(ctx context.Context, db store.DBTX, userID string, ids []string, themeID int) error
}

// ItemService owns item rules: validation, ownership, slip, and the
// transaction-composed moves/status/edit writes. Every mutation consults the
// edition service so a sealed year's plan is frozen (decisions/0013).
type ItemService struct {
	store    ItemStore
	editions *EditionService
	db       store.DBTX // non-transactional querier (the pool), for reads
}

// NewItemService wires the service to a store, the edition service (for the
// seal guard), and its pool querier.
func NewItemService(st ItemStore, editions *EditionService, db store.DBTX) *ItemService {
	return &ItemService{store: st, editions: editions, db: db}
}

// CreateItemInput is a new item's fields. OriginalQuarter is set to
// TargetQuarter by the service, never by the caller.
type CreateItemInput struct {
	Title         string
	Description   string
	ThemeID       int
	TargetQuarter int
	TargetDate    *time.Time
}

// EditItemInput is a partial edit; nil fields are left unchanged.
type EditItemInput struct {
	Title       *string
	Description *string
	ThemeID     *int
}

// MoveInput changes an item's quarter and/or date. SetDate distinguishes
// "clear the date" (SetDate true, TargetDate nil) from "leave it" (SetDate
// false). At least one of TargetQuarter / SetDate must be present.
type MoveInput struct {
	TargetQuarter *int
	SetDate       bool
	TargetDate    *time.Time
}

// Create validates and inserts a new item in the user's roadmap for year, then
// returns it fully loaded.
func (s *ItemService) Create(ctx context.Context, userID string, year int, in CreateItemInput) (*models.Item, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, validationf("title is required")
	}
	if err := validateQuarter(in.TargetQuarter); err != nil {
		return nil, err
	}
	if err := s.ensureThemeActive(ctx, in.ThemeID); err != nil {
		return nil, err
	}
	if in.TargetDate != nil {
		if err := validateDateInQuarter(*in.TargetDate, in.TargetQuarter, year); err != nil {
			return nil, err
		}
	}
	if err := s.editions.MustBeMutable(year); err != nil {
		return nil, err
	}

	rm, err := s.store.GetOrCreateRoadmap(ctx, s.db, userID, year)
	if err != nil {
		return nil, err
	}

	created, err := s.store.InsertItem(ctx, s.db, &models.Item{
		RoadmapID:       rm.ID,
		ThemeID:         in.ThemeID,
		Title:           title,
		Description:     in.Description,
		Status:          models.StatusPlanned,
		TargetQuarter:   in.TargetQuarter,
		OriginalQuarter: in.TargetQuarter,
		TargetDate:      in.TargetDate,
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, userID, created.ID)
}

// Edit applies a partial field edit and records an "edit" timeline entry, in
// one transaction.
func (s *ItemService) Edit(ctx context.Context, userID, id string, in EditItemInput) (*models.Item, error) {
	cur, err := s.load(ctx, userID, id)
	if err != nil {
		return nil, err // ownership check
	}
	if err := s.editions.MustBeMutable(cur.RoadmapYear); err != nil {
		return nil, err
	}
	if in.Title != nil && strings.TrimSpace(*in.Title) == "" {
		return nil, validationf("title cannot be empty")
	}
	if in.ThemeID != nil {
		if err := s.ensureThemeActive(ctx, *in.ThemeID); err != nil {
			return nil, err
		}
	}
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		in.Title = &trimmed
	}

	err = s.store.WithTx(ctx, func(tx store.DBTX) error {
		if err := s.store.UpdateItemFields(ctx, tx, id, in.Title, in.Description, in.ThemeID); err != nil {
			return err
		}
		_, err := s.store.InsertUpdate(ctx, tx, &models.Update{
			ItemID: id,
			Kind:   models.UpdateEdit,
			Body:   "edited fields",
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, userID, id)
}

// Move changes the quarter and/or date, writing a quarter_change and/or
// date_change timeline entry in the same transaction. original_quarter is
// untouched, so the slip (target vs original) updates accordingly.
func (s *ItemService) Move(ctx context.Context, userID, id string, in MoveInput) (*models.Item, error) {
	if in.TargetQuarter == nil && !in.SetDate {
		return nil, validationf("move needs a targetQuarter and/or targetDate")
	}
	cur, err := s.load(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if err := s.editions.MustBeMutable(cur.RoadmapYear); err != nil {
		return nil, err
	}

	newQuarter := cur.TargetQuarter
	if in.TargetQuarter != nil {
		if err := validateQuarter(*in.TargetQuarter); err != nil {
			return nil, err
		}
		newQuarter = *in.TargetQuarter
	}
	if in.SetDate && in.TargetDate != nil {
		if err := validateDateInQuarter(*in.TargetDate, newQuarter, cur.RoadmapYear); err != nil {
			return nil, err
		}
	}

	err = s.store.WithTx(ctx, func(tx store.DBTX) error {
		if err := s.store.SetItemQuarterDate(ctx, tx, id, in.TargetQuarter, in.SetDate, in.TargetDate); err != nil {
			return err
		}
		if in.TargetQuarter != nil && *in.TargetQuarter != cur.TargetQuarter {
			if err := s.insertChange(ctx, tx, id, models.UpdateQuarterChange,
				strconv.Itoa(cur.TargetQuarter), strconv.Itoa(*in.TargetQuarter)); err != nil {
				return err
			}
		}
		if in.SetDate {
			from := formatDate(cur.TargetDate)
			to := formatDate(in.TargetDate)
			if from != to {
				if err := s.insertChange(ctx, tx, id, models.UpdateDateChange, from, to); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, userID, id)
}

// SetStatus changes the status and records a status_change entry when it
// actually changed, in one transaction.
func (s *ItemService) SetStatus(ctx context.Context, userID, id string, status models.Status) (*models.Item, error) {
	if !status.Valid() {
		return nil, validationf("unknown status %q", string(status))
	}
	cur, err := s.load(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if err := s.editions.MustBeMutable(cur.RoadmapYear); err != nil {
		return nil, err
	}
	if cur.Status == status {
		return cur, nil // no-op, no timeline noise
	}

	err = s.store.WithTx(ctx, func(tx store.DBTX) error {
		if err := s.store.SetItemStatus(ctx, tx, id, status); err != nil {
			return err
		}
		return s.insertChange(ctx, tx, id, models.UpdateStatusChange, string(cur.Status), string(status))
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, userID, id)
}

// AddNote appends a dated note (marginalia) to an item's timeline.
func (s *ItemService) AddNote(ctx context.Context, userID, id, body string) (*models.Update, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil, validationf("note body is required")
	}
	cur, err := s.load(ctx, userID, id)
	if err != nil {
		return nil, err // ownership
	}
	if err := s.editions.MustBeMutable(cur.RoadmapYear); err != nil {
		return nil, err
	}
	return s.store.InsertUpdate(ctx, s.db, &models.Update{
		ItemID: id,
		Kind:   models.UpdateNote,
		Body:   body,
	})
}

// Updates returns an item's timeline (chronological), after an ownership check.
func (s *ItemService) Updates(ctx context.Context, userID, id string) ([]models.Update, error) {
	if _, err := s.load(ctx, userID, id); err != nil {
		return nil, err
	}
	return s.store.ListUpdates(ctx, s.db, id)
}

// Reorder renumbers one quarter's items to match orderedIDs. The ids must be
// exactly that quarter's current items — no adds or drops.
func (s *ItemService) Reorder(ctx context.Context, userID string, year, quarter int, orderedIDs []string) error {
	if err := validateQuarter(quarter); err != nil {
		return err
	}
	if err := s.editions.MustBeMutable(year); err != nil {
		return err
	}
	rm, err := s.store.GetOrCreateRoadmap(ctx, s.db, userID, year)
	if err != nil {
		return err
	}
	current, err := s.store.ListItemsByQuarter(ctx, s.db, rm.ID, quarter)
	if err != nil {
		return err
	}
	if err := sameIDSet(current, orderedIDs); err != nil {
		return err
	}
	return s.store.WithTx(ctx, func(tx store.DBTX) error {
		return s.store.ReorderQuarter(ctx, tx, rm.ID, quarter, orderedIDs)
	})
}

// Delete removes an item the user owns, unless its edition is sealed.
func (s *ItemService) Delete(ctx context.Context, userID, id string) error {
	cur, err := s.load(ctx, userID, id)
	if err != nil {
		return err
	}
	if err := s.editions.MustBeMutable(cur.RoadmapYear); err != nil {
		return err
	}
	return mapNotFound(s.store.DeleteItem(ctx, s.db, userID, id))
}

// load fetches an item scoped to the user, mapping not-found to ErrNotFound.
func (s *ItemService) load(ctx context.Context, userID, id string) (*models.Item, error) {
	it, err := s.store.GetItem(ctx, s.db, userID, id)
	if err != nil {
		return nil, mapNotFound(err)
	}
	return it, nil
}

// ensureThemeActive confirms themeID is one of the active themes.
func (s *ItemService) ensureThemeActive(ctx context.Context, themeID int) error {
	themes, err := s.store.ListThemes(ctx, s.db)
	if err != nil {
		return err
	}
	for _, t := range themes {
		if t.ID == themeID {
			return nil
		}
	}
	return validationf("themeId %d is not an active theme", themeID)
}

// insertChange writes a change-log entry with from/to values.
func (s *ItemService) insertChange(ctx context.Context, tx store.DBTX, id string, kind models.UpdateKind, from, to string) error {
	_, err := s.store.InsertUpdate(ctx, tx, &models.Update{
		ItemID:    id,
		Kind:      kind,
		FromValue: &from,
		ToValue:   &to,
	})
	return err
}

// formatDate renders a nullable date for a change row ("" when cleared/unset).
func formatDate(d *time.Time) string {
	if d == nil {
		return ""
	}
	return d.Format("2006-01-02")
}

// sameIDSet checks orderedIDs is a permutation of the current items' ids.
func sameIDSet(current []models.Item, orderedIDs []string) error {
	if len(current) != len(orderedIDs) {
		return validationf("orderedIds must list all %d items of the quarter (got %d)", len(current), len(orderedIDs))
	}
	want := make(map[string]bool, len(current))
	for _, it := range current {
		want[it.ID] = true
	}
	seen := make(map[string]bool, len(orderedIDs))
	for _, id := range orderedIDs {
		if !want[id] {
			return validationf("orderedIds contains %s, which is not in this quarter", id)
		}
		if seen[id] {
			return validationf("orderedIds contains a duplicate: %s", id)
		}
		seen[id] = true
	}
	return nil
}
