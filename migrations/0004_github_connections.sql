-- 0004_github_connections — per-user GitHub link for v1.5 sync.
-- Authoritative source: yiv-hq/docs/data-model.md; rationale: decisions/0017
-- (records-based, opt-in, manual per-edition sync) and 0018 (connection + token
-- storage). The OAuth token is encrypted app-side (AES-256-GCM, TOKEN_ENC_KEY,
-- nonce-prefixed) and stored as bytea; it never appears in SQL text or logs.

create table github_connections (
    user_id        uuid        primary key references users(id) on delete cascade,
    token_enc      bytea       not null,
    scopes         text        not null default '',
    github_login   text        not null,
    last_synced_at timestamptz,
    last_error     text,
    connected_at   timestamptz not null default now()
);
