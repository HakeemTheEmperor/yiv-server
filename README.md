# yiv-server

The Go HTTP API for **YIV**, a year-recorder (roadmap + records + year-end wrapped). v1 adds a chronological **journal** of records (jobs, open-source contributions, projects) with **image uploads** (local in dev, S3-compatible in prod).

## Stack

- Go 1.23+ · `net/http` (1.22 routing)
- Postgres via **pgx**, hand-written SQL (no ORM)
- GitHub OAuth + signed-cookie session
- Three layers, dependencies pointing inward: `web → service → store → models` (see `yiv-hq/decisions/0009`)

## Layout

```
cmd/yiv/          composition root (main)
internal/
  config/         env → Config
  models/         domain types + enums (p-101)
  store/          pgx data access, SQL only (p-101)
  service/        business rules + transactions (p-101+)
  auth/           GitHub OAuth + session (p-102)
  web/            router, middleware, handlers
```

## Running (from a clean clone)

Prerequisites: **Go 1.23+**, **Docker Desktop** (for local Postgres), and
`psql` on your `PATH` (only needed for `make seed`). On Windows, run these in
**Git Bash** (the commands below are POSIX shell).

```sh
cp .env.example .env            # then fill in the values below
make db                         # start local Postgres (Docker), wait for ready
make run                        # start the API on $YIV_ADDR (default :8080)

curl localhost:8080/healthz     # -> ok
```

`make run` applies the SQL migrations in `migrations/` on boot (idempotent), so
the first run creates the schema and seeds the 8 themes. `make dev` is a
shortcut for `make db` then `make run`.

Fill in `.env` (copied from `.env.example`):

- `DATABASE_URL` — already points at the Compose database; leave as-is for local
  dev.
- `SESSION_SECRET` — any long random string (signs the session cookie).
- `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET` — from a GitHub OAuth app
  (**Settings → Developer settings → OAuth Apps**). Set its **callback URL** to
  `http://localhost:8080/auth/github/callback` and its homepage to the app
  origin (`http://localhost:5173`). Needed to actually sign in.

### Sample data (optional)

```sh
make seed    # demo user + roadmap + journal records (with one image)
```

`make seed` copies `scripts/seed-assets/record-sample.jpg` into the local blob
store (`$BLOB_LOCAL_ROOT/records/seed-demo/…`) and then loads `scripts/seed.sql`
— a demo user, a roadmap for this year (with a slipped item), and a few journal
records, including an OSS contribution that fulfils the slipped item and shows
the seeded image. It assumes `STORAGE_BACKEND=local` (the default).

The demo user has no real GitHub identity, so this is for inspecting the API and
the views, not for signing in. See `scripts/seed.sql`.

### Other tasks

```sh
make build        # compile to ./bin/yiv
make tidy         # sync go.mod / go.sum
make db-down            # stop Postgres (keep data)
make db-down ARGS=-v    # stop Postgres and wipe the data volume
```

## Deploy

Deployed to **Render** (native Go build, free plan) at
`https://api-yiv.toluwalase.me`, with the SPA on Cloudflare Pages at
`https://yiv.toluwalase.me` — subdomains of one parent domain so the session
cookie is first-party across both (`decisions/0008`, `0023`). The blueprint is
`render.yaml`; the full operator walkthrough + runbook is
**`yiv-hq/docs/DEPLOY.md`**.

- **Build:** `make build` (or `go build -o bin/yiv ./cmd/yiv`) → a single static
  binary; `migrations/` is embedded, so no separate migration step is needed.
- **Run:** `./bin/yiv`, with the environment set. On Render the platform injects
  `$PORT` and the server binds it (falling back to `YIV_ADDR`).
- **Environment (production):**
  - `DATABASE_URL` — managed Postgres (use `sslmode=require`; Neon pooled).
  - `SESSION_SECRET` — long random secret.
  - **`TOKEN_ENC_KEY`** — base64 of a 32-byte AES-256 key (`openssl rand -base64
    32`) that encrypts stored GitHub OAuth tokens at rest (`decisions/0018`).
    **Required** — connect/sync fails without it. (Changing it makes every
    stored token undecryptable.)
  - `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET` — a **separate** production OAuth
    app whose callback is `https://<api-host>/auth/github/callback`.
  - `YIV_BASE_URL` — the public `https://` URL of the API (its `https://` prefix
    turns on `Secure` cookies).
  - `APP_ORIGIN` — the SPA's origin (for CORS), e.g. `https://yiv.toluwalase.me`.
  - `COOKIE_DOMAIN` — the shared parent domain, e.g. `.toluwalase.me`.
  - `PORT` (platform-injected) / `YIV_ADDR` — listen address; `PORT` wins.

### Object storage (production images, decisions/0011)

Uploads go **through the API** (validated, EXIF-stripped) to a blob store chosen
by `STORAGE_BACKEND`. Dev uses `local` (files under `BLOB_LOCAL_ROOT`); prod uses
`s3` — one driver for **AWS S3, Cloudflare R2, MinIO, and any S3-compatible
store**. Switching providers is config, not code:

- `STORAGE_BACKEND=s3`
- `S3_BUCKET`, `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` — required.
- `S3_REGION` **or** `S3_ENDPOINT` — one is required. Leave `S3_ENDPOINT` empty
  for **AWS S3** and set `S3_REGION` (e.g. `us-east-1`); for **Cloudflare R2**
  set `S3_ENDPOINT=https://<account-id>.r2.cloudflarestorage.com` (region may be
  `auto`); for **MinIO** set `S3_ENDPOINT` to the host and
  `S3_FORCE_PATH_STYLE=true`.
- `S3_PUBLIC_BASE` (optional) — serve objects from a public/CDN base instead of
  short-lived presigned URLs (e.g. an R2 public bucket or a CDN in front of S3).

Secrets live in the environment, never in the repo. `GET /api/attachments/{id}`
redirects to a presigned (or `S3_PUBLIC_BASE`) URL under `s3`, and streams the
bytes under `local`. Exercise the `s3` path with real credentials **outside CI**
(CI has no secrets).

## Where things are decided

This repo follows `yiv-hq` — the source of truth for conventions, data model,
API contract, design, decisions (ADRs), and the build order. See `CLAUDE.md`.
