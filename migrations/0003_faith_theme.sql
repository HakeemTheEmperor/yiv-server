-- 0003_faith_theme — add Faith as a ninth theme. The themes table was built so
-- a new theme is a one-row insert (decisions/0004); rationale: decisions/0016.
-- Idempotent so a reapply against an already-seeded database is harmless.

insert into themes (id, slug, name, sort_order) values
  (9, 'faith', 'Faith', 9)
on conflict (id) do nothing;
