# yiv-server

The Go HTTP API for **YIV**, a year-recorder (roadmap + records + year-end wrapped). v0 is the roadmap module.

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
make seed    # loads scripts/seed.sql: a demo user + a roadmap for this year
```

The demo user has no real GitHub identity, so this is for inspecting the API and
the roadmap view, not for signing in. See `scripts/seed.sql`.

### Other tasks

```sh
make build        # compile to ./bin/yiv
make tidy         # sync go.mod / go.sum
make db-down            # stop Postgres (keep data)
make db-down ARGS=-v    # stop Postgres and wipe the data volume
```

## Deploy

Target is TBD, but the shape (see `yiv-hq/decisions/0008`): the API runs as a
subdomain under the same parent domain as the SPA (e.g. `api.yiv.app` and
`app.yiv.app`) so the session cookie is first-party across both.

- **Build:** `make build` (or `go build -o bin/yiv ./cmd/yiv`) → a single static
  binary; `migrations/` is embedded, so no separate migration step is needed.
- **Run:** `./bin/yiv`, with the environment set.
- **Environment (production):**
  - `DATABASE_URL` — managed Postgres (use `sslmode=require`).
  - `SESSION_SECRET` — long random secret.
  - `GITHUB_CLIENT_ID` / `GITHUB_CLIENT_SECRET` — a **separate** production OAuth
    app whose callback is `https://<api-host>/auth/github/callback`.
  - `YIV_BASE_URL` — the public `https://` URL of the API (its `https://` prefix
    turns on `Secure` cookies).
  - `APP_ORIGIN` — the SPA's origin (for CORS), e.g. `https://app.yiv.app`.
  - `COOKIE_DOMAIN` — the shared parent domain, e.g. `.yiv.app`.
  - `YIV_ADDR` — listen address if not `:8080`.

## Where things are decided

This repo follows `yiv-hq` — the source of truth for conventions, data model,
API contract, design, decisions (ADRs), and the build order. See `CLAUDE.md`.
