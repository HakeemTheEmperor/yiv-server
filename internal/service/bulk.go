package service

import (
	"context"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
	"github.com/HakeemTheEmperor/yiv-server/internal/store"
)

// Bulk operations (v1.6, decisions/0020). Delete is partial success — it skips
// rows in a sealed edition and reports them; mutations (set-status, re-theme)
// are all-or-nothing — a sealed or not-owned row rejects the whole batch. A
// selection is a list of ids XOR a filter ("select all matching"), both scoped
// to the user and, for the filter, one edition (year).

// reasonSealed is the skip reason for a row whose edition is sealed.
const reasonSealed = "sealed"

// BulkResult is the outcome of a bulk op: the number of rows acted on, and the
// rows deliberately left alone with a reason (delete only; a mutation that would
// skip instead rejects the batch).
type BulkResult struct {
	Done    int
	Skipped []BulkSkip
}

// BulkSkip names a row a bulk delete did not touch and why.
type BulkSkip struct {
	ID     string
	Reason string
}

// ItemBulkFilter selects all of one edition's items matching the given quarter /
// theme / status (any subset). The year is passed alongside, not here.
type ItemBulkFilter struct {
	Quarter *int
	ThemeID *int
	Status  *string
}

// RecordBulkFilter selects all of one edition's records matching the given kind
// / theme / source (any subset).
type RecordBulkFilter struct {
	Kind    *string
	ThemeID *int
	Source  *string
}

// oneSelection rejects a bulk request that gives neither or both of an id list
// and a filter — a selection must be exactly one of the two.
func oneSelection(hasIDs, hasFilter bool) error {
	if hasIDs == hasFilter {
		return validationf("provide either ids or a filter, not both")
	}
	return nil
}

// --- items ------------------------------------------------------------------

// BulkDelete deletes the selected items the user owns, skipping (and reporting)
// any in a sealed edition. ids XOR filter; filter runs over year.
func (s *ItemService) BulkDelete(ctx context.Context, userID string, year int, ids []string, filter *ItemBulkFilter) (BulkResult, error) {
	if err := oneSelection(len(ids) > 0, filter != nil); err != nil {
		return BulkResult{}, err
	}

	var refs []store.BulkRef
	if filter != nil {
		fids, err := s.store.ListItemIDsByFilter(ctx, s.db, userID, year, store.ItemBulkFilter{
			Quarter: filter.Quarter, ThemeID: filter.ThemeID, Status: filter.Status,
		})
		if err != nil {
			return BulkResult{}, err
		}
		for _, id := range fids {
			refs = append(refs, store.BulkRef{ID: id, Year: year})
		}
	} else {
		var err error
		if refs, err = s.store.ListItemRefs(ctx, s.db, userID, ids); err != nil {
			return BulkResult{}, err
		}
	}

	deletable, skipped := s.splitBySeal(refs)
	done, err := s.deleteItemIDs(ctx, userID, deletable)
	if err != nil {
		return BulkResult{}, err
	}
	return BulkResult{Done: done, Skipped: skipped}, nil
}

// BulkSetStatus sets the status of the given items, all-or-nothing: the whole
// selection must be the user's and in a mutable edition, or it rejects.
func (s *ItemService) BulkSetStatus(ctx context.Context, userID string, ids []string, status models.Status) (BulkResult, error) {
	if !status.Valid() {
		return BulkResult{}, validationf("unknown status %q", string(status))
	}
	refs, err := s.requireOwnedMutableItems(ctx, userID, ids)
	if err != nil {
		return BulkResult{}, err
	}
	if err := s.store.WithTx(ctx, func(tx store.DBTX) error {
		return s.store.SetItemsStatus(ctx, tx, userID, ids, status)
	}); err != nil {
		return BulkResult{}, err
	}
	return BulkResult{Done: len(refs)}, nil
}

// BulkSetTheme re-themes the given items, all-or-nothing.
func (s *ItemService) BulkSetTheme(ctx context.Context, userID string, ids []string, themeID int) (BulkResult, error) {
	if err := s.ensureThemeActive(ctx, themeID); err != nil {
		return BulkResult{}, err
	}
	refs, err := s.requireOwnedMutableItems(ctx, userID, ids)
	if err != nil {
		return BulkResult{}, err
	}
	if err := s.store.WithTx(ctx, func(tx store.DBTX) error {
		return s.store.SetItemsTheme(ctx, tx, userID, ids, themeID)
	}); err != nil {
		return BulkResult{}, err
	}
	return BulkResult{Done: len(refs)}, nil
}

// requireOwnedMutableItems loads the refs for ids and enforces the mutation
// preconditions: every id must be the user's (else 403) and no row may be in a
// sealed edition (else 409 sealed).
func (s *ItemService) requireOwnedMutableItems(ctx context.Context, userID string, ids []string) ([]store.BulkRef, error) {
	if len(ids) == 0 {
		return nil, validationf("ids is required")
	}
	refs, err := s.store.ListItemRefs(ctx, s.db, userID, ids)
	if err != nil {
		return nil, err
	}
	if err := requireAllOwnedMutableSeal(ids, refs, "item", s.editions); err != nil {
		return nil, err
	}
	return refs, nil
}

