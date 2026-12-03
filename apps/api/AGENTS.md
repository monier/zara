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
  stdout), `River` (PostgreSQL-backed jobs: the two retention jobs and one expiry job per vault).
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
| `S3_ENDPOINT` | yes | Base URL of the S3-compatible service holding file chunk ciphertext; `https` only, unless `ZARA_DEV_S3_HTTP=enabled` |
| `S3_REGION` | yes | Signing region |
| `S3_BUCKET` | yes | The existing private bucket (the API never creates it). The API refuses to start until it answers and accepts a probe write (30 s of retries); then it is a readiness dependency |
| `S3_PREFIX` | no (empty) | Key prefix ending in `/`. One prefix per schema: the retention job deletes keys with no vault or item row in `DB_SCHEMA`, so two schemas never share one prefix |
| `S3_ACCESS_KEY_ID`, `S3_SECRET_ACCESS_KEY` | yes | The bucket's credentials, through `SecretProvider`; never logged (`StorageConfig.String` omits them, masking covers their names). Least privilege: Put/Get/DeleteObject and ListBucket on the bucket and prefix |
| `S3_FORCE_PATH_STYLE` | no (`false`) | `true` for most self-hosted services |
| `ZARA_DEV_S3_HTTP` | no (empty) | `enabled` only in the infra/local Compose files: accept the plain `http` local gateway. Any other value refuses to start |
| `PUBLIC_URL` | for single sign-on | The instance's own origin as browsers reach it (e.g. `https://zara.example`; origin only). The redirect URI is `PUBLIC_URL` + `/api/v1/auth/oidc/callback`, never derived from a request header. Empty: single sign-on is unavailable (no button, the Settings card says so) |
| `ZARA_DEV_OIDC_HTTP` | no (empty) | `enabled` only in the infra/local Compose files: accept `http` issuers (the OIDC simulator). Production requires `https` issuers and endpoints. Any other value refuses to start |
| `ZARA_E2E_TEST_CLOCK` | no (empty) | `enabled` only in `infra/local/docker-compose.e2e.yaml`: the share-password clock adds the `settings` row `test.clockOffsetSeconds`. Any other value refuses to start; the image and the dev stack never set it |

## Database

- Connections set `search_path` to `DB_SCHEMA`, so migrations and queries never name a schema.
- At start the API creates the schema if absent, applies the goose migrations, then River's own
  migrations — in the background with retries, so the host serves (and `/api/v1/ready` answers 503)
  while PostgreSQL is not ready. The whole sequence holds a session-level advisory lock keyed on
  the schema (`hashtextextended('zara/migrate/' || schema, 0)`), so instances starting together
  migrate one after the other — the first step included (Go test
  `TestMigrator_InstancesStartingTogetherNeverRace`). `zara-api migrate up|reset` does the same once and exits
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

- Chunk ciphertext lives behind `blobs.Store` (`internal/framework/blobs`): `S3Store`, one bucket of
  an S3-compatible service (AWS SDK for Go v2, request checksums only when required, path style
  optional). Layout `[prefix]chunks/<vault id>/<item id>/<index>`; a chunk is streamed (never held
  whole, sent once as an unsigned payload) to `[prefix]staging/<vault>/<item>/<index>-<random>` and
  becomes visible by a server-side copy under the vault lock, so a refused chunk never replaces a
  stored one. Ids are validated as canonical UUIDs. Every method takes a context; calls without a
  body have a 15 s deadline; storage failures wrap `blobs.ErrUnavailable` (=
  `services.ErrStorageUnavailable`) and answer `503 STORAGE_UNAVAILABLE` with `Retry-After: 5`.
  `S3Store` is also the `s3` readiness probe. Completion reads every chunk length in one listing
  (`Sizes`). Tests run against a real gateway (`blobs/blobtest`, testcontainers, one random prefix
  per test).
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
- A body refused before it is read (wrong length, no such chunk, file complete, vault full, no
  session) is read to its end after the handler by `httpx.DrainUnreadBody` on `/api`, bounded by
  `services.MaxChunkCiphertextSize`: otherwise Go closes the connection under a body over 256 KiB
  and the client sees a reset instead of the refusal (Go test
  `TestFiles_ARefusedChunkIsAnsweredWithoutResettingTheConnection`). Bodies declared longer are
  not read.
- Deleting a file item, a vault or an account removes chunks after the commit (`removeBlobs`, a
  failure is logged); the vault retention job sweeps what a failed removal left (folders with no
  vault row, staging files older than a day) and uploads idle for 24 h.

## Retention jobs

