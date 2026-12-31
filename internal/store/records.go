package store

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// RecordFilter narrows a record listing. A nil field means "don't filter on
// it". Year filters via the owning roadmap's year.
type RecordFilter struct {
	Year    *int
	Kind    *string
	ThemeID *int
	Source  *string
}

// recordColumns is the full record select: record fields, the owning roadmap's
// year, and the optional joined theme (left join — theme is nullable, so its
// columns come back as pointers and build a Theme only when present).
const recordColumns = `
	re.id::text, re.roadmap_id::text, re.kind, re.title, re.description,
	re.theme_id, re.url, re.occurred_on, re.ended_on, re.source,
	re.roadmap_item_id::text, re.details, re.created_at, re.updated_at,
	r.year,
	t.id, t.slug, t.name, t.sort_order`

const recordFrom = `
	from records re
	join roadmaps r      on r.id = re.roadmap_id
	left join themes t   on t.id = re.theme_id`

// scanRecord reads one row of recordColumns into a fully-populated Record
// (details decoded, theme attached when set; attachments load separately).
func scanRecord(row pgx.Row) (*models.Record, error) {
	var re models.Record
	var detailsRaw []byte
	var thID, thSort *int
	var thSlug, thName *string
	if err := row.Scan(
		&re.ID, &re.RoadmapID, &re.Kind, &re.Title, &re.Description,
		&re.ThemeID, &re.URL, &re.OccurredOn, &re.EndedOn, &re.Source,
		&re.RoadmapItemID, &detailsRaw, &re.CreatedAt, &re.UpdatedAt,
		&re.RoadmapYear,
		&thID, &thSlug, &thName, &thSort,
	); err != nil {
		return nil, err
	}
	if len(detailsRaw) > 0 {
		if err := json.Unmarshal(detailsRaw, &re.Details); err != nil {
			return nil, err
		}
	}
	if thID != nil {
		re.Theme = &models.Theme{ID: *thID, Slug: *thSlug, Name: *thName, SortOrder: *thSort}
	}
	return &re, nil
}

