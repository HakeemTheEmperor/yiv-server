package service

import (
	"context"
	"strings"
	"time"

	"github.com/HakeemTheEmperor/yiv-server/internal/blob"
	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// RecordStore is the slice of the store RecordService needs. *store.PostgresStore
// satisfies it; tests use an in-memory fake.
type RecordStore interface {
	InsertRecord(ctx context.Context, db store.DBTX, re *models.Record) (*models.Record, error)
	GetRecord(ctx context.Context, db store.DBTX, userID, id string) (*models.Record, error)
	ListRecords(ctx context.Context, db store.DBTX, userID string, f store.RecordFilter) ([]models.Record, error)
	UpdateRecord(ctx context.Context, db store.DBTX, re *models.Record) error
	DeleteRecord(ctx context.Context, db store.DBTX, userID, id string) error
	ListThemes(ctx context.Context, db store.DBTX) ([]models.Theme, error)
	GetItem(ctx context.Context, db store.DBTX, userID, id string) (*models.Item, error)
	WithTx(ctx context.Context, fn func(store.DBTX) error) error
	// Bulk (v1.6, decisions/0020).
	ListRecordRefs(ctx context.Context, db store.DBTX, userID string, ids []string) ([]store.BulkRef, error)
	ListRecordIDsByFilter(ctx context.Context, db store.DBTX, userID string, f store.RecordFilter) ([]string, error)
	ListAttachmentKeysForRecords(ctx context.Context, db store.DBTX, recordIDs []string) ([]string, error)
	DeleteRecordsByIDs(ctx context.Context, db store.DBTX, userID string, ids []string) (int64, error)
	SetRecordsTheme(ctx context.Context, db store.DBTX, userID string, ids []string, themeID int) error
}

// RecordService owns record rules: validation, ownership, the occurred-on
// edition binding, and sealing (via the edition service — edits/deletes are
// blocked on a sealed year, but a new record may still be appended).
type RecordService struct {
	store    RecordStore
	editions *EditionService
	db       store.DBTX
	blobs    blob.Store // best-effort image cleanup on delete; may be nil in tests
}

// NewRecordService wires the service to a store, the edition service, the pool
// querier, and the blob backend (for cleaning up image blobs when records are
// deleted in bulk). blobs may be nil, in which case blob cleanup is skipped.
func NewRecordService(st RecordStore, editions *EditionService, db store.DBTX, blobs blob.Store) *RecordService {
	return &RecordService{store: st, editions: editions, db: db, blobs: blobs}
}

// CreateRecordInput is a new record's fields. Source is always manual here;
// GitHub sync (v1.5) writes its own rows. The record binds to the edition of
// OccurredOn's year, not any currently-viewed year.
type CreateRecordInput struct {
	Kind          models.RecordKind
	Title         string
	Description   string
	ThemeID       *int
	URL           *string
	OccurredOn    time.Time
	EndedOn       *time.Time
	RoadmapItemID *string
	Details       map[string]any
}

// EditRecordInput is a partial edit; nil fields are left unchanged. Details,
// when non-nil, replaces the stored map.
type EditRecordInput struct {
	Title       *string
	Description *string
	ThemeID     *int
	URL         *string
	EndedOn     *time.Time
	Details     map[string]any
}

// Create validates and files a new record under the edition of its occurred-on
// year (created within the window if absent), then returns it fully loaded.
// Appending is allowed even when that edition is sealed (decisions/0013).
func (s *RecordService) Create(ctx context.Context, userID string, in CreateRecordInput) (*models.Record, error) {
	if !in.Kind.Valid() {
		return nil, validationf("unknown record kind %q", string(in.Kind))
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, validationf("title is required")
	}
	if in.OccurredOn.IsZero() {
		return nil, validationf("occurredOn is required")
	}
	if in.EndedOn != nil && in.EndedOn.Before(in.OccurredOn) {
		return nil, validationf("endedOn cannot be before occurredOn")
	}
	if in.ThemeID != nil {
		if err := s.ensureThemeActive(ctx, *in.ThemeID); err != nil {
			return nil, err
		}
	}

	year := in.OccurredOn.Year()

	// A linked item must belong to the same user and the same year.
	if in.RoadmapItemID != nil {
		item, err := s.store.GetItem(ctx, s.db, userID, *in.RoadmapItemID)
		if err != nil {
			return nil, mapNotFound(err)
		}
		if item.RoadmapYear != year {
			return nil, validationf("linked item is in %d, but the record is dated %d", item.RoadmapYear, year)
		}
	}

	rm, err := s.editions.ResolveForYear(ctx, userID, year)
	if err != nil {
		return nil, err
	}

	created, err := s.store.InsertRecord(ctx, s.db, &models.Record{
		RoadmapID:     rm.ID,
		Kind:          in.Kind,
		Title:         title,
		Description:   in.Description,
		ThemeID:       in.ThemeID,
		URL:           in.URL,
		OccurredOn:    in.OccurredOn,
		EndedOn:       in.EndedOn,
		Source:        models.SourceManual,
		RoadmapItemID: in.RoadmapItemID,
		Details:       in.Details,
	})
	if err != nil {
		return nil, err
	}
	return s.load(ctx, userID, created.ID)
}

// List returns the user's records (newest first), optionally filtered by year,
// kind, and theme.
func (s *RecordService) List(ctx context.Context, userID string, year *int, kind *string, themeID *int) ([]models.Record, error) {
	if kind != nil {
		if !models.RecordKind(*kind).Valid() {
			return nil, validationf("unknown record kind %q", *kind)
		}
	}
	return s.store.ListRecords(ctx, s.db, userID, store.RecordFilter{Year: year, Kind: kind, ThemeID: themeID})
}

// Get loads one record the user owns.
func (s *RecordService) Get(ctx context.Context, userID, id string) (*models.Record, error) {
	return s.load(ctx, userID, id)
}

// Edit applies a partial field edit to a record the user owns. The record's
// edition must not be sealed.
func (s *RecordService) Edit(ctx context.Context, userID, id string, in EditRecordInput) (*models.Record, error) {
	rec, err := s.load(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	if err := s.editions.MustBeMutable(rec.OccurredOn.Year()); err != nil {
		return nil, err
	}

	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return nil, validationf("title cannot be empty")
		}
		rec.Title = title
	}
	if in.Description != nil {
		rec.Description = *in.Description
	}
	if in.ThemeID != nil {
		if err := s.ensureThemeActive(ctx, *in.ThemeID); err != nil {
			return nil, err
		}
		rec.ThemeID = in.ThemeID
	}
	if in.URL != nil {
		rec.URL = in.URL
	}
	if in.EndedOn != nil {
		if in.EndedOn.Before(rec.OccurredOn) {
			return nil, validationf("endedOn cannot be before occurredOn")
		}
		rec.EndedOn = in.EndedOn
	}
	if in.Details != nil {
		rec.Details = in.Details
	}

	if err := s.store.UpdateRecord(ctx, s.db, rec); err != nil {
		return nil, err
	}
	return s.load(ctx, userID, id)
}

// Delete removes a record the user owns, unless its edition is sealed.
func (s *RecordService) Delete(ctx context.Context, userID, id string) error {
	rec, err := s.load(ctx, userID, id)
	if err != nil {
		return err
	}
	if err := s.editions.MustBeMutable(rec.OccurredOn.Year()); err != nil {
		return err
	}
	return mapNotFound(s.store.DeleteRecord(ctx, s.db, userID, id))
}

// load fetches a record scoped to the user, mapping not-found to ErrNotFound.
func (s *RecordService) load(ctx context.Context, userID, id string) (*models.Record, error) {
	re, err := s.store.GetRecord(ctx, s.db, userID, id)
	if err != nil {
		return nil, mapNotFound(err)
	}
	return re, nil
}

// ensureThemeActive confirms themeID is one of the active themes.
func (s *RecordService) ensureThemeActive(ctx context.Context, themeID int) error {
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