- Plan section 9.2. River (`internal/framework/jobs`, `jobs.NewClient` with `jobs.Options`):
  queue `retention` (2 workers), `JobTimeout` 10 min, `RescueStuckJobsAfter` 15 min, finished runs
  kept 7 days (failed 30). The client starts in `cmd/api/main.go` once `Migrator.Done()` (River's
  tables exist) and is stopped with `StopAndCancel` at shutdown. The elected leader alone inserts
  scheduled runs (`services.DefaultJobSchedules`: `Hourly` (vault retention, the safety net), `DailyAt{3}`, aligned so any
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
  the service for `trigger = schedule` (records `skipped`). The vault retention switch also
  pauses per-vault expiry runs (one control for vault deletion). Permission: `Global-ReadWrite` through
  the `/admin` sub-router (deviation D-5). The vault job also sweeps expired `oidc_states`
  (`oidcStates`); SSO sign-ins set `last_sign_in_at` like password sign-ins.

## Per-vault expiry job

- Plan section 9.2. `services.JobVaultExpiry` (`vault-expiry`), args `services.VaultExpiryArgs{vaultRowId}`
  — the row id only (never the vault ID, tag or name), tagged `river:"unique"`: unique by args
  over the non-terminal states, so at most one job per vault. Queue `retention`.
- Planned through `services.VaultExpiryPlanner` (`RiverVaultExpiryPlanner`, given the River client
  after it is built — `WithClient`) inside the caller's transaction (`inTxWith` hands the `pgx.Tx`):
  `VaultService.Create` (with the insert), `Update` when `expires_at` changes (replace = `JobDeleteManyTx`
  of the pending job, then `InsertTx`), and `Cancel` wherever vaults are deleted — `VaultService.Delete`,
  `deleteVaultsOfOwner` (account delete, reset, account job), the sweep's `deleteExpiredVaults`.
  Services get it with `WithExpiry`; without one (tests) nothing is planned.
- Worker `controllers.VaultExpiryWorker` → `RetentionService.ExpireVault` (`services.VaultExpiryService`):
  pause switch of `vault-retention` → `skipped`; lock the vault (`LockVaultForExpiry`); gone → no-op
  (`outcome: gone`); not due → `NotDueFor`, the worker returns `river.JobSnooze` (the race where the
  job was running when the expiry moved later); due → `DeleteExpiredVault` + `vault.gone`, chunks after
  the commit. Name `services.VaultExpiryRunName` (`Vault expiry — delete vault <8 chars of row id>`).
- `services.BackfillVaultExpiry` runs once per instance after River starts (`cmd/api/main.go`):
  `InsertMany` for every vault; River's unique key skips those that have a job — idempotent.
- Administration: not a definition (no card, no Run now); `JobService.Runs` lists its runs once due
  (`historyFilter` hides the `scheduled` ones), ordered by `scheduled_at`; `Run(id)` reads any.
  Payload adds `scheduledAt`.

## Single sign-on

- Plan sections 5, 6.1 and 11, assumption A-5. `services.OIDCProviderService`
  (`DefaultOIDCProviderService`): providers' CRUD for `/admin/oidc-providers` (PUT = every field,
  `clientSecret` omitted keeps the stored one, `""` removes it); the secret is sealed by
  `security.SecretBox` (AES-256-GCM, key = HKDF(`APP_SECRET`, purpose), AAD = provider id) and never
  returned (`clientSecretSet`). Issuers are validated by `ValidateIssuer` (https unless
  `ZARA_DEV_OIDC_HTTP`). A provider with accounts cannot be removed nor its issuer changed
  (`409 PROVIDER_IN_USE`) — subjects are unique only within one issuer.
- `services.SSOService` (`DefaultSSOService`), entry layer `controllers.SSOController`
  (navigations answered with redirects): `Start` stores the handshake in `oidc_states` (keyed hashes
  of state, nonce and the browser binding; PKCE verifier sealed; 10 minutes) and returns the
  authorisation URL; `Complete` consumes it with `ConsumeOidcState` (`DELETE … RETURNING` — single
  use, any instance), checks the `zara_sso` binding, exchanges the code (`golang.org/x/oauth2`,
  client secret by HTTP basic or none for a public client), verifies the ID token with
  `github.com/coreos/go-oidc/v3` (JWKS signature, issuer, audience = client id, expiry) and the
  nonce, then calls `AccountService.SignInWithIdentity`. Discovery and keys are fetched per flow —
  no cache. Every refusal is `*services.SSORefusal` (`errors.Is(err, ErrSSORefused)`); its reason
  is logged, never a token, code, state or secret; the browser gets `/signin?sso=failed`
  (`?sso=limited` past `SSOStartRule`, 30 starts per address per 10 minutes).
