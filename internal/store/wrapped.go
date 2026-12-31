package store

import (
	"context"
)

// Read-only aggregate queries that feed the wrapped (v2, decisions/0021). Every
// query is scoped to one user + one edition year through the owning roadmap, and
// aggregates in SQL (count/group) rather than loading rows. There is no snapshot
// table — the wrapped is computed on read, every call (docs/wrapped-spec.md).

// ThemeCount is one bucket of the theme distribution: a theme and how many of the
// year's records fall under it. ThemeID/Slug/Name are nil for untagged records
// (no record theme and no fulfilled-item theme) — the service folds those into a
// hidden "other".
type ThemeCount struct {
	ThemeID *int
	Slug    *string
	Name    *string
	Count   int
}

// PlanAgg is the plan-vs-reality aggregate over one year's roadmap items. Slip
// counts and the net drift are scoped to the live plan (non-dropped), so a
// dropped item is not also counted as a slip.
type PlanAgg struct {
	Planned  int // status <> 'dropped'
	Done     int // status = 'done'
	Slipped  int // non-dropped, target_quarter > original_quarter
	PulledIn int // non-dropped, target_quarter < original_quarter
	NetDrift int // sum(target_quarter - original_quarter) over non-dropped
	Dropped  int // status = 'dropped'
}

// OSSAgg is the open-source-trail aggregate over the year's merged GitHub
// contributions. TopRepo is empty when there are none.
type OSSAgg struct {
	PRs     int
	Repos   int
	TopRepo string
}

// BuiltAgg is the what-you-built aggregate: how many project and job records the
// year holds. The chips (project themes / stacks) are loaded separately.
type BuiltAgg struct {
	Projects int
	Roles    int
}

// CountRecords returns how many records the user filed in year.
func (s *PostgresStore) CountRecords(ctx context.Context, db DBTX, userID string, year int) (int, error) {
	const q = `
		select count(*)
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where r.user_id = $1::uuid and r.year = $2`
	var n int
	if err := db.QueryRow(ctx, q, userID, year).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

// ThemeDistribution groups the year's records by theme, where a record's theme is
// its own theme_id or, failing that, the theme of the roadmap item it fulfils
// (decisions/0021). Untagged records come back as a single ThemeCount with a nil
// theme. Ordered most-frequent first.
func (s *PostgresStore) ThemeDistribution(ctx context.Context, db DBTX, userID string, year int) ([]ThemeCount, error) {
	const q = `
		select th.id, th.slug, th.name, count(*) as cnt
		from records re
		join roadmaps r             on r.id = re.roadmap_id
		left join roadmap_items it  on it.id = re.roadmap_item_id
		left join themes th         on th.id = coalesce(re.theme_id, it.theme_id)
		where r.user_id = $1::uuid and r.year = $2
		group by th.id, th.slug, th.name
		order by cnt desc, th.name`
	rows, err := db.Query(ctx, q, userID, year)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []ThemeCount
	for rows.Next() {
		var tc ThemeCount
		if err := rows.Scan(&tc.ThemeID, &tc.Slug, &tc.Name, &tc.Count); err != nil {
			return nil, err
		}
		out = append(out, tc)
	}
	return out, rows.Err()
}

// PlanStats returns the plan-vs-reality aggregate for the year's roadmap items.
func (s *PostgresStore) PlanStats(ctx context.Context, db DBTX, userID string, year int) (PlanAgg, error) {
	const q = `
		select
			count(*) filter (where ri.status <> 'dropped')                                                 as planned,
			count(*) filter (where ri.status = 'done')                                                     as done,
			count(*) filter (where ri.status <> 'dropped' and ri.target_quarter > ri.original_quarter)     as slipped,
			count(*) filter (where ri.status <> 'dropped' and ri.target_quarter < ri.original_quarter)     as pulled_in,
			coalesce(sum(ri.target_quarter - ri.original_quarter) filter (where ri.status <> 'dropped'), 0) as net_drift,
			count(*) filter (where ri.status = 'dropped')                                                  as dropped
		from roadmap_items ri
		join roadmaps r on r.id = ri.roadmap_id
		where r.user_id = $1::uuid and r.year = $2`
	var p PlanAgg
	if err := db.QueryRow(ctx, q, userID, year).Scan(
		&p.Planned, &p.Done, &p.Slipped, &p.PulledIn, &p.NetDrift, &p.Dropped,
	); err != nil {
		return PlanAgg{}, err
	}
	return p, nil
}

// OSSStats returns the merged-PR aggregate over the year's GitHub contributions
// (source rows carry details.repo / details.state — decisions/0017).
func (s *PostgresStore) OSSStats(ctx context.Context, db DBTX, userID string, year int) (OSSAgg, error) {
	const q = `
		select
			count(*)                                            as prs,
			count(distinct re.details->>'repo')                 as repos,
			mode() within group (order by re.details->>'repo')  as top_repo
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where r.user_id = $1::uuid and r.year = $2
		  and re.kind = 'contribution' and re.details->>'state' = 'merged'`
	var o OSSAgg
	var topRepo *string
	if err := db.QueryRow(ctx, q, userID, year).Scan(&o.PRs, &o.Repos, &topRepo); err != nil {
		return OSSAgg{}, err
	}
	if topRepo != nil {
		o.TopRepo = *topRepo
	}
	return o, nil
}

// BuiltStats returns how many project and job records the year holds.
func (s *PostgresStore) BuiltStats(ctx context.Context, db DBTX, userID string, year int) (BuiltAgg, error) {
	const q = `
		select
			count(*) filter (where re.kind = 'project') as projects,
			count(*) filter (where re.kind = 'job')     as roles
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where r.user_id = $1::uuid and r.year = $2`
	var b BuiltAgg
	if err := db.QueryRow(ctx, q, userID, year).Scan(&b.Projects, &b.Roles); err != nil {
		return BuiltAgg{}, err
	}
	return b, nil
}

// BuiltChips returns one (themeName, stack) pair per project record of the year,
// each nil when absent. The service dedupes them into the scene's chip list
// (decisions/0021).
func (s *PostgresStore) BuiltChips(ctx context.Context, db DBTX, userID string, year int) (themes []*string, stacks []*string, err error) {
	const q = `
		select th.name, re.details->>'stack'
		from records re
		join roadmaps r      on r.id = re.roadmap_id
		left join themes th  on th.id = re.theme_id
		where r.user_id = $1::uuid and r.year = $2 and re.kind = 'project'`
	rows, err := db.Query(ctx, q, userID, year)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name, stack *string
		if err := rows.Scan(&name, &stack); err != nil {
			return nil, nil, err
		}
		themes = append(themes, name)
		stacks = append(stacks, stack)
	}
	return themes, stacks, rows.Err()
}

// MonthHistogram returns a 12-element count of the year's records by calendar
// month (index 0 = January), for the rhythm scene.
func (s *PostgresStore) MonthHistogram(ctx context.Context, db DBTX, userID string, year int) ([12]int, error) {
	const q = `
		select extract(month from re.occurred_on)::int as m, count(*)
		from records re
		join roadmaps r on r.id = re.roadmap_id
		where r.user_id = $1::uuid and r.year = $2
		group by m`
	var months [12]int
	rows, err := db.Query(ctx, q, userID, year)
	if err != nil {
		return months, err
	}
	defer rows.Close()
	for rows.Next() {
		var m, cnt int
		if err := rows.Scan(&m, &cnt); err != nil {
			return months, err
		}
		if m >= 1 && m <= 12 {
			months[m-1] = cnt
		}
	}
	return months, rows.Err()
}
