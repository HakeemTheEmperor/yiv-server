package store

import (
	"context"
	"strconv"

	"github.com/jackc/pgx/v5"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// BulkRef is a row id paired with its owning edition's year. The service reads
// these to apply the per-year seal rule to a bulk selection without a second
// round-trip (decisions/0020). Rows not owned by the user are never returned.
type BulkRef struct {
	ID   string
	Year int
}

// ItemBulkFilter narrows a "select all matching" item delete to one edition's
// quarter / theme / status. A nil field means "don't filter on it"; the year is
// passed separately (the viewed edition).
type ItemBulkFilter struct {
	Quarter *int
	ThemeID *int
	Status  *string
}

func scanBulkRefs(rows pgx.Rows) ([]BulkRef, error) {
	defer rows.Close()
	var refs []BulkRef
	for rows.Next() {
		var r BulkRef
		if err := rows.Scan(&r.ID, &r.Year); err != nil {
			return nil, err
		}
		refs = append(refs, r)
	}
	return refs, rows.Err()
}

func scanIDs(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// --- items ------------------------------------------------------------------

// ListItemRefs returns (id, year) for each of ids that belongs to userID.
// Missing or not-owned ids are simply absent, so the caller sees exactly the
// rows it may act on.
func (s *PostgresStore) ListItemRefs(ctx context.Context, db DBTX, userID string, ids []string) ([]BulkRef, error) {
	const q = `
		select ri.id::text, r.year
		from roadmap_items ri
		join roadmaps r on r.id = ri.roadmap_id
		where ri.id = any($1::uuid[]) and r.user_id = $2::uuid`
	rows, err := db.Query(ctx, q, ids, userID)
	if err != nil {
		return nil, err
	}
	return scanBulkRefs(rows)
}

// ListItemIDsByFilter returns the ids of a user's items in one year matching the
// filter — the "select all matching" set the frontend acts on as a whole.
func (s *PostgresStore) ListItemIDsByFilter(ctx context.Context, db DBTX, userID string, year int, f ItemBulkFilter) ([]string, error) {
	q := `
		select ri.id::text
		from roadmap_items ri
		join roadmaps r on r.id = ri.roadmap_id
		where r.user_id = $1::uuid and r.year = $2`
	args := []any{userID, year}
	if f.Quarter != nil {
		args = append(args, *f.Quarter)
		q += ` and ri.target_quarter = $` + strconv.Itoa(len(args))
	}
	if f.ThemeID != nil {
		args = append(args, *f.ThemeID)
		q += ` and ri.theme_id = $` + strconv.Itoa(len(args))
	}
	if f.Status != nil {
		args = append(args, *f.Status)
		q += ` and ri.status = $` + strconv.Itoa(len(args))
	}
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanIDs(rows)
}

// DeleteItemsByIDs deletes the given items owned by userID in one statement and
// returns how many rows went. Ids not owned by the user never match.
func (s *PostgresStore) DeleteItemsByIDs(ctx context.Context, db DBTX, userID string, ids []string) (int64, error) {
	const q = `
		delete from roadmap_items ri
		using roadmaps r
		where ri.id = any($1::uuid[]) and ri.roadmap_id = r.id and r.user_id = $2::uuid`
	tag, err := db.Exec(ctx, q, ids, userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// SetItemsStatus sets the status of many items owned by userID, advancing
// updated_at. Unlike the single SetStatus it writes no timeline entries — a
// bulk re-status is a cleanup, not a per-item change log (decisions/0020).
func (s *PostgresStore) SetItemsStatus(ctx context.Context, db DBTX, userID string, ids []string, status models.Status) error {
	const q = `
		update roadmap_items ri set status = $3, updated_at = now()
		from roadmaps r
		where ri.id = any($1::uuid[]) and ri.roadmap_id = r.id and r.user_id = $2::uuid`
	_, err := db.Exec(ctx, q, ids, userID, status)
	return err
}

// SetItemsTheme re-themes many items owned by userID, advancing updated_at.
func (s *PostgresStore) SetItemsTheme(ctx context.Context, db DBTX, userID string, ids []string, themeID int) error {
	const q = `
		update roadmap_items ri set theme_id = $3, updated_at = now()
		from roadmaps r
		where ri.id = any($1::uuid[]) and ri.roadmap_id = r.id and r.user_id = $2::uuid`
	_, err := db.Exec(ctx, q, ids, userID, themeID)
	return err
}

// --- records ----------------------------------------------------------------

// ListRecordRefs returns (id, year) for each of ids that belongs to userID.
func (s *PostgresStore) ListRecordRefs(ctx context.Context, db DBTX, userID string, ids []string) ([]BulkRef, error) {
	const q = `
		select re.id::text, r.year
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where re.id = any($1::uuid[]) and r.user_id = $2::uuid`
	rows, err := db.Query(ctx, q, ids, userID)
	if err != nil {
		return nil, err
	}
	return scanBulkRefs(rows)
}

// ListRecordIDsByFilter returns the ids of a user's records matching the filter
// (year/kind/theme/source) — the "select all matching" set for a bulk delete.
func (s *PostgresStore) ListRecordIDsByFilter(ctx context.Context, db DBTX, userID string, f RecordFilter) ([]string, error) {
	q := `
		select re.id::text
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where r.user_id = $1::uuid`
	args := []any{userID}
	if f.Year != nil {
		args = append(args, *f.Year)
		q += ` and r.year = $` + strconv.Itoa(len(args))
	}
	if f.Kind != nil {
		args = append(args, *f.Kind)
		q += ` and re.kind = $` + strconv.Itoa(len(args))
	}
	if f.ThemeID != nil {
		args = append(args, *f.ThemeID)
		q += ` and re.theme_id = $` + strconv.Itoa(len(args))
	}
	if f.Source != nil {
		args = append(args, *f.Source)
		q += ` and re.source = $` + strconv.Itoa(len(args))
	}
	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	return scanIDs(rows)
}

// ListAttachmentKeysForRecords returns the storage keys of every attachment on
// the given records, so the service can best-effort delete the blobs after the
// rows are gone (decisions/0020; same cleanup as a single-record delete).
func (s *PostgresStore) ListAttachmentKeysForRecords(ctx context.Context, db DBTX, recordIDs []string) ([]string, error) {
	const q = `select storage_key from attachments where record_id = any($1::uuid[])`
	rows, err := db.Query(ctx, q, recordIDs)
	if err != nil {
		return nil, err
	}
	return scanIDs(rows)
}

// DeleteRecordsByIDs deletes the given records owned by userID in one statement
// (their attachment rows cascade) and returns how many went.
func (s *PostgresStore) DeleteRecordsByIDs(ctx context.Context, db DBTX, userID string, ids []string) (int64, error) {
	const q = `
		delete from records re
		using roadmaps r
		where re.id = any($1::uuid[]) and re.roadmap_id = r.id and r.user_id = $2::uuid`
	tag, err := db.Exec(ctx, q, ids, userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// SetRecordsTheme re-themes many records owned by userID, advancing updated_at.
func (s *PostgresStore) SetRecordsTheme(ctx context.Context, db DBTX, userID string, ids []string, themeID int) error {
	const q = `
		update records re set theme_id = $3, updated_at = now()
		from roadmaps r
		where re.id = any($1::uuid[]) and re.roadmap_id = r.id and r.user_id = $2::uuid`
	_, err := db.Exec(ctx, q, ids, userID, themeID)
	return err
}