// deleteItemIDs deletes ids in one transaction, returning the count. An empty
// set is a no-op.
func (s *ItemService) deleteItemIDs(ctx context.Context, userID string, ids []string) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var done int64
	err := s.store.WithTx(ctx, func(tx store.DBTX) error {
		n, e := s.store.DeleteItemsByIDs(ctx, tx, userID, ids)
		done = n
		return e
	})
	return int(done), err
}

// splitBySeal partitions refs into the ids in mutable editions (deletable) and
// the skips for rows in sealed editions.
func (s *ItemService) splitBySeal(refs []store.BulkRef) (deletable []string, skipped []BulkSkip) {
	for _, r := range refs {
		if s.editions.State(r.Year) == models.EditionSealed {
			skipped = append(skipped, BulkSkip{ID: r.ID, Reason: reasonSealed})
			continue
		}
		deletable = append(deletable, r.ID)
	}
	return deletable, skipped
}

// --- records ----------------------------------------------------------------

// BulkDelete deletes the selected records the user owns, skipping (and
// reporting) any in a sealed edition. It collects the attachments' storage keys
// first, deletes the rows in one transaction (attachment rows cascade), then
// best-effort deletes the blobs (decisions/0020). ids XOR filter.
func (s *RecordService) BulkDelete(ctx context.Context, userID string, year int, ids []string, filter *RecordBulkFilter) (BulkResult, error) {
	if err := oneSelection(len(ids) > 0, filter != nil); err != nil {
		return BulkResult{}, err
	}

	var refs []store.BulkRef
	if filter != nil {
		fids, err := s.store.ListRecordIDsByFilter(ctx, s.db, userID, store.RecordFilter{
			Year: &year, Kind: filter.Kind, ThemeID: filter.ThemeID, Source: filter.Source,
		})
		if err != nil {
			return BulkResult{}, err
		}
		for _, id := range fids {
			refs = append(refs, store.BulkRef{ID: id, Year: year})
		}
	} else {
		var err error
		if refs, err = s.store.ListRecordRefs(ctx, s.db, userID, ids); err != nil {
			return BulkResult{}, err
		}
	}

	var deletable []string
	var skipped []BulkSkip
	for _, r := range refs {
		if s.editions.State(r.Year) == models.EditionSealed {
			skipped = append(skipped, BulkSkip{ID: r.ID, Reason: reasonSealed})
			continue
		}
		deletable = append(deletable, r.ID)
	}
	if len(deletable) == 0 {
		return BulkResult{Done: 0, Skipped: skipped}, nil
	}

	// Collect blob keys before the rows (and their attachment rows) are gone.
	keys, err := s.store.ListAttachmentKeysForRecords(ctx, s.db, deletable)
	if err != nil {
		return BulkResult{}, err
	}
	var done int64
	if err := s.store.WithTx(ctx, func(tx store.DBTX) error {
		n, e := s.store.DeleteRecordsByIDs(ctx, tx, userID, deletable)
		done = n
		return e
	}); err != nil {
		return BulkResult{}, err
	}
	// Best-effort blob cleanup: a storage hiccup leaves an orphan file, never a
	// dangling row (the rows are already gone).
	if s.blobs != nil {
		for _, k := range keys {
			_ = s.blobs.Delete(ctx, k)
		}
	}
	return BulkResult{Done: int(done), Skipped: skipped}, nil
}

// BulkSetTheme re-themes the given records, all-or-nothing: the whole selection
// must be the user's and in a mutable edition, or it rejects.
func (s *RecordService) BulkSetTheme(ctx context.Context, userID string, ids []string, themeID int) (BulkResult, error) {
	if err := s.ensureThemeActive(ctx, themeID); err != nil {
		return BulkResult{}, err
	}
	if len(ids) == 0 {
		return BulkResult{}, validationf("ids is required")
	}
	refs, err := s.store.ListRecordRefs(ctx, s.db, userID, ids)
	if err != nil {
		return BulkResult{}, err
	}
	if err := requireAllOwnedMutableSeal(ids, refs, "record", s.editions); err != nil {
		return BulkResult{}, err
	}
	if err := s.store.WithTx(ctx, func(tx store.DBTX) error {
		return s.store.SetRecordsTheme(ctx, tx, userID, ids, themeID)
	}); err != nil {
		return BulkResult{}, err
	}
	return BulkResult{Done: len(refs)}, nil
}

// requireAllOwnedMutableSeal is the free-function form of the ownership + seal
// precondition, shared by the record mutations (which have no ItemService).
func requireAllOwnedMutableSeal(ids []string, refs []store.BulkRef, noun string, editions *EditionService) error {
	owned := make(map[string]int, len(refs))
	for _, r := range refs {
		owned[r.ID] = r.Year
	}
	for _, id := range ids {
		year, ok := owned[id]
		if !ok {
			return forbiddenf("%s %s is not yours or does not exist", noun, id)
		}
		if editions.State(year) == models.EditionSealed {
			return sealedf("the %d edition is sealed and can no longer be changed", year)
		}
	}
	return nil
}
