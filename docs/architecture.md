# Architecture Overview

<!-- Update this file when an app is added, removed, renamed, or when app interactions change. -->

## Chosen architecture per app

| App | Architecture | CQRS | Entry layer |
|---|---|---|---|
| api | Layered | without | controllers |
| web | Layered | n/a | n/a |
| oidc-simulator (dev and e2e only) | Layered (single package) | without | handlers |

## Apps and interactions

```mermaid
graph TD
    Browser["Browser — web app (React SPA)<br/>owner app /, viewer app /v<br/>all encryption happens here"]
    API["api (Go)<br/>/api/v1/* + serves the built web app<br/>port 5600"]
    DB[("PostgreSQL<br/>schema zara<br/>goose + River tables")]
    S3[("S3-compatible storage<br/>one private bucket: file chunk ciphertext<br/>locally: s3 (Versity S3 Gateway, folder-backed)")]
    Adminer["Adminer :2600<br/>(dev tool)"]
    Allure["Allure dashboard :2601<br/>(dev tool)"]
    E2E["e2e runner (Playwright)<br/>ephemeral zara-e2e project"]
    SIM["oidc-simulator :5601<br/>dev and e2e only, never deployed"]
    PEER["api-peer (e2e)<br/>second instance, same schema"]
    PROXY["proxy (e2e, Caddy)<br/>round robin over api + api-peer"]
    CTRL["e2e-control.sh (host, e2e only)<br/>restarts, log capture"]

    Browser -- "same origin: HTML, assets, JSON" --> API
    API -. "server-sent events (owner and viewer streams)" .-> Browser
    API -- "pgx pool, search_path=zara" --> DB
    API -- "S3 API: chunks/, staging/ (no host port)" --> S3
    DB -. "NOTIFY zara.vault_events → every instance" .-> API
    Adminer --> DB
    Browser -- "SSO: sign-in page (navigation)" --> SIM
    API -- "SSO: discovery, token, keys (server to provider)" --> SIM
    E2E -- "localhost:5600 → api:8080" --> API
    E2E -- "localhost:5610 → api-peer" --> PEER
    E2E -- "localhost:5620 → proxy" --> PROXY
    PROXY --> API
    PROXY --> PEER
    PEER -- "same schema" --> DB
    PEER -- "same bucket" --> S3
    E2E -. "control/*.request files (run folder)" .-> CTRL
    CTRL -. "compose restart / stop / start / logs" .-> API
    CTRL -. "stop / start (storage outage scenarios)" .-> S3
    E2E -. "assertions and tampering only" .-> S3
    E2E -. "assertions only (zara_e2e)" .-> DB
    E2E -. "allure-results (bind mount)" .-> Allure
```

## Data flow

- One origin. The browser loads the web app from the API (`/`, `/v`, hashed `assets/*`) and calls
  the API under `/api/v1`. The API never answers `/api/*` with the web app.
- The API applies its migrations at start (schema creation, goose, then River), in the background
  with retries, under a session-level PostgreSQL advisory lock keyed on the schema: instances
  starting together migrate one after the other (two concurrent `CREATE SCHEMA IF NOT EXISTS` can
  otherwise collide). `/api/v1/ready` answers `503` until they are done and PostgreSQL answers.
