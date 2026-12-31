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
-- mark shows) and a dated note — plus a few journal records (a job, a project,
-- and an open-source contribution that fulfils the slipped item and carries one
-- image). Re-running it is a no-op (idempotent).
--
-- The image row points at a local blob at a fixed storage key; `make seed`
-- copies scripts/seed-assets/record-sample.jpg into $BLOB_LOCAL_ROOT at that
-- key first, so the journal shows the image on the `local` backend. (byte_size
-- and width/height below match that asset — keep them in step if you swap it.)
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
  v_rec_contrib uuid;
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

  -- Journal records (v1). Clear first so re-runs stay deterministic; deleting a
  -- record cascades its attachments.
  delete from records where roadmap_id = v_roadmap_id;

  -- A job early in the year.
  insert into records (roadmap_id, kind, title, description, theme_id, occurred_on, details)
  values (v_roadmap_id, 'job', 'Started as a Backend Engineer',
          'New role — mostly Go and Postgres.', 1, make_date(v_year, 1, 15),
          '{"company":"Northwind","role":"Backend Engineer"}');

  -- An open-source contribution that fulfils the slipped roadmap item, with an
  -- image attached.
  insert into records (roadmap_id, kind, title, description, theme_id, url,
                       occurred_on, roadmap_item_id, source, details)
  values (v_roadmap_id, 'contribution', 'Merged a fix into an OSS library',
          'A non-trivial pull request, reviewed and merged.', 2,
          'https://github.com/example/repo/pull/123', make_date(v_year, 3, 9),
          v_item_slip, 'manual', '{"repo":"example/repo","prNumber":123}')
  returning id into v_rec_contrib;

  -- The seeded image for that contribution (see the header note on the blob).
  insert into attachments (record_id, storage_key, content_type, byte_size, width, height, sort_order)
  values (v_rec_contrib, 'records/seed-demo/record-sample.jpg', 'image/jpeg', 5390, 480, 320, 0);

  -- A project shipped mid-year.
  insert into records (roadmap_id, kind, title, description, theme_id, url, occurred_on, details)
  values (v_roadmap_id, 'project', 'Shipped YIV v0',
          'The roadmap module, end to end.', 3, 'https://yiv.app',
          make_date(v_year, 6, 20), '{"stack":"Go \u00b7 React"}');

  raise notice 'Seeded roadmap % for % (year %) with records + 1 image.', v_roadmap_id, 'demo', v_year;
end $$;
