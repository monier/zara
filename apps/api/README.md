# api

The Zara backend, in Go: the HTTP API under `/api/v1`, and the host of the built web app (`apps/web`)
on the same origin. It serves health and readiness, registration, sign-in and server sessions, the
administration of users and settings, the owner's vaults with their live stream (server-sent
events fanned out through PostgreSQL `LISTEN/NOTIFY`),
applies database migrations at start, sets the security headers on every response and serves the
web app with an SPA fallback.

## Endpoints

| Route | Answer |
|---|---|
| `GET /api/v1/health` | Always `200`: `{app, version, state: Healthy\|Degraded, dependencies: [{name, available}]}` |
| `GET /api/v1/ready` | `200` once PostgreSQL answers and migrations are applied, otherwise `503 SERVICE_UNAVAILABLE` |
| `GET /api/v1/config` | Public: `{instanceSalt, kdfParams, ssoProviders: [{id, name}] (enabled only), hasAccounts, autoApprove}` |
| `POST /api/v1/auth/prelogin` | `{email}` → `{kdfSalt, kdfParams}` (a stable fake for an unknown email); 30 per address per 10 min |
| `POST /api/v1/auth/register` | `{email, authKey, kdfSalt, kdfParams, wrappedAccountKey}` → `201 {account}` + session cookie; first account = active SuperAdmin, later = pending Standard; 5 per address per hour (`429`); `409` for a taken email |
| `POST /api/v1/auth/login` | `{email, authKey}` → `{account}` + session cookie; wrong key, unknown email and disabled account = one `401 INVALID_CREDENTIALS`; 10 failures per address per 15 min |
| `POST /api/v1/auth/logout` | Ends the session, clears the cookie (idempotent) |
| `GET /api/v1/auth/me` | Session: `{account}` with fresh permissions and the caller's wrapped key material |
| `PUT /api/v1/auth/keys` | Session: `{currentAuthKey, authKey, kdfSalt, kdfParams, wrappedAccountKey}` — password or passphrase change; ends other sessions; `422 CURRENT_PASSWORD_INCORRECT`. Without `currentAuthKey`: a single sign-on account's first encryption passphrase (once; `409 KEYS_ALREADY_SET`) |
| `GET /api/v1/auth/oidc/{providerId}/start` | Public navigation: stores a single-use handshake (state, nonce, PKCE) and redirects to the enabled provider with the `zara_sso` binding cookie; failures redirect to `/signin?sso=failed` (`?sso=limited`: 30 per address per 10 min) |
| `GET /api/v1/auth/oidc/callback` | Public navigation, any instance: consumes the handshake, exchanges the code, verifies the ID token (signature, issuer, audience, expiry, nonce), signs in `(provider, subject)` — registering it under the registration rules — sets the session cookie and redirects to `/`; any failure → `/signin?sso=failed` |
| `GET /api/v1/admin/oidc-providers` | `Global-ReadWrite`: `{providers: [{id, name, issuer, clientId, clientSecretSet, enabled, accounts}], redirectUri}` — never the secret; `redirectUri` null without `PUBLIC_URL` |
| `POST /api/v1/admin/oidc-providers`, `PUT /api/v1/admin/oidc-providers/{id}` | `{name, issuer, clientId, clientSecret?, enabled}` → `{provider}` (plan's PATCH = PUT; an omitted secret is kept); `400 VALIDATION_ERROR` (https issuer), `409 PROVIDER_IN_USE` (issuer change with accounts) |
| `DELETE /api/v1/admin/oidc-providers/{id}` | Removes a provider without accounts; `409 PROVIDER_IN_USE` otherwise |
| `GET /api/v1/admin/users` | `Global-ReadWrite`: `?status=&skip=&take=`, pending first, paged; items `{id, email, role, status, authMethod, mustChangePassword, lastAdministrator, createdAt, lastSignInAt}` — never key material |
| `POST /api/v1/admin/users` | `{email, role, authKey, kdfSalt, kdfParams, wrappedAccountKey}` (from a temporary password generated in the administrator's browser) → `201 {user}`: active, must change its password; `409 EMAIL_TAKEN` |
| `PUT /api/v1/admin/users/{id}` | `{email, role, status: active\|disabled}` → `{user}`; disabling revokes every session; `409 LAST_ADMINISTRATOR`, `OWN_ACCOUNT` (self-disable), `ACCOUNT_PENDING`, `EMAIL_TAKEN` |
| `POST /api/v1/admin/users/{id}/approve` | Pending → active → `{user}`; `409 NOT_PENDING` |
| `DELETE /api/v1/admin/users/{id}` | Delete (or reject) an account, its sessions and its vaults; `409 LAST_ADMINISTRATOR`, `OWN_ACCOUNT` |
| `POST /api/v1/admin/users/{id}/reset-password` | `{authKey, kdfSalt, kdfParams, wrappedAccountKey}` → `{user}`: must change its password, sessions revoked, vaults deleted; `409 OWN_ACCOUNT`, `ACCOUNT_PENDING`, `NOT_PASSWORD_ACCOUNT` |
| `GET /api/v1/admin/settings`, `PUT /api/v1/admin/settings` | `{registration: {autoApprove}, limits: {textItemBytes, fileBytes, vaultBytes, itemsPerVault}, vault: {defaultLifetimeHours, maxLifetimeHours}, accounts: {retentionDays}}` — `PUT` replaces all; a value out of bounds → `400 VALIDATION_ERROR` naming it |
| `GET /api/v1/admin/jobs` | `{jobs: [{key, schedule, enabled, pausedAt, nextRunAt, lastRun, activeRun, retentionDays}]}` — `vault-retention` (`hourly`, minute 0 UTC; its switch also pauses per-vault expiry) and `account-retention` (daily 03:00 UTC) |
| `PUT /api/v1/admin/jobs/{key}` | `{enabled}` (plan's PATCH) → `{job}`: pauses or resumes the schedule on every instance; unknown key `404` |
| `POST /api/v1/admin/jobs/{key}/run` | `202 {run, alreadyRunning}` — queues a run, or returns the one already waiting or running (never two, from any instances) |
| `GET /api/v1/admin/job-runs?job=&skip=&take=` | Paged runs, most recently due first: `{id, job (vault-retention\|account-retention\|vault-expiry), name, trigger, requestedBy, status (queued\|running\|retrying\|succeeded\|skipped\|failed\|cancelled), attempt, createdAt, scheduledAt, startedAt, finishedAt, retentionDays, removed: {…counts}, error}`; a vault's expiry job is listed once due |
| `GET /api/v1/admin/job-runs/{id}` | `{run}` (a vault expiry run too, even still waiting); another kind → `404` |
| `GET /api/v1/vaults` | `Vault-Read`: `{vaults: [{id, encVaultId, encName, wrappedVkOwner, createdAt, expiresAt, maxExpiresAt, seq, itemCount, failedTotal, failedAck, rotationPending, autoRotatedAt}]}` — the caller's live vaults, newest first |
| `POST /api/v1/vaults` | `Vault-Write`: `{tag, encVaultId, encName, wrappedVkOwner, shareSalt, verifier, wrappedVkShare, encPassword, expiresInHours?}` → `201 {vault}`; `409 TAG_TAKEN`; `422 LIFETIME_TOO_LONG` (`data.limit` hours) |
| `GET /api/v1/vaults/{id}` | `{vault}` with `encPassword`, `pwEpoch`, counters, `viewers`, `bytes` and `items: [{id, type, position, rev, encPayload, state, bytes}]`; another person's or an expired vault = `404` |
| `PUT /api/v1/vaults/{id}` | `{encName, expiresAt}` (plan's PATCH) → `{vault}`; `422 EXPIRY_IN_PAST`, `LIFETIME_TOO_LONG` past `maxExpiresAt` |
| `DELETE /api/v1/vaults/{id}` | Deletes the vault and its items now |
| `GET /api/v1/vaults/{id}/items/{itemId}` | `{item}` — what a live client fetches when an event names it |
| `POST /api/v1/vaults/{id}/items` | `{id, type: "text", encPayload}` (id chosen by the browser) → `201 {item, seq}`; `422 TEXT_TOO_LARGE`, `TOO_MANY_ITEMS`, `VAULT_TOO_LARGE` with `data.limit`; `409 ITEM_EXISTS` |
| `PUT /api/v1/vaults/{id}/items/{itemId}` | `{baseRev, encPayload}` → `{item, seq}` at `baseRev + 1`; `409 REVISION_CONFLICT` |
| `DELETE /api/v1/vaults/{id}/items/{itemId}` | → `{seq}` |
| `PUT /api/v1/vaults/{id}/items/order` | `{itemIds}` (every item once) → `{seq}`; `409 ITEM_ORDER_MISMATCH` |
| `POST /api/v1/vaults/{id}/items` (file) | `{id, type: "file", encPayload (sealed manifest), size, chunkCount}` → `201 {item, seq}` in state `uploading`; `422 FILE_TOO_LARGE`, `VAULT_TOO_LARGE` (unfinished uploads' reservations count), `TOO_MANY_ITEMS`, `FILE_LAYOUT` — before any byte |
| `PUT /api/v1/vaults/{id}/items/{itemId}/chunks/{n}` | Raw ciphertext (`application/octet-stream`), exactly the length chunk `n` needs (4 MiB + 16, the last one shorter) → `{upload: {itemId, state, chunkCount, received}}`; streamed to the chunk bucket; a resent chunk is accepted once; `422 CHUNK_SIZE`, `422 VAULT_TOO_LARGE`, `409 UPLOAD_FINISHED`, `503 STORAGE_UNAVAILABLE` (with `Retry-After`; also on chunk downloads); announces `file.progress` |
| `GET /api/v1/vaults/{id}/items/{itemId}/upload` | `{upload}` — the received chunks (resume, from any instance) |
| `POST /api/v1/vaults/{id}/items/{itemId}/complete` | Every stored chunk with its exact length, limits re-checked → `{item, seq}` in state `ready`; `409 UPLOAD_INCOMPLETE` |
| `GET /api/v1/vaults/{id}/items/{itemId}/chunks/{n}` | The owner downloads a chunk (`application/octet-stream`): any chunk of a complete file, or a recorded chunk of an unfinished one (the browser compares it before resuming); `409 FILE_NOT_READY` for a chunk not received yet |
| `POST /api/v1/vaults/{id}/rotate` | `Vault-Write`: `{pwEpoch, shareSalt, verifier, wrappedVkShare, encPassword}` (computed in the owner's browser) → `{vault}`: `pw_epoch + 1`, `failed_on_epoch = 0`, pending rotation cleared (`autoRotatedAt` set if it was pending), every viewer session revoked, `share.rotated`; `409 ROTATION_CONFLICT` when `pwEpoch` is not current |
| `POST /api/v1/vaults/{id}/ack` | `Vault-Write`: `{kind: attempts\|autoRotation}` → `{vault}` — dismisses the more-than-10 warning (`failed_ack = failed_total`) or the "changed automatically" notice |
| `GET /api/v1/vaults/{id}/events` | Server-sent events: `hello {seq}` first, then `item.upserted`, `item.deleted`, `items.reordered`, `vault.updated`, `share.rotated`, `vault.gone`, `sync`; each `id: <seq>`, `data: {vaultId, seq, type, itemId?}` — never content. Owner-only `attempts.changed`, `rotation.required`, `viewers.changed` carry the current seq (not bumped) and `share: {viewers, failedTotal, failedAck, failedOnEpoch, pwEpoch, rotationPending, autoRotatedAt?}` |
| `POST /api/v1/share/{tag}/hello` | No account: issues the `zara_viewer` cookie if absent → `{shareSalt, pwEpoch, paused, attemptsLeft, retryAt, retryInSeconds, lockedUntil, lockedForSeconds}`; unknown, expired and deleted tags → the same `404` (counted per address) |
| `POST /api/v1/share/{tag}/unlock` | `{pwEpoch, verifier}` → `{wrappedVkShare, shareSalt, pwEpoch}` + `zara_share` cookie (`Path=/api/v1/share/<tag>`); `401 WRONG_PASSWORD` (counted; wrong epoch and malformed verifier alike), `429 SHARE_WAIT` / `SHARE_LOCKED` (not counted), `409 SHARE_PAUSED` (rotation pending), `400 VIEWER_REQUIRED` — attempt answers carry the state in `data` |
| `GET /api/v1/share/{tag}`, `GET /api/v1/share/{tag}/items/{itemId}` | Viewer session: `{vault: {encName, expiresAt, seq, pwEpoch, items}}` / `{item}`; `401` without a valid session |
| `GET /api/v1/share/{tag}/items/{itemId}/chunks/{n}` | Viewer session: a chunk of a complete file of this vault (`application/octet-stream`); another vault's or an unfinished file → `404`; no write route |
| `GET /api/v1/share/{tag}/events` | Viewer stream: the owner stream's frames minus owner-only events; ends with `share.rotated` (rotation, session revoked) or `vault.gone`; counted in "Viewing now" while open |
| any other `/api/*` | `404 NOT_FOUND` envelope (`405 METHOD_NOT_ALLOWED` for a wrong method) |
| everything else | the web app: a file from `WEB_DIR`, or `index.html` |

Every API answer uses the envelope `{status, code?, message, data}`. Every write needs the header
`X-Zara-Csrf: 1` (`403` otherwise). A route needing a session answers `401` without one and `403`
when the caller lacks the permission. An account that must change its password gets `403
PASSWORD_CHANGE_REQUIRED` from every route except `GET /auth/me`, `PUT /auth/keys` and `POST
/auth/logout`.

## Commands

| Command | What it does |
|---|---|
| `make build` | Static binary in `bin/zara-api` (version stamped from `VERSION`) |
| `make test` | `go test -race ./...`; service tests run against a real PostgreSQL (testcontainers-go, Podman or Docker) |
| `make lint` | `go vet` and a `gofmt` check |
| `make db-add-migration NAME=<name>` | New goose SQL migration in `migrations/` |
| `make db-migrate` / `make db-reset` | Apply / reset migrations through the Compose stack |
| `make db-build` | Generate `internal/db` from `queries/*.sql` with sqlc (also run by `build`, `lint`, `test` and inside the images) |

The binary's commands: `zara-api` (serve), `zara-api migrate up|reset`, `zara-api healthcheck`.
Configuration is described in `AGENTS.md`.

## Images

- `Dockerfile` — the API alone (distroless, non-root).
- `Dockerfile.with-frontend` — the API plus the web app staged in `web-dist/`; used by Compose.