- Logging (`internal/framework/logging`): `log/slog` JSON on stdout at `LOG_LEVEL`, behind one
  masking handler registered in front of the sink — credentials and every zero-knowledge value (tag,
  verifier, auth keys, wrapped keys, sealed values, SSO state/nonce/code, client secrets) are
  redacted and an email keeps 40% of its local part, by attribute name, whatever logs it (requests,
  services, River). Each request gets a correlation id (`X-Correlation-Id`, accepted or generated,
  returned, carried into jobs it enqueues) and one completion entry: method, route template, path
  (a viewer route's tag replaced by `{tag}`), status, size, duration — the request telemetry. A
  request cancelled by its client is logged at debug, not as an error. No query string, body or
  client address is logged.
- Every response carries the security headers of `.agents/context/standards/security.md`.
- Browser cryptography lives in `apps/web/src/services/crypto/` (pure functions, no React):
  Argon2id (`hash-wasm`, loaded on demand as its own chunk) for the passphrase and the vault ID;
  WebCrypto AES-256-GCM, HKDF-SHA-256 and HMAC-SHA-256 for everything else; non-extractable keys
  kept across reloads in the IndexedDB database `zara-keys`. The layouts (labels, nonces, AAD,
  wrapped-key format) are documented at the top of each file there. Nothing it produces reaches
  the server except ciphertext, the auth key, the tag, the verifier and public salts.
- Accounts: the browser derives `MK`, the auth key and `KEK` from the password (Argon2id + HKDF),
  creates or unwraps the account key, and keeps it as a non-extractable key in IndexedDB until
  sign-out or until the server answers `401` to a session call. The API receives the auth key and
  stores only its own Argon2id of it, plus the KDF salt, parameters and the wrapped account key.
- Sessions are rows in PostgreSQL (`sessions`), carried by the `zara_session` cookie (`HttpOnly`,
  `Secure`, `SameSite=Lax`, `Path=/api`, 7 days sliding). Every write needs the `X-Zara-Csrf: 1`
  header. One middleware resolves the session, computes the effective permissions with the single
  `ListEffectivePermissions` query, and guards routes (`Global-ReadWrite` passes every check).
- Administration (`/api/v1/admin/*`, `Global-ReadWrite` at the route, anti-forgery header on
  writes): users (list, create, change email/role/status, approve, delete or reject, reset
  password) and settings. Creating an account or resetting a password happens in the
  administrator's browser: it generates a 16-character temporary password, derives the account's
  key material exactly as a registration would, sends only that material, and shows the password
  once. No administration answer carries key material. Settings live in the `settings` table and
  are read through one typed accessor on every request (automatic approval drives registration
  directly; the limits are enforced by the vault routes as they arrive). The header shows Users
  (with the pending count) and Settings only to `Global-ReadWrite`.
- Vaults (`/api/v1/vaults/*`, `Vault-Read` for reads and the stream, `Vault-Write` for changes,
  ownership in the service — another person's vault, a SuperAdmin's view included, is `404`):
  "New vault" runs entirely in the browser — a random vault ID (8 letters and digits, 1 to 3 hyphens in random gaps) and 6-character
  password, a new vault key wrapped under the account key, the tag and share material derived
  from the ID (one Argon2id run), the owner's sealed copies of the name, ID and password — and
  sends only that; a tag collision (`409 TAG_TAKEN`) draws another ID. Items are text blocks
  (Tiptap JSON sealed under the vault key, AAD = vault ID ‖ item id ‖ rev) saved 400 ms after the
  last keystroke and flushed when the tab is hidden, with an optimistic `rev` (`409
  REVISION_CONFLICT`). Expiry defaults to `vault.defaultLifetimeHours`, can be changed any time
  up to `max_expires_at` (creation + `vault.maxLifetimeHours`, never above 7 days), and an
  expired vault is absent from every route. Limits (`limits.textItemBytes`,
  `limits.itemsPerVault`, `limits.vaultBytes`) are enforced with the vault row locked; their
  errors carry `data.limit`. The vault page (Tiptap) is a lazily loaded chunk.
- Live updates: every vault change increments `vaults.seq` and issues `NOTIFY` on
  `<schema>.vault_events` in the same transaction. Each instance holds one listening connection
  (`services.EventHub`) and forwards to its open streams of that vault. `GET
  /vaults/{id}/events` (SSE) starts with `hello {seq}` read from the database, then sends
  `item.upserted`, `item.deleted`, `items.reordered`, `vault.updated`, `vault.gone` (ids and seq,
  never content) and `sync` when events may have been missed; every 20 s it re-checks the session
  and the vault and sends a keep-alive comment. The browser fetches what an event names, and
  reloads the vault when a seq is skipped or a (re)connection's `hello` differs from its last seq.
- Sharing (plan sections 3.2, 6.2): the viewer app at `/v` is its own lazy chunk (read-only
  Tiptap, no toolbar). The vault ID stays in the fragment (`/v#<ID>`) or is typed exactly
  (hyphens are part of the Argon2id input, so a missing or moved one gives another tag); the browser derives the tag and the link secret (Argon2id) and sends only the tag
  (`POST /share/{tag}/hello`: viewer cookie, share salt, `pwEpoch`, attempt state) and the verifier
  (`POST /share/{tag}/unlock`). Attempts are decided in one transaction holding the vault's row
  lock: only failures count, 3 per viewer per rolling 24 h, 30 s after each, refused attempts
  neither compared nor counted; wrong password, wrong epoch and malformed verifier are one answer
  (`401 WRONG_PASSWORD`, constant-time compare). A correct verifier returns `wrappedVK` and a
  viewer session (`zara_share` cookie, `Path=/api/v1/share/<tag>`, until the vault's ceiling); the
  browser unwraps the vault key and keeps it non-extractable in IndexedDB under the tag, so a
  reload or restart reopens the vault until the server refuses the session. Unknown, expired and
  deleted tags answer the same `404`, counted per address. `GET /share/{tag}`, `…/items/{id}` and
  the viewer stream `…/events` need the session; the viewer surface has no write route.
- Rotation: `POST /vaults/{id}/rotate` (owner, one click) stores a new share salt, verifier,
  wrapped key and password copy computed in the owner's browser (the vault key and the content
  stay), bumps `pw_epoch`, zeroes `failed_on_epoch`, deletes every viewer session and announces
  `share.rotated`, which sends viewers back to the gate. At 20 failures on one password the server
  sets `rotation_pending` (attempts refused, sessions revoked, `rotation.required` on the owner
  stream); the owner's browser rotates at once if the vault is open, else when the owner next opens
  the app, and shows "Password changed automatically". `POST /vaults/{id}/ack` dismisses the
  more-than-10 warning or that notice. The owner stream adds `attempts.changed`,
  `rotation.required` and `viewers.changed` with the share counters ("Viewing now" counts open
  viewer streams, kept as refreshed rows).
- An account flagged "must change password" is refused by the server (`403
  PASSWORD_CHANGE_REQUIRED`) on every permission-guarded route — vaults and administration —
  until it replaces its temporary password; only `GET /auth/me`, `PUT /auth/keys` and `POST
  /auth/logout` stay open to it.
- Rate limits (register 5/hour, failed sign-ins 10/15 min, prelogin 30/10 min, new viewer ids
  30/hour, hello 120/10 min, unlock 60/10 min, unknown tags 20/hour — past which every hello and
  unlock from the address is refused — per client address) are counted in `rate_events`. The client address is the connection peer, or the right-most entry
  of `TRUSTED_PROXY_HEADER` when the peer is inside `TRUSTED_PROXY_CIDRS`.
- The e2e project runs extra API instances: `api-peer` (same database, proves nothing is held in
  process memory — settings included), `api-race` and `api-empty` (their own empty schemas, for the
  first-account races), and a round-robin `proxy` (Caddy) over `api` and `api-peer` for the
  "two instances" scenario. Scenarios that change instance-wide state (automatic approval, limits,
  the last SuperAdmin) run in the Playwright project `instance-wide`, after the parallel ones; the
  `resilience` project runs last and alone: it really restarts `api` and `api-peer`. `make e2e-run`
  starts the stack (`up --wait`), runs the runner container on its own (`run`), and keeps
  `infra/local/e2e-control.sh` running on the host meanwhile: the runner writes a request file
  into its run folder (`control/`), the script performs the allow-listed action (restart, stop,
  start of `api`/`api-peer`, stop or start of the chunk storage `s3`, or a capture of their logs) with the e2e Compose project and answers
  with a file. No container engine socket is ever mounted into a container. The suite also watches
  every browser context for Content-Security-Policy violations and requests to another origin
  (`e2e/helpers/securityWatch.ts`); any finding fails the scenario.
- Statelessness (plan section 10) is proven end to end: sessions, viewer sessions, attempt counters
  and waits, a pending automatic rotation and a vault expiry falling due while every instance is
  down all survive a real restart of every instance; open live views reconnect to whichever
  instance answers (Resilience scenarios 01–03). The only shared state is PostgreSQL and the chunk
  bucket; a storage outage makes every instance report not ready (`/api/v1/ready` 503, liveness
  still 200) while vaults and text keep working, and they are ready again once it is back, without
  a restart (Resilience 07, Files 15–16).
- The e2e stack alone sets `ZARA_E2E_TEST_CLOCK=enabled`, so scenarios can move the
  share-password clock forward through the database instead of waiting 30 s or 24 h.
- Files (plan section 3.4): a file item's manifest (name, type, size, 4 MiB chunk layout,
  modification time, file key `FK`) is sealed under the vault key; the server sees only the
  declared size and chunk count, which it checks against `limits.fileBytes`, `limits.itemsPerVault`
  and `limits.vaultBytes` (counting what unfinished uploads still reserve) before any byte
  (`POST …/items` type `file`). The browser seals each chunk in a Web Worker
  (`AES-GCM(FK, chunk)`, nonce = index, AAD = item id ‖ index ‖ isLast) and sends raw ciphertext,
  three in flight, with retries and backoff (`PUT …/items/{itemId}/chunks/{n}`). The API checks the
  owner, the state, the index, the exact length and the vault quota first, then streams the body —
  never held whole in memory, sent once with its exact length and signed as an unsigned payload,
  since a streamed body cannot be hashed first — to a staging object of the shared bucket
  (`staging/<vault>/<item>/<n>-<random>`); under the vault row lock, once the checks pass again, a
  server-side copy makes it the chunk (`chunks/<vault>/<item>/<n>`), the staging object is removed,
  and the chunk is recorded in the item's received-chunk bitmap. A chunk refused after it arrived
  therefore never replaces a stored one, and a ready file's chunks never change; it announces
  `file.progress` (counters, seq not bumped). `GET …/upload` lists received chunks so a reload, a
  browser restart or another instance resumes with the missing ones only (the same file dropped
  again: name, size and modification time match an unfinished manifest, and the browser proves it is
  the same file by its whole-file SHA-256, computed in one streamed pass before the upload starts
  and sealed in the manifest; manifests from before that digest fall back to re-sealing the first,
  the last and random received chunks with the stored file key and comparing them byte for byte —
  otherwise it deletes that upload and starts afresh with a new key, so no chunk nonce ever seals
  other plaintext). `POST …/complete` checks
  every stored chunk's length (one listing of the item's keys, not one request per chunk, since the
  vault row is locked meanwhile) and the limits again, marks the file `ready`, bumps seq. Downloads (`GET
  /vaults/{id}/items/{itemId}/chunks/{n}` for the owner, `GET /share/{tag}/items/{itemId}/chunks/{n}`
  for a viewer session, complete files of its own vault only) stream from the bucket through the API
  — never presigned URLs, so every read stays behind the session check, viewer-session revocation,
  rate limits and `connect-src 'self'`; the browser
  verifies each chunk as it decrypts and writes through the File System Access API, else a
  temporary file in the origin-private file system, else memory below 256 MiB, else says it
  cannot; a failure or cancel leaves nothing behind. Deleting a file item, a vault, or an account
  (deleted or reset) removes the chunks after the commit, detached from the request under its own
  deadline (a failure is logged and left to the sweeps). A storage failure on a chunk route answers
  `503 STORAGE_UNAVAILABLE` with `Retry-After: 5`, which the browser retries with backoff. Chunk bodies are at most 4 MiB + 16 bytes:
  a reverse proxy in front must allow that body size. A body the API refuses before reading it
  (wrong length, missing chunk, finished file, full vault, no session) is still read to its end,
  up to that bound, so the client receives the refusal rather than a connection reset.
