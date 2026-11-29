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
| `TRUSTED_PROXY_HEADER` | no (empty) | Header carrying the client address set by a reverse proxy (e.g. `X-Forwarded-For`); empty = the connection peer is the client |
| `TRUSTED_PROXY_CIDRS` | with the header | Comma-separated networks of the proxies allowed to set it; the header of any other peer is ignored |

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

## Accounts and access

- Zero knowledge: register, login and key changes carry an auth key, never a password; the server
  stores only `security.HashAuthKey` (Argon2id, PHC string) of it. Session tokens and client
  addresses are stored only as keyed hashes (`security.KeyedHasher`, HMAC under `APP_SECRET`).
- Effective permissions are computed in one place: `services.effectivePermissions` over the
  `ListEffectivePermissions` query (only an `active` account's role grants anything), and checked in
  one place: `services.HasPermission` (`Global-ReadWrite` passes every check). Guards:
  `AuthMiddleware.RequireSession` / `RequirePermission(code)` in `controllers/router.go`.
- Writes sit behind `httpx.RequireCSRFHeader` (`X-Zara-Csrf: 1`). Request bodies are decoded with
  `httpx.DecodeJSON` (unknown fields refused, 16 KiB cap) and validated by struct tags
  (`framework/validation`, rule `b64url=N` for byte values).
- Settings (plan section 9.1) are read through ONE typed accessor, `services.SettingsService.Settings`
  (`DefaultSettingsService`, no cache): keys, defaults and bounds live in `services/settings.go`;
  writes go through `Update`, which validates every bound (168 hours is `HardMaxLifetimeHours`,
  also applied when reading). Automatic approval is `DefaultSettingsService` acting as the
  `RegistrationPolicy`; `FixedRegistrationPolicy` exists for tests only.
- User administration (`services.UserAdminService`): never returns key material; the key material
  of a created or reset account comes from the administrator's browser. Guards: the last active
  `Global-ReadWrite` account cannot be demoted, disabled or deleted (advisory lock
  `LockAdministratorGuard`, then a re-count, in one transaction); nobody deletes, disables or resets
  their own account; disabling and resetting delete the account's sessions at once.
- HTTP methods are `GET`, `POST`, `PUT`, `DELETE` only; plan section 5's `PATCH` routes map to `PUT`
  with the full set of mutable fields (`PUT /admin/users/{id}` = email, role, status; `PUT
  /admin/settings` = every setting).
- Administration routes sit in the `/admin` sub-router of `controllers/router.go`, which applies
  `RequirePermission(Global-ReadWrite)` once; its writes add `RequireCSRFHeader`.

## Tests

- `internal/framework/database/dbtest` starts one PostgreSQL container per test binary
  (testcontainers-go) and gives each test a freshly migrated schema; packages using it terminate the
  container in `TestMain`. `make test` wires Podman (`DOCKER_HOST`, Ryuk disabled) when a Podman
  machine runs.
- Controllers are tested with fake services (`controllers/fakes_test.go`); services against the
  real database.

## Statelessness

Nothing that matters lives in process memory: no in-process cache, limiter or generated secret.
Sessions, rate-limit events and the instance salt are rows; expiry and rate windows use the
database clock so instances agree.
The only per-process state is "this instance has finished migrating", which gates readiness.

## Context

- `.agents/context/stacks/go.md`
- `.agents/context/standards/security.md`
