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

## Running

```sh
cp .env.example .env   # then fill in DATABASE_URL and SESSION_SECRET
make run               # starts the API on $YIV_ADDR (default :8080)
curl localhost:8080/healthz   # -> ok
```

`make build` compiles to `bin/yiv`; `make tidy` syncs modules.

## Where things are decided

This repo follows `yiv-hq` — the source of truth for conventions, data model,
API contract, design, decisions (ADRs), and the build order. See `CLAUDE.md`.
