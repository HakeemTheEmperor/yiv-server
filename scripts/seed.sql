-- Sample seed data for local development.
--
-- NOT a migration: this lives outside migrations/ on purpose, so it never runs
-- automatically. Apply it by hand against a migrated database, e.g.
--
--   psql "$DATABASE_URL" -f scripts/seed.sql
--   make seed            # same thing via the Makefile
--
-- It creates a demo user with a roadmap for the current year and a handful of
-- items across the quarters — including one slipped item (so the correction
-- mark shows) and a dated note. Re-running it is a no-op (idempotent).
--
-- The demo user has no real GitHub identity, so signing in with GitHub creates
-- a separate account; this data is for inspecting the API and the roadmap view,
-- and for integration checks.

do $$
declare
  v_user_id    uuid;
  v_roadmap_id uuid;
  v_year       smallint := extract(year from now())::smallint;
  v_item_slip  uuid;
begin
  -- Demo user (sentinel github_id, won't collide with a real OAuth login).
  insert into users (github_id, github_login, name)
  values (424242, 'demo', 'Demo User')
  on conflict (github_id) do update set github_login = excluded.github_login
  returning id into v_user_id;

  -- One roadmap for the current year.
  insert into roadmaps (user_id, year)
  values (v_user_id, v_year)
  on conflict (user_id, year) do nothing;

  select id into v_roadmap_id from roadmaps where user_id = v_user_id and year = v_year;

  -- Start clean so the item set is deterministic on every re-run.
  delete from roadmap_items where roadmap_id = v_roadmap_id;

  -- Q1 — one shipped, one still planned.
  insert into roadmap_items (roadmap_id, theme_id, title, description, status, target_quarter, original_quarter, sort_order)
  values
    (v_roadmap_id, 1, 'Land a new role',          'Offer signed and start date agreed.', 'done',        1, 1, 0),
    (v_roadmap_id, 5, 'Finish the Go course',     'All modules and the capstone.',        'in_progress', 1, 1, 1);

  -- Q2 — a side project, planned.
  insert into roadmap_items (roadmap_id, theme_id, title, description, status, target_quarter, original_quarter, sort_order)
  values
    (v_roadmap_id, 3, 'Ship YIV v0',              'Roadmap module, end to end.',          'in_progress', 2, 2, 0);

  -- Q3 — a slipped item: planned for Q1, now targeting Q3 (correction mark).
  insert into roadmap_items (roadmap_id, theme_id, title, description, status, target_quarter, original_quarter, sort_order)
  values
    (v_roadmap_id, 2, 'Contribute to an OSS repo', 'A merged, non-trivial pull request.', 'planned',     3, 1, 0)
  returning id into v_item_slip;

  -- Record the move in the timeline, the way the API does (quarter_change).
  insert into item_updates (item_id, kind, body, from_value, to_value)
  values (v_item_slip, 'quarter_change', 'Pushed back to make room for the job hunt.', '1', '3');

  -- Q4 — a stretch goal.
  insert into roadmap_items (roadmap_id, theme_id, title, description, status, target_quarter, original_quarter, sort_order)
  values
    (v_roadmap_id, 6, 'Run a half marathon',      'Train up from a 10k base.',            'planned',     4, 4, 0);

  raise notice 'Seeded roadmap % for % (year %).', v_roadmap_id, 'demo', v_year;
end $$;
