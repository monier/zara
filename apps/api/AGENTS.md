# AGENTS.md — api

The root `AGENTS.md` applies in full. This file adds only what is specific to this app.

## Role

- The Go backend: the HTTP API under `/api/v1`, server-sent events, the retention jobs, and the host of
  the built web app (Option B) from `WEB_DIR` with an SPA fallback. `/api/*` is never answered by
  the web app: unknown API routes get the `NOT_FOUND` envelope.
- Architecture: **Layered, CQRS off**; entry layer: `controllers`. Layout per the runner's
  `stacks/go.md`: `cmd/api` (composition root), `internal/controllers`, `internal/services`,
  `internal/framework` (config, logging, httpx, database, jobs). No `repositories` layer: services
  will use the `sqlc`-generated queries directly.
- Stack: `net/http` + `chi`, `pgx` + `sqlc`, `goose` (embedded SQL migrations), `log/slog` (JSON on
  stdout), `River` (PostgreSQL-backed jobs: the two retention jobs).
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
| `BLOB_DIR` | no (`/data/blobs`) | Folder of file chunk ciphertext: a volume shared by every instance of one schema (the retention job deletes folders with no vault row in `DB_SCHEMA`, so two schemas never share one `BLOB_DIR`). Created if absent; the API refuses to start when it is not writable |
| `ZARA_E2E_TEST_CLOCK` | no (empty) | `enabled` only in `infra/local/docker-compose.e2e.yaml`: the share-password clock adds the `settings` row `test.clockOffsetSeconds`. Any other value refuses to start; the image and the dev stack never set it |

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
- An account flagged `must_change_password` is held on that step by the server:
  `RequirePermission` answers `403 PASSWORD_CHANGE_REQUIRED` before any permission check, so every
  vault and administration route refuses it; only `GET /auth/me`, `PUT /auth/keys` and `POST
  /auth/logout` (session-only routes) stay open. Any new route that needs a permission inherits
  this; a new session-only route must decide explicitly whether a flagged account may use it.
- Administration routes sit in the `/admin` sub-router of `controllers/router.go`, which applies
  `RequirePermission(Global-ReadWrite)` once; its writes add `RequireCSRFHeader`.

## Vaults and live updates

- `services.VaultService` (`DefaultVaultService`): every query is scoped by `owner_id` and
  `expires_at > now()`; another person's or an expired vault is `ErrNotFound` (`404`), whoever asks.
  Changes lock the vault row (`LockOwnerVault`), check the limits read through the settings
  accessor (`LimitError{Kind, Limit}` → `422` with `data.limit`), write, bump `vaults.seq` and
  queue the `NOTIFY` (`notifyVault`) in one transaction. Item ids are chosen by the browser
  (the ciphertext's AAD binds them); updates carry `baseRev` (`409 REVISION_CONFLICT`).
- Expiry: `max_expires_at` = creation + `vault.maxLifetimeHours` (≤ `HardMaxLifetimeHours`), fixed
  at creation; `PUT /vaults/{id}` accepts any future time up to it (database clock).
- Deleting an account or resetting its password deletes its vaults in the same transaction
  (`deleteVaultsOfOwner`, which also announces `vault.gone` and returns the vault ids); their chunks
  are removed after the commit (`removeBlobs`), as for `Delete` and `DeleteItem`.
- Live fan-out: `services.EventHub` holds one hijacked pool connection that `LISTEN`s on
  `"<DB_SCHEMA>.vault_events"` and hands notifications to this instance's subscriptions; on a lost
  connection or a slow reader it signals a resync instead of guessing. It is started in
  `cmd/api/main.go` (`go hub.Run(ctx)`). The SSE handler (`VaultsController.Events`) subscribes
  first, then reads the seq (`StreamState`, which also requires the session to still exist), sends
  `hello`, forwards events, answers resyncs with `sync {seq}`, and re-checks every
  `StreamCheckInterval` (20 s). The only per-process state is the set of open streams.
- Item bodies may carry up to `MaxItemBody` (16 MiB of ciphertext, base64url); every other body
  keeps the 16 KiB cap of `httpx.DecodeJSON`.

## Files

- Chunk ciphertext lives behind `blobs.Store` (`internal/framework/blobs`): `DiskStore` under
  `BLOB_DIR` (default `/data/blobs`, a Compose volume every instance mounts; the API refuses to
  start when it cannot write there). Layout `<vault id>/<item id>/<index>`; a chunk is staged in a
  private file and becomes visible by an atomic rename. Ids are validated as canonical UUIDs.
- `services.FileService` (`DefaultFileService`): the upload session is the `vault_items` row
  (`state`, `chunk_count`, `chunks_received` bitmap, `file_size`, `declared_bytes`, `bytes`) —
  nothing in process memory, so any instance takes any chunk. `CreateFile` checks
  `limits.fileBytes` (≤ `HardMaxFileBytes`), `limits.itemsPerVault` and `limits.vaultBytes`
  counting unfinished uploads' reservations, before any byte. `PrepareChunk` (no lock, before the
  body) → `StoreChunk` (body streamed to disk with no lock held, then the vault lock: re-check the
  quota, commit the file, set the bit, add the bytes, `file.progress` without bumping seq) →
  `Complete` (every chunk present with its exact length, limits re-checked, `ready`, seq bumped).
  A viewer downloads only `ready` files of its session's vault; the owner also reads recorded
  chunks of an unfinished file (the browser re-seals and compares them before resuming).