- Chunk storage (temp/s3-storage/plan.md): one private bucket of any S3-compatible service, shared
  by every instance (`S3_*` settings, apps/api/AGENTS.md). The API never creates the bucket; it
  refuses to start until the bucket answers and accepts a probe write (retrying for 30 s), then the
  bucket is a readiness dependency (`HeadBucket`, 2 s). Plain `http` to the endpoint is refused
  unless `ZARA_DEV_S3_HTTP=enabled`, set only by the infra/local Compose files. Keys hold
  server-issued UUIDs and an index only, under an optional `S3_PREFIX`. The access key needs
  `s3:PutObject`, `s3:GetObject`, `s3:DeleteObject` and `s3:ListBucket` on the bucket and prefix,
  nothing else; block public access on the bucket, and optionally add a lifecycle rule expiring
  `staging/` after 2 days as a second net. Server-side encryption is optional: the content is
  encrypted in the browser. In Compose, `s3` is Versity S3 Gateway (Apache-2.0) with its POSIX
  backend: objects are plain files under `/data/gw/<bucket>/` in the `s3-data` volume, the gateway
  runs as uid 65532, and the idle `s3-init` (busybox) service gives it the volume and creates the
  bucket folder first. No host port is published.
- Retention jobs (plan section 9.2): River periodic jobs, durable in PostgreSQL. Every API
  instance runs a River client (started once its migrations are applied) that works the queue
  `retention`; River's elected leader alone inserts the scheduled runs — `vault-retention` at
  minute 0 of every hour (the safety net), `account-retention` daily at 03:00 UTC — and each insertion carries the
  dedupe rule (the job kind, over the waiting, running and retrying states), so a tick or a "Run
  now" never starts a second run while one is under way, whatever the number of instances. A run
  is a River job row (its id is the run id); the worker (`controllers/retention_jobs.go`) makes one
  call to `services.RetentionService`, which works in short transactions and writes the run's
  result (descriptive name, retention period, counts removed) to the row after every committed
  step. A run cut by a stop is retried by any instance (River records the error and retries; one
  left running by an instance that died is rescued after 15 minutes) and continues the count.
  The vault job deletes expired vaults batch by batch (`FOR UPDATE SKIP LOCKED`, condition
  re-checked on the locked row: an owner extending the expiry at that moment wins), announcing
  `vault.gone` in the same transaction and removing chunks after the commit; then uploads with no
  chunk for 24 h (as an owner's delete: vault lock, total lowered, `item.deleted`), stored chunks
  with no vault row, stored chunks of items with no row inside a live vault (a failed item
  removal), staging objects older than a day, and expired sessions, viewer sessions, old
  viewer attempts, stale "viewing now" rows, idle viewer ids and old rate events. The account job
  deletes accounts whose last sign-in (or creation) is older than `accounts.retentionDays`, and
  registrations pending as long, through the administrator's delete path (vaults first, with
  `vault.gone`; chunks after the commit) — never an account whose role grants `Global-ReadWrite`,
  re-checked after locking the row so a promotion or a sign-in in the meantime wins. Pausing a job
  (`job_schedules`) stops its scheduled runs on every instance; "Run now" still runs it, and
  request-time checks keep an expired vault unreachable meanwhile.