// detailsJSON renders a details map as a JSON string for a ::jsonb param,
// defaulting an empty/nil map to "{}".
func detailsJSON(details map[string]any) (string, error) {
	if len(details) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(details)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// --- record writes ----------------------------------------------------------

// InsertRecord creates a record and returns it with its generated id and
// timestamps.
func (s *PostgresStore) InsertRecord(ctx context.Context, db DBTX, re *models.Record) (*models.Record, error) {
	dj, err := detailsJSON(re.Details)
	if err != nil {
		return nil, err
	}
	const q = `
		insert into records
			(roadmap_id, kind, title, description, theme_id, url,
			 occurred_on, ended_on, source, roadmap_item_id, details)
		values ($1::uuid, $2, $3, $4, $5, $6, $7, $8, $9, $10::uuid, $11::jsonb)
		returning id::text, created_at, updated_at`
	out := *re
	if err := db.QueryRow(ctx, q,
		re.RoadmapID, re.Kind, re.Title, re.Description, re.ThemeID, re.URL,
		re.OccurredOn, re.EndedOn, re.Source, re.RoadmapItemID, dj,
	).Scan(&out.ID, &out.CreatedAt, &out.UpdatedAt); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateRecord writes the editable fields of a record from the given model
// (a loaded-then-patched Record). updated_at always advances.
func (s *PostgresStore) UpdateRecord(ctx context.Context, db DBTX, re *models.Record) error {
	dj, err := detailsJSON(re.Details)
	if err != nil {
		return err
	}
	const q = `
		update records set
			kind            = $2,
			title           = $3,
			description     = $4,
			theme_id        = $5,
			url             = $6,
			occurred_on     = $7,
			ended_on        = $8,
			roadmap_item_id = $9::uuid,
			details         = $10::jsonb,
			updated_at      = now()
		where id = $1::uuid`
	_, err = db.Exec(ctx, q,
		re.ID, re.Kind, re.Title, re.Description, re.ThemeID, re.URL,
		re.OccurredOn, re.EndedOn, re.RoadmapItemID, dj,
	)
	return err
}

// DeleteRecord removes a record owned by userID. Returns ErrNoRows if nothing
// matched (missing or not owned), so deletes never leak existence.
func (s *PostgresStore) DeleteRecord(ctx context.Context, db DBTX, userID, id string) error {
	const q = `
		delete from records re
		using roadmaps r
		where re.id = $1::uuid and re.roadmap_id = r.id and r.user_id = $2::uuid`
	tag, err := db.Exec(ctx, q, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoRows
	}
	return nil
}

// GetContributionByPR finds a user's github-synced contribution for a given
// (repo, prNumber), or ErrNoRows if none. It is scoped to the user (through the
// owning roadmap) and to source='github', so a manually-entered row with the
// same repo/PR is never matched — that coexistence is intended (decisions/0017).
func (s *PostgresStore) GetContributionByPR(ctx context.Context, db DBTX, userID, repo string, prNumber int) (*models.Record, error) {
	q := `select` + recordColumns + recordFrom + `
		where r.user_id = $1::uuid
		  and re.source = 'github' and re.kind = 'contribution'
		  and re.details->>'repo' = $2 and re.details->>'prNumber' = $3`
	re, err := scanRecord(db.QueryRow(ctx, q, userID, repo, strconv.Itoa(prNumber)))
	if err != nil {
		return nil, err
	}
	atts, err := s.ListAttachments(ctx, db, re.ID)
	if err != nil {
		return nil, err
	}
	re.Attachments = atts
	return re, nil
}

// RefreshContribution rewrites only the GitHub-owned fields of a synced record
// (title, url, occurred_on, details) and advances updated_at. The user's own
// additions — description, theme, the fulfils link, attachments — are left
// untouched (decisions/0017). Only a source='github' row is affected.
func (s *PostgresStore) RefreshContribution(ctx context.Context, db DBTX, id, title string, url *string, occurredOn time.Time, details map[string]any) error {
	dj, err := detailsJSON(details)
	if err != nil {
		return err
	}
	const q = `
		update records set
			title       = $2,
			url         = $3,
			occurred_on = $4,
			details     = $5::jsonb,
			updated_at  = now()
		where id = $1::uuid and source = 'github'`
	_, err = db.Exec(ctx, q, id, title, url, occurredOn, dj)
	return err
}

// --- record reads -----------------------------------------------------------

// GetRecord loads one record owned by userID, with its theme and attachments.
// A missing or not-owned record returns ErrNoRows.
func (s *PostgresStore) GetRecord(ctx context.Context, db DBTX, userID, id string) (*models.Record, error) {
	q := `select` + recordColumns + recordFrom + `
		where re.id = $1::uuid and r.user_id = $2::uuid`
	re, err := scanRecord(db.QueryRow(ctx, q, id, userID))
	if err != nil {
		return nil, err
	}
	atts, err := s.ListAttachments(ctx, db, re.ID)
	if err != nil {
		return nil, err
	}
	re.Attachments = atts
	return re, nil
}

// ListRecords returns the user's records, newest occurrence first, applying the
// filter's year/kind/theme when set. Each record carries its theme and
// attachments.
func (s *PostgresStore) ListRecords(ctx context.Context, db DBTX, userID string, f RecordFilter) ([]models.Record, error) {
	q := `select` + recordColumns + recordFrom + `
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
	q += ` order by re.occurred_on desc, re.created_at desc, re.id`

	rows, err := db.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var records []models.Record
	var ids []string
	for rows.Next() {
		re, err := scanRecord(rows)
		if err != nil {
			return nil, err
		}
		records = append(records, *re)
		ids = append(ids, re.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// One round-trip for all attachments, grouped back onto their record.
	if len(ids) > 0 {
		atts, err := s.listAttachmentsForRecords(ctx, db, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[string]*models.Record, len(records))
		for i := range records {
			byID[records[i].ID] = &records[i]
		}
		for _, a := range atts {
			if re := byID[a.RecordID]; re != nil {
				re.Attachments = append(re.Attachments, a)
			}
		}
	}
	return records, nil
}

// --- attachments ------------------------------------------------------------

// InsertAttachment adds an image row to a record and returns it with its
// generated id and timestamp.
func (s *PostgresStore) InsertAttachment(ctx context.Context, db DBTX, a *models.Attachment) (*models.Attachment, error) {
	const q = `
		insert into attachments
			(record_id, storage_key, content_type, byte_size, width, height, sort_order)
		values ($1::uuid, $2, $3, $4, $5, $6,
			coalesce($7, (select count(*) from attachments where record_id = $1::uuid)))
		returning id::text, sort_order, created_at`
	out := *a
	var sortArg *int
	if a.SortOrder != 0 {
		sortArg = &a.SortOrder
	}
	if err := db.QueryRow(ctx, q,
		a.RecordID, a.StorageKey, a.ContentType, a.ByteSize, a.Width, a.Height, sortArg,
	).Scan(&out.ID, &out.SortOrder, &out.CreatedAt); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListAttachments returns one record's attachments in sort order.
func (s *PostgresStore) ListAttachments(ctx context.Context, db DBTX, recordID string) ([]models.Attachment, error) {
	const q = `
		select id::text, record_id::text, storage_key, content_type, byte_size,
		       width, height, sort_order, created_at
		from attachments where record_id = $1::uuid order by sort_order, created_at, id`
	rows, err := db.Query(ctx, q, recordID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAttachments(rows)
}

// GetAttachment loads one attachment owned by userID (joined through its
// record's roadmap). A missing or not-owned row returns ErrNoRows.
func (s *PostgresStore) GetAttachment(ctx context.Context, db DBTX, userID, id string) (*models.Attachment, error) {
	const q = `
		select a.id::text, a.record_id::text, a.storage_key, a.content_type, a.byte_size,
		       a.width, a.height, a.sort_order, a.created_at
		from attachments a
		join records re  on re.id = a.record_id
		join roadmaps r  on r.id = re.roadmap_id
		where a.id = $1::uuid and r.user_id = $2::uuid`
	var a models.Attachment
	if err := db.QueryRow(ctx, q, id, userID).Scan(
		&a.ID, &a.RecordID, &a.StorageKey, &a.ContentType, &a.ByteSize,
		&a.Width, &a.Height, &a.SortOrder, &a.CreatedAt,
	); err != nil {
		return nil, err
	}
	return &a, nil
}

// DeleteAttachment removes an attachment owned by userID. Returns ErrNoRows if
// nothing matched (missing or not owned). The caller deletes the blob.
func (s *PostgresStore) DeleteAttachment(ctx context.Context, db DBTX, userID, id string) error {
	const q = `
		delete from attachments a
		using records re, roadmaps r
		where a.id = $1::uuid and a.record_id = re.id
		  and re.roadmap_id = r.id and r.user_id = $2::uuid`
	tag, err := db.Exec(ctx, q, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoRows
	}
	return nil
}

// ReorderAttachments renumbers one record's attachments so their sort_order
// matches orderedIDs (0..n-1). The ids must be exactly that record's
// attachments; the service validates the set before calling.
func (s *PostgresStore) ReorderAttachments(ctx context.Context, db DBTX, recordID string, orderedIDs []string) error {
	const q = `
		update attachments a set
			sort_order = d.ord - 1
		from (select id, ord from unnest($1::uuid[]) with ordinality as u(id, ord)) d
		where a.id = d.id and a.record_id = $2::uuid`
	_, err := db.Exec(ctx, q, orderedIDs, recordID)
	return err
}

// listAttachmentsForRecords loads the attachments of many records in one query.
func (s *PostgresStore) listAttachmentsForRecords(ctx context.Context, db DBTX, recordIDs []string) ([]models.Attachment, error) {
	const q = `
		select id::text, record_id::text, storage_key, content_type, byte_size,
		       width, height, sort_order, created_at
		from attachments where record_id = any($1::uuid[]) order by record_id, sort_order, created_at, id`
	rows, err := db.Query(ctx, q, recordIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanAttachments(rows)
}

// scanAttachments reads every row of the standard attachment select.
func scanAttachments(rows pgx.Rows) ([]models.Attachment, error) {
	var atts []models.Attachment
	for rows.Next() {
		var a models.Attachment
		if err := rows.Scan(
			&a.ID, &a.RecordID, &a.StorageKey, &a.ContentType, &a.ByteSize,
			&a.Width, &a.Height, &a.SortOrder, &a.CreatedAt,
		); err != nil {
			return nil, err
		}
		atts = append(atts, a)
	}
	return atts, rows.Err()
}

// --- editions ---------------------------------------------------------------

// ListEditions returns every roadmap (edition) the user has, newest year first.
// Deriving each year's lifecycle state is the edition service's job.
func (s *PostgresStore) ListEditions(ctx context.Context, db DBTX, userID string) ([]models.Roadmap, error) {
	const q = `
		select id::text, user_id::text, year, created_at
		from roadmaps where user_id = $1::uuid order by year desc`
	rows, err := db.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var editions []models.Roadmap
	for rows.Next() {
		var r models.Roadmap
		if err := rows.Scan(&r.ID, &r.UserID, &r.Year, &r.CreatedAt); err != nil {
			return nil, err
		}
		editions = append(editions, r)
	}
	return editions, rows.Err()
}
