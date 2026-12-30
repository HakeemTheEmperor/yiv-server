# yiv-server

The Go HTTP API for YIV. The **source of truth** for how this repo is built is
the sibling `yiv-hq` repo — read it before making changes.

Start with:

1. `yiv-hq/skills/yiv-conventions/SKILL.md` — stack, data model, design rules.
2. `yiv-hq/build/BUILD-ORDER.md` and the `build/p-NNN.md` step files — the total
   build order. Drive it with the **next-task** skill; verify a phase with
   **end-phase**.
3. Reference as you build: `yiv-hq/docs/data-model.md` (schema + Go structs),
   `yiv-hq/docs/api-contract.md` (request/response shapes), and the ADRs in
   `yiv-hq/decisions/` — especially `0009` (three-layer backend architecture),
   `0005` (GitHub OAuth), and `0008` (deployment & auth topology).

## Architecture (decisions/0009)

Three layers, dependencies pointing inward: `web → service → store → models`.
`config` and `models` depend on nothing; `auth` leans on `store` + `config`;
`cmd/yiv/main` is the only place that wires them all together.

- **store** uses pgx with hand-written SQL (no ORM); methods take a `DBTX`
  querier and the transaction boundary lives in **service** via `WithTx`.
- **service** declares narrow `Store` interfaces (accept interfaces, return
  structs), enforces ownership, and wraps compound writes in one tx.
- **web** decodes JSON → calls service → maps models to camelCase DTOs; domain
  errors map to the `{ "error": { code, message } }` envelope.

Record significant choices as ADRs in `yiv-hq/decisions/` (append-only).