- Per-vault expiry (plan section 9.2): each vault has one River job `vault-expiry` (args: the
  vault's row id only, also its unique key), due at its `expires_at`. It is inserted with
  `InsertTx` in the transaction that creates the vault, and replaced in the transaction of every
  expiry change (`PUT /vaults/{id}`): `JobDeleteManyTx` removes the vault's pending job (kind,
  pending states, row id in the args), then `InsertTx` plans the new one — River's unique
  insertion has no replace mode, so the delete comes first and the unique key keeps it to one job
  per vault. Deleting a vault from the UI, with its account (deleted, reset, or by the account
  job) or by the hourly sweep removes its pending job in the same transaction. The worker
  (`VaultExpiryWorker`, one call to `RetentionService.ExpireVault`) locks the vault and deletes it
  only if `expires_at <= now()` (database clock), through the sweep's path (rows, `vault.gone`,
  chunks after the commit); a vault already gone is a no-op; a vault not yet due — the expiry
  moved later while the job was already running, so River could not delete it — deletes nothing
  and snoozes the job until the expiry it read. The vault retention job's pause switch also
  pauses these runs (they record "skipped"; the sweep takes the vault once resumed). At start,
  each instance plans a job for every vault that has none (`BackfillVaultExpiry`, idempotent
  through the unique key). Runs show in the history once due, named `Vault expiry — delete vault
  <first 8 characters of the row id>`. Deleting a vault from the UI involves no job.
  Administration:
  `GET /admin/jobs`, `PUT /admin/jobs/{key}` (`enabled`), `POST /admin/jobs/{key}/run` (202, the
  run or the one already under way), `GET /admin/job-runs`, `GET /admin/job-runs/{id}` —
  `Global-ReadWrite` only (deviation D-5); the Jobs page polls them. A key prefix belongs to exactly
  one database schema (the orphan sweeps compare stored chunks with that schema's vaults and
  items): the e2e `api-race` and `api-empty` instances use their own `S3_PREFIX` (`race/`, `sso/`)
  in the shared bucket.
