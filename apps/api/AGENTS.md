# AGENTS.md — api

The root `AGENTS.md` applies in full. This file adds only what is specific to this app.

## Role

- The Go backend: the HTTP API under `/api/v1`, server-sent events and jobs (later), and the host of
  the built web app (Option B) from `WEB_DIR` with an SPA fallback. `/api/*` is never answered by
  the web app: unknown API routes get the `NOT_FOUND` envelope.
- Architecture: **Layered, CQRS off**; entry layer: `controllers`. Layout per the runner's
  `stacks/go.md`: `cmd/api` (composition root), `internal/controllers`, `internal/services`,
  `internal/framework` (config, logging, httpx, database, jobs). No `repositories` layer: services
  will use the `sqlc`-generated queries directly.
- Stack: `net/http` + `chi`, `pgx` + `sqlc`, `goose` (embedded SQL migrations), `log/slog` (JSON on
  stdout), `River` (PostgreSQL-backed jobs; insert-only client until the first job).
- Every response carries the plan section 11 headers (`internal/framework/httpx/security_headers.go`);
  API responses add `Cache-Control: no-store`.

## Configuration

Read once in `internal/framework/config`. Secrets go through `SecretProvider`
(`CONFIG_SECRET_PROVIDER`, default `env`).

| Variable | Required | Meaning |
|---|---|---|
| `APP_SECRET` | yes, ≥ 32 chars | Cookie signing and settings encryption. The API refuses to start without it and never generates one |
| `DATABASE_URL` | yes | PostgreSQL URL |
| `DB_SCHEMA` | no (`zara`) | Schema holding every table, River's included |
| `PORT` | no (`8080`) | Listen port inside the container |
| `WEB_DIR` | no (`/app/web`) | Folder of the built web app |
| `LOG_LEVEL` | no (`info`) | `verbose`, `debug`, `info`, `warning`, `error` |

## Database

- Connections set `search_path` to `DB_SCHEMA`, so migrations and queries never name a schema.
- At start the API creates the schema if absent, applies the goose migrations, then River's own
  migrations — in the background with retries, so the host serves (and `/api/v1/ready` answers 503)
  while PostgreSQL is not ready. `zara-api migrate up|reset` does the same once and exits
  (`make db-migrate`, `make db-reset`).
- goose's version table is schema-qualified (`<DB_SCHEMA>.goose_db_version`) — a deliberate
  departure from the runner's "pin search_path=public" advice, which assumes host-run goose and
  schema-qualified migrations; here goose runs in-process and the table lives with the data.
- `sqlc` runs in its official image (`make db-build`) and writes `internal/db` (git-ignored).

## Statelessness

Nothing that matters lives in process memory: no in-process cache, limiter or generated secret.
The only per-process state is "this instance has finished migrating", which gates readiness.

## Context

- `.agents/context/stacks/go.md`
- `.agents/context/standards/security.md`
