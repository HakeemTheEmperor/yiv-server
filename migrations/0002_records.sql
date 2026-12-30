-- 0002_records — YIV v1 record side: jobs, open-source contributions, projects.
-- Authoritative source: yiv-hq/docs/data-model.md (v1 records); rationale:
-- decisions/0010 (model), 0011 (image storage). Editions (decisions/0013) need
-- no schema — they are service logic over the existing roadmaps table.

-- One unified journal table; kind-specific extras live in the details JSONB.
create table records (
    id              uuid        primary key default gen_random_uuid(),
    roadmap_id      uuid        not null references roadmaps(id) on delete cascade,
    kind            text        not null check (kind in ('job','contribution','project')),
    title           text        not null,
    description     text        not null default '',
    theme_id        smallint    references themes(id),                       -- optional tag/filter
    url             text,
    occurred_on     date        not null,                                    -- journal sort key
    ended_on        date,                                                    -- ranges only
    source          text        not null default 'manual' check (source in ('manual','github')),
    roadmap_item_id uuid        references roadmap_items(id) on delete set null,  -- "fulfils"
    details         jsonb       not null default '{}',
    created_at      timestamptz not null default now(),
    updated_at      timestamptz not null default now()
);
create index on records (roadmap_id, occurred_on desc);

-- v1.5 GitHub sync upserts idempotently on (repo, prNumber).
create unique index on records ((details->>'repo'), (details->>'prNumber'))
    where source = 'github' and kind = 'contribution';

create table attachments (
    id           uuid        primary key default gen_random_uuid(),
    record_id    uuid        not null references records(id) on delete cascade,
    storage_key  text        not null,          -- local path key OR S3/R2 object key
    content_type text        not null,
    byte_size    integer     not null,
    width        integer,
    height       integer,
    sort_order   integer     not null default 0,
    created_at   timestamptz not null default now()
);
create index on attachments (record_id, sort_order);