- Single sign-on (OpenID Connect, plan sections 5, 6.1 and 11): providers are rows of
  `oidc_providers`, managed by `Global-ReadWrite` in Settings (`/api/v1/admin/oidc-providers`,
  plan's PATCH mapped to PUT); the client secret is sealed with AES-256-GCM under a key derived
  from `APP_SECRET` (`security.SecretBox`) and never returned (`clientSecretSet`). The sign-in
  screen shows one button per enabled provider (`GET /config` → `ssoProviders`: id and name). The
  button navigates to `GET /api/v1/auth/oidc/{providerId}/start`, which stores a single-use
  handshake in `oidc_states` (keyed hashes of `state`, `nonce` and a browser binding, the PKCE
  verifier sealed, 10 minutes), sets the binding cookie `zara_sso` (`Path=/api/v1/auth/oidc`) and
  redirects to the provider with PKCE S256 and the exact redirect URI `PUBLIC_URL` +
  `/api/v1/auth/oidc/callback`. The callback — on any instance — deletes the handshake in the
  statement that reads it, checks the binding, exchanges the code (client secret by HTTP basic, or
  none for a public client), verifies the ID token (signature through the provider's JWKS,
  issuer, audience, expiry; go-oidc) and the nonce, then signs in the account of
  `(provider, subject)` — the email is informational and never links accounts. A new identity
  registers under the password rules (first account → SuperAdmin under the same advisory lock;
  otherwise pending unless automatic approval is on); `last_sign_in_at` is recorded for account
  retention. Discovery and keys are fetched per flow: nothing is cached. Issuers must be https
  except with `ZARA_DEV_OIDC_HTTP=enabled` (local Compose files only). Any failure sends the
  browser to `/signin?sso=failed` (the reason is logged, never a token, code or secret).
- Share link: the owner's vault page always shows the whole link, wrapped and never cut off, with
  the vault ID larger and on one line, because people also type it. Capitals and hyphens are
  significant. Vaults created before this rule have an ID without hyphens.
- Password length: at least 8 characters (`MIN_PASSWORD_LENGTH`, `apps/web/src/services/account.ts`)
  for a registration, a changed password and an SSO passphrase. Only the browser can check it: the
  server never receives the password.
- Encryption passphrase (assumption A-5): an SSO account has no password, so after its first
  approved sign-in the browser asks for a separate passphrase, derives the same key material as a
  registration (Argon2id → auth key and KEK, a new account key wrapped under the KEK) and sends it
  with `PUT /auth/keys` without `currentAuthKey` (allowed once, while the account has no key; later
  changes prove the current passphrase). On a new browser the passphrase screen unwraps the stored
  account key locally — a wrong passphrase fails to unwrap, nothing is sent — and keeps it in
  IndexedDB until sign-out. The SSO account's auth key never signs in by email.
- `apps/oidc-simulator` (Go, standard library only) stands in for an identity provider in the local
  and e2e stacks — discovery, JWKS (RS256 key created at start), an authorisation page to pick or
  type the identity and a token behaviour (valid, wrong nonce, wrong audience, another issuer,
  expired, bad signature), and a token endpoint with PKCE and client authentication. Its issuer
  (`http://oidc-simulator:8080`) is what the API calls; the browser opens its page on
  `localhost:5601` (dev) or the e2e network. It is in no API image and no production path
  (`make lint` guards it).
