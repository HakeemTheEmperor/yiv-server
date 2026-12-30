package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/HakeemTheEmperor/yiv-server/internal/models"
)

// itemColumns is the full item select: item fields, the joined theme, and the
// owning roadmap's year. Kept in one place so every item read scans alike.
const itemColumns = `
	ri.id::text, ri.roadmap_id::text, ri.theme_id, ri.title, ri.description,
	ri.status, ri.target_quarter, ri.original_quarter, ri.target_date,
	ri.sort_order, ri.created_at, ri.updated_at,
	t.id, t.slug, t.name, t.sort_order,
	r.year`

const itemFrom = `
	from roadmap_items ri
	join themes t    on t.id = ri.theme_id
	join roadmaps r  on r.id = ri.roadmap_id`

// scanItem reads one row of itemColumns into a fully-populated Item (theme and
// roadmap year included; Updates are loaded separately).
func scanItem(row pgx.Row) (*models.Item, error) {
	var it models.Item
	var th models.Theme
	if err := row.Scan(
		&it.ID, &it.RoadmapID, &it.ThemeID, &it.Title, &it.Description,
		&it.Status, &it.TargetQuarter, &it.OriginalQuarter, &it.TargetDate,
		&it.SortOrder, &it.CreatedAt, &it.UpdatedAt,
		&th.ID, &th.Slug, &th.Name, &th.SortOrder,
		&it.RoadmapYear,
	); err != nil {
		return nil, err
	}
	it.Theme = &th
	return &it, nil
}

// --- users & roadmaps -------------------------------------------------------

// EnsureUser upserts a GitHub identity (by github_id) and returns it.
func (s *PostgresStore) EnsureUser(ctx context.Context, db DBTX, githubID int64, login string, name, avatarURL *string) (*models.User, error) {
	const q = `
		insert into users (github_id, github_login, name, avatar_url)
		values ($1, $2, $3, $4)
		on conflict (github_id) do update
			set github_login = excluded.github_login,
			    name         = excluded.name,
			    avatar_url   = excluded.avatar_url
		returning id::text, github_id, github_login, name, avatar_url, created_at`
	var u models.User
	if err := db.QueryRow(ctx, q, githubID, login, name, avatarURL).Scan(
		&u.ID, &u.GitHubID, &u.GitHubLogin, &u.Name, &u.AvatarURL, &u.CreatedAt,
	); err != nil {
		return nil, err
	}
	return &u, nil
}

// GetUser loads a user by id. Returns ErrNoRows if absent.
func (s *PostgresStore) GetUser(ctx context.Context, db DBTX, id string) (*models.User, error) {
	const q = `
		select id::text, github_id, github_login, name, avatar_url, created_at
		from users where id = $1::uuid`
	var u models.User
	if err := db.QueryRow(ctx, q, id).Scan(
		&u.ID, &u.GitHubID, &u.GitHubLogin, &u.Name, &u.AvatarURL, &u.CreatedAt,
	); err != nil {
		return nil, err
	}
	return &u, nil
}