- Chunk routes take raw `application/octet-stream` bodies capped at the chunk's exact length
  (`http.MaxBytesReader`), never `DecodeJSON`. A proxy in front must accept 4 MiB + 16 byte bodies.
- Deleting a file item, a vault or an account removes chunks after the commit (`removeBlobs`, a
  failure is logged); the vault retention job sweeps what a failed removal left (folders with no
  vault row, staging files older than a day) and uploads idle for 24 h.

## Retention jobs

- Plan section 9.2. River (`internal/framework/jobs`, `jobs.NewClient` with `jobs.Options`):
  queue `retention` (2 workers), `JobTimeout` 10 min, `RescueStuckJobsAfter` 15 min, finished runs
  kept 7 days (failed 30). The client starts in `cmd/api/main.go` once `Migrator.Done()` (River's
  tables exist) and is stopped with `StopAndCancel` at shutdown. The elected leader alone inserts
  scheduled runs (`services.DefaultJobSchedules`: `EveryMinute`, `DailyAt{3}`, aligned so any
  instance computes the next run).
- Entry layer: `controllers/retention_jobs.go` (`VaultRetentionWorker`, `AccountRetentionWorker`):
  restores the correlation id (`httpx.WithCorrelationID`), logs start / completion / failure (the
  only `info` entries), makes ONE call to `services.RetentionService.Run`, records the result
  (`river.RecordOutput` + `JobUpdate` after every step), returns errors to River (retry). Admin
  routes: `controllers/admin_jobs_controller.go` over `services.JobService`.
- Identity and dedupe: the run id is the River job id; `services.RetentionArgs{trigger,
  requestedBy, correlationId}`; every insertion (periodic or `RunNow`) carries
  `UniqueOpts{ByState: available, pending, running, retryable, scheduled}` keyed on the kind only
  — one run of a job at a time across instances; `RunNow` returns the existing run
  (`alreadyRunning`). Descriptive names: `services.RunName`.
- `services.DefaultRetentionService`: every step is a short transaction, safe to repeat; the result
  (`JobResult`) accumulates across attempts from the row's metadata. Concurrency rules: expired
  vaults `FOR UPDATE SKIP LOCKED` + re-check; stale uploads under `LockLiveVault` + re-check;
  accounts: `GetUserByIDForUpdate` THEN `RetainedAccountStatus` in a separate statement (a single
  locking statement with the permission subquery would not see a promotion that committed while it
  waited — Go test). Constants: `StaleUploadAge` 24 h, `StagingFileAge` 24 h, attempts and idle
  viewers 48 h, viewer streams 10 min, rate events 2 × the longest rate window.