- Accounts: `SignInWithIdentity` finds the account by `(oidc_provider_id, oidc_subject)` only — the
  email never links accounts (`GetUserByEmail` reads password accounts only; the email index is
  unique among password accounts). A new identity is registered by the same `insertUser` decision as
  a password registration (advisory lock `7361001`: first account → SuperAdmin; otherwise pending
  unless automatic approval), counted by `RegisterRule`. Disabled → `ErrInvalidCredentials`.
- Encryption passphrase: an SSO account starts with no key material. `PUT /auth/keys` without
  `currentAuthKey` sets it once (`SetFirstUserKeys`, only while `auth_hash` and the wrapped key are
  null; otherwise `409 KEYS_ALREADY_SET`); later changes prove the current passphrase like a
  password change. The SSO account's auth key never signs in by email (`SignIn` refuses non-password
  accounts).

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

## Logging and telemetry

- `internal/framework/logging.New`: `log/slog` JSON on stdout at `LOG_LEVEL`, wrapped ONCE by the
  masking handler (`logging/masking.go`, the runner's slog hook: masks in `Handle` and in
  `WithAttrs`, recursing into groups). Its `maskByKey` map is the single masking configuration:
  credentials (`password`, `passphrase`, `token`, `cookie`, `secret`, `clientSecret`, …) and the
  zero-knowledge values (`tag`, `verifier`, `authKey`, `currentAuthKey`, wrapped keys, sealed
  values, SSO `state`/`nonce`/`code`/`pkceVerifier`) are fully redacted; `email` keeps 40% of its
  local part. Matching is by attribute name (case-insensitive): log a sensitive value under its
  canonical name, never interpolated into a message, and add new names to the map. `vaultId` in
  logs is the server's row id and stays readable.
- `httpx.RequestLogger`: correlation id (`X-Correlation-Id`, accepted when well-formed, generated
  otherwise, echoed, carried into jobs), `request started` at debug and one `request completed` at
  info with `method`, `route` (the chi route template), `path` (`httpx.LogPath`: a viewer route's tag
  replaced), `status`, `bytes`, `durationMs` — the request telemetry (no metrics platform: stdio
  only, no OpenTelemetry exporter; recorded in the draft 10 recommendations).
- Unexpected failures are logged through `httpx.LogFailure(ctx, logger, level, msg, err)`: a request
  whose context is done or whose error is `context.Canceled` (a client that went away) is logged at
  debug with `cancelled: true`, everything else at the given level. Use it for every new
  `… failed` entry of a controller.

## Tests

- `internal/framework/database/dbtest` starts one PostgreSQL container per test binary
  (testcontainers-go) and gives each test a freshly migrated schema; packages using it terminate the
  container in `TestMain`. `make test` wires Podman (`DOCKER_HOST`, Ryuk disabled) when a Podman
  machine runs.
- Controllers are tested with fake services (`controllers/fakes_test.go`, `routerWith` in
  `router_test.go`), except `controllers/retention_jobs_db_test.go`: the real workers on two River
  clients over one schema (Run now from two instances, one run per tick, pause, a run cut by a
  stopping instance finished by the other), and `controllers/vault_expiry_db_test.go` (per-vault
  expiry: planned with the vault, replaced on change, snooze when early, deletion, cancel on
  delete, two instances, pause, backfill, hourly schedule); services against the real database — the live fan-out with two `EventHub`s on
  one schema (two instances).

## Statelessness

Nothing that matters lives in process memory: no in-process cache, limiter or generated secret.
Sessions, rate-limit events, the instance salt, vaults and their live-update `seq`, job runs,
schedules' pause switches, single sign-on handshakes and providers, and River's leadership are rows;
expiry and rate windows use the database clock so instances agree. Live updates travel through
PostgreSQL `NOTIFY`, so a change on any instance reaches streams on every instance.
The only per-process state is "this instance has finished migrating", which gates readiness, and
the set of SSE streams open on this instance. Also in memory, and justified: the fixed dummy hash
that `security.BurnAuthKeyCheck` computes once (a constant derived from public zeros, so every
instance computes the same), and `ManualClock` (Go tests only). Draft 10 searched the backend for
maps, caches, mutexes, generated secrets and in-memory limiters and found nothing else. The e2e
Resilience scenarios prove it with real restarts of every instance and a round-robin proxy over two.

## Context

- `.agents/context/stacks/go.md`
- `.agents/context/standards/security.md`