// GetRoadmap returns the user's roadmap for year, or ErrNoRows if it does not
// exist (no creation). Used where a missing edition must be a 404.
func (s *PostgresStore) GetRoadmap(ctx context.Context, db DBTX, userID string, year int) (*models.Roadmap, error) {
	const q = `
		select id::text, user_id::text, year, created_at
		from roadmaps where user_id = $1::uuid and year = $2`
	var r models.Roadmap
	if err := db.QueryRow(ctx, q, userID, year).Scan(&r.ID, &r.UserID, &r.Year, &r.CreatedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

// GetOrCreateRoadmap returns the user's roadmap for year, creating it if absent
// (one per user per year).
func (s *PostgresStore) GetOrCreateRoadmap(ctx context.Context, db DBTX, userID string, year int) (*models.Roadmap, error) {
	const q = `
		insert into roadmaps (user_id, year)
		values ($1::uuid, $2)
		on conflict (user_id, year) do update set user_id = excluded.user_id
		returning id::text, user_id::text, year, created_at`
	var r models.Roadmap
	if err := db.QueryRow(ctx, q, userID, year).Scan(&r.ID, &r.UserID, &r.Year, &r.CreatedAt); err != nil {
		return nil, err
	}
	return &r, nil
}

// --- themes -----------------------------------------------------------------

// ListThemes returns the active themes in sort order.
func (s *PostgresStore) ListThemes(ctx context.Context, db DBTX) ([]models.Theme, error) {
	const q = `select id, slug, name, sort_order from themes where is_active order by sort_order, id`
	rows, err := db.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var themes []models.Theme
	for rows.Next() {
		var t models.Theme
		if err := rows.Scan(&t.ID, &t.Slug, &t.Name, &t.SortOrder); err != nil {
			return nil, err
		}
		themes = append(themes, t)
	}
	return themes, rows.Err()
}

// --- item reads -------------------------------------------------------------

// GetItem loads one item owned by userID, with its theme and timeline. A
// missing or not-owned item returns ErrNoRows (callers map that to not-found,
// so existence never leaks across users).
func (s *PostgresStore) GetItem(ctx context.Context, db DBTX, userID, id string) (*models.Item, error) {
	q := `select` + itemColumns + itemFrom + `
		where ri.id = $1::uuid and r.user_id = $2::uuid`
	it, err := scanItem(db.QueryRow(ctx, q, id, userID))
	if err != nil {
		return nil, err
	}
	updates, err := s.ListUpdates(ctx, db, it.ID)
	if err != nil {
		return nil, err
	}
	it.Updates = updates
	return it, nil
}

// ListItemsByQuarter loads the items of one quarter of a roadmap, in manual
// sort order, each with its theme and timeline. The roadmap is assumed already
// scoped to the session user by the caller.
func (s *PostgresStore) ListItemsByQuarter(ctx context.Context, db DBTX, roadmapID string, quarter int) ([]models.Item, error) {
	q := `select` + itemColumns + itemFrom + `
		where ri.roadmap_id = $1::uuid and ri.target_quarter = $2
		order by ri.sort_order, ri.created_at`
	rows, err := db.Query(ctx, q, roadmapID, quarter)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var items []models.Item
	var ids []string
	byID := map[string]*models.Item{}
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, *it)
		ids = append(ids, it.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range items {
		byID[items[i].ID] = &items[i]
	}

	// One round-trip for every quarter's updates, grouped back onto their item.
	if len(ids) > 0 {
		updates, err := s.listUpdatesForItems(ctx, db, ids)
		if err != nil {
			return nil, err
		}
		for _, u := range updates {
			if it := byID[u.ItemID]; it != nil {
				it.Updates = append(it.Updates, u)
			}
		}
	}
	return items, nil
}

// --- item writes ------------------------------------------------------------

// InsertItem creates an item, appending it to the end of its quarter's sort
// order, and returns the generated id and timestamps.
func (s *PostgresStore) InsertItem(ctx context.Context, db DBTX, it *models.Item) (*models.Item, error) {
	const q = `
		insert into roadmap_items
			(roadmap_id, theme_id, title, description, status,
			 target_quarter, original_quarter, target_date, sort_order)
		values ($1::uuid, $2, $3, $4, $5, $6, $7, $8,
			coalesce((select max(sort_order) + 1 from roadmap_items
			          where roadmap_id = $1::uuid and target_quarter = $6), 0))
		returning id::text, sort_order, created_at, updated_at`
	out := *it
	if err := db.QueryRow(ctx, q,
		it.RoadmapID, it.ThemeID, it.Title, it.Description, it.Status,
		it.TargetQuarter, it.OriginalQuarter, it.TargetDate,
	).Scan(&out.ID, &out.SortOrder, &out.CreatedAt, &out.UpdatedAt); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateItemFields applies a partial edit of title/description/theme. A nil
// argument leaves that column unchanged; updated_at always advances.
func (s *PostgresStore) UpdateItemFields(ctx context.Context, db DBTX, id string, title, description *string, themeID *int) error {
	const q = `
		update roadmap_items set
			title       = coalesce($2, title),
			description = coalesce($3, description),
			theme_id    = coalesce($4, theme_id),
			updated_at  = now()
		where id = $1::uuid`
	_, err := db.Exec(ctx, q, id, title, description, themeID)
	return err
}

// SetItemQuarterDate moves an item: sets target_quarter when newQuarter is
// non-nil, and sets target_date when setDate is true (date may be nil to clear
// it). original_quarter is never touched — the slip is target vs original.
func (s *PostgresStore) SetItemQuarterDate(ctx context.Context, db DBTX, id string, newQuarter *int, setDate bool, date *time.Time) error {
	const q = `
		update roadmap_items set
			target_quarter = coalesce($2, target_quarter),
			target_date    = case when $3 then $4 else target_date end,
			updated_at     = now()
		where id = $1::uuid`
	_, err := db.Exec(ctx, q, id, newQuarter, setDate, date)
	return err
}

// SetItemStatus sets an item's status.
func (s *PostgresStore) SetItemStatus(ctx context.Context, db DBTX, id string, status models.Status) error {
	const q = `update roadmap_items set status = $2, updated_at = now() where id = $1::uuid`
	_, err := db.Exec(ctx, q, id, status)
	return err
}

// DeleteItem removes an item owned by userID. Returns ErrNoRows if nothing
// matched (missing or not owned), so deletes never leak existence.
func (s *PostgresStore) DeleteItem(ctx context.Context, db DBTX, userID, id string) error {
	const q = `
		delete from roadmap_items ri
		using roadmaps r
		where ri.id = $1::uuid and ri.roadmap_id = r.id and r.user_id = $2::uuid`
	tag, err := db.Exec(ctx, q, id, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNoRows
	}
	return nil
}

// ReorderQuarter renumbers sort_order to match orderedIDs (0-based), scoped to
// one quarter of one roadmap. IDs outside that quarter are ignored; the caller
// validates the set first.
func (s *PostgresStore) ReorderQuarter(ctx context.Context, db DBTX, roadmapID string, quarter int, orderedIDs []string) error {
	const q = `
		update roadmap_items ri set
			sort_order = d.ord - 1,
			updated_at = now()
		from (select id, ord from unnest($1::uuid[]) with ordinality as u(id, ord)) d
		where ri.id = d.id and ri.roadmap_id = $2::uuid and ri.target_quarter = $3`
	_, err := db.Exec(ctx, q, orderedIDs, roadmapID, quarter)
	return err
}

// --- updates ----------------------------------------------------------------

// InsertUpdate appends a timeline entry (note or change row) and returns it
// with its generated id and timestamp.
func (s *PostgresStore) InsertUpdate(ctx context.Context, db DBTX, u *models.Update) (*models.Update, error) {
	const q = `
		insert into item_updates (item_id, kind, body, from_value, to_value)
		values ($1::uuid, $2, $3, $4, $5)
		returning id::text, created_at`
	out := *u
	if err := db.QueryRow(ctx, q, u.ItemID, u.Kind, u.Body, u.FromValue, u.ToValue).
		Scan(&out.ID, &out.CreatedAt); err != nil {
		return nil, err
	}
	return &out, nil
}

// ListUpdates returns one item's timeline, chronological (oldest first).
func (s *PostgresStore) ListUpdates(ctx context.Context, db DBTX, itemID string) ([]models.Update, error) {
	const q = `
		select id::text, item_id::text, kind, body, from_value, to_value, created_at
		from item_updates where item_id = $1::uuid order by created_at, id`
	rows, err := db.Query(ctx, q, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUpdates(rows)
}

// listUpdatesForItems loads the timelines of many items in one query, ordered
// so each item's entries stay chronological.
func (s *PostgresStore) listUpdatesForItems(ctx context.Context, db DBTX, itemIDs []string) ([]models.Update, error) {
	const q = `
		select id::text, item_id::text, kind, body, from_value, to_value, created_at
		from item_updates where item_id = any($1::uuid[]) order by item_id, created_at, id`
	rows, err := db.Query(ctx, q, itemIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanUpdates(rows)
}

// scanUpdates reads every row of the standard update select.
func scanUpdates(rows pgx.Rows) ([]models.Update, error) {
	var updates []models.Update
	for rows.Next() {
		var u models.Update
		if err := rows.Scan(&u.ID, &u.ItemID, &u.Kind, &u.Body, &u.FromValue, &u.ToValue, &u.CreatedAt); err != nil {
			return nil, err
		}
		updates = append(updates, u)
	}
	return updates, rows.Err()
}