- Pause: `job_schedules.paused_at`, read by the periodic constructor (no insertion) and again by
  the service for `trigger = schedule` (records `skipped`). Permission: `Global-ReadWrite` through
  the `/admin` sub-router (deviation D-5). Draft 9 must add expired `oidc_states` to the vault job
  and set `last_sign_in_at` on SSO sign-ins.

## Sharing (viewer side)

- `services.ShareService` (`DefaultShareService`): the viewer routes `/api/v1/share/{tag}/…`
  (`ShareController`), mounted outside the session group — no account. A vault is found by its
  tag only; unknown, expired and deleted tags answer the same `404` and are counted per address
  (`ShareMissRule`). Hello issues the viewer identifier (signed `zara_viewer` cookie, `Path=/api/v1/share`,
  400 days; row in `viewers`). Unlock runs the plan 6.2 rules in ONE transaction holding the vault's
  row lock (`LockShareVault`): refused-not-counted (`SHARE_PAUSED`, `SHARE_LOCKED`, `SHARE_WAIT`)
  before any compare; then a constant-time compare of SHA-256(verifier), epoch and length — one
  answer (`401 WRONG_PASSWORD`) for all three; a failure bumps `failed_total`/`failed_on_epoch`,
  and at `AutoRotateFailures` (20) sets `rotation_pending`, deletes viewer sessions and notifies
  `rotation.required`. Success inserts a `viewer_sessions` row bound to `pw_epoch` and sets the
  `zara_share` cookie with `Path=/api/v1/share/<tag>`.
- The share clock is injected (`services.ShareClock`): `DatabaseClock` in production,
  `TestOffsetClock` only when `config.TestClock` is on (e2e), `ManualClock` in Go tests. Expiry and
  rate limits keep the plain database clock.
- Owner side: `VaultService.Rotate` (checks `BasePwEpoch`, `409 ROTATION_CONFLICT`), `Ack`
  (`attempts` | `autoRotation`), `ShareCounters` (for the owner stream). Owner-only events
  (`services.OwnerOnlyEvent`) never bump `seq`; the owner stream enriches them with the counters;
  the viewer stream never forwards them and ends on `share.rotated` / `vault.gone`.
- The request log and the recoverer log `httpx.LogPath(r)`, which replaces the tag of a viewer
  route with `{tag}`.

## Tests

- `internal/framework/database/dbtest` starts one PostgreSQL container per test binary
  (testcontainers-go) and gives each test a freshly migrated schema; packages using it terminate the
  container in `TestMain`. `make test` wires Podman (`DOCKER_HOST`, Ryuk disabled) when a Podman
  machine runs.
- Controllers are tested with fake services (`controllers/fakes_test.go`, `routerWith` in
  `router_test.go`), except `controllers/retention_jobs_db_test.go`: the real workers on two River
  clients over one schema (Run now from two instances, one run per tick, pause, a run cut by a
  stopping instance finished by the other); services against the real database — the live fan-out with two `EventHub`s on
  one schema (two instances).

## Statelessness

Nothing that matters lives in process memory: no in-process cache, limiter or generated secret.
Sessions, rate-limit events, the instance salt, vaults and their live-update `seq`, job runs,
schedules' pause switches and River's leadership are rows;
expiry and rate windows use the database clock so instances agree. Live updates travel through
PostgreSQL `NOTIFY`, so a change on any instance reaches streams on every instance.
The only per-process state is "this instance has finished migrating", which gates readiness, and
the set of SSE streams open on this instance.

## Context

- `.agents/context/stacks/go.md`
- `.agents/context/standards/security.md`
