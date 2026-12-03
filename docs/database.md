# Database Models

<!-- Update this file whenever a model or schema changes in any app.
     Add one erDiagram block per database. -->

## zara (PostgreSQL, owned by `apps/api`, schema `DB_SCHEMA` = `zara`)

Application tables carry the audit columns `created_at`, `created_by`, `updated_at`, `updated_by`
(UTC timestamps; plain actor ids, `system` for seeds and instance decisions). The goose and River
tables are owned by those libraries and keep their own shape (no audit columns).

| Table | Holds | Notes |
|---|---|---|
| `permissions`, `roles`, `role_permissions` | `Global-ReadWrite`, `Vault-Read`, `Vault-Write`; `SuperAdmin` → `Global-ReadWrite`, `Standard` → `Vault-Read` + `Vault-Write` | Seeded by migration `00002` (idempotent upserts); never a user |
| `users` | One account. `auth_hash` = the server's Argon2id (PHC string) of the browser-derived auth key; `kdf_salt`, `kdf_params`, `wrapped_account_key` = what the browser needs to re-derive and unwrap its key | Never a password, passphrase or unwrapped key. `email` lower-cased, unique among password accounts (`users_password_email_key`); an SSO account (`auth_method = 'oidc'`) is identified by `(oidc_provider_id, oidc_subject)` (unique, `users_oidc_identity_key`; FK → `oidc_providers`; CHECK that exactly the right columns are set) and its email is informational. An SSO account has no key material until it sets its encryption passphrase; its `auth_hash` is then the Argon2id of the passphrase-derived auth key, used only to prove the current passphrase on a change. Effective permissions come only from an `active` account's role |
| `oidc_providers` | A single sign-on provider (migration `00009`): `name` (button label, 1–60), `issuer` (https; discovery at `<issuer>/.well-known/openid-configuration`), `client_id`, `enc_client_secret` (AES-256-GCM under a key derived from `APP_SECRET`, AAD = the row id; null = public client), `enabled` | The secret is write-only (no route returns it). A provider with accounts cannot be removed nor its issuer changed (subjects are unique only within one issuer) |
| `oidc_states` | One single sign-on handshake: `state_hash` (PK), `nonce_hash`, `browser_hash` (keyed hashes under `APP_SECRET` of the state, the nonce and the `zara_sso` binding cookie), `enc_pkce_verifier` (sealed under `APP_SECRET`, AAD = state hash), `provider_id` (cascade), `expires_at` (10 minutes) | Consumed by `DELETE … RETURNING` in the callback, on any instance, so a replayed or concurrent callback finds nothing. Expired rows are swept by the vault retention job (`oidcStates`) |
| `sessions` | Server sessions: keyed hash (HMAC under `APP_SECRET`) of the cookie token, expiry 7 days sliding (refreshed at most once a minute) | Deleting a row ends the session on every instance |
| `rate_events` | `kind` (`register`, `sign-in-failure`, `prelogin`, `sso-start`, and the share kinds), keyed hash of the client address, time | Counted over a sliding window under an advisory lock per key; the address itself is never stored |
| `settings` | `instance.salt` (32 random bytes, base64url, created once by migration `00003`); the UI-managed keys of plan section 9.1, seeded with their defaults by migration `00004`: `registration.autoApprove` (`false`), `limits.textItemBytes` (4 MiB, 1–16 MiB), `limits.fileBytes` (2 GiB, 1 MiB–2 GiB), `limits.vaultBytes` (10 GiB, 1 MiB–100 GiB), `limits.itemsPerVault` (100, 1–1000), `vault.defaultLifetimeHours` (5, 1 to the maximum), `vault.maxLifetimeHours` (168, 1–168), `accounts.retentionDays` (90, 30–365) | Values are JSON scalars, sizes in bytes. Read only through `services.SettingsService.Settings` (no cache; a missing key reads as its default, an out-of-bounds row is clamped, so 168 hours is a ceiling whatever a row says); written only by `PUT /admin/settings` after `Settings.Validate`. Re-running migrations never resets a chosen value. `instance.salt` is not an administration setting |
| `vaults` | One vault (migration `00005`): `owner_id` (→ `users`, cascade), `tag` (16 bytes, unique — HKDF of the Argon2id of the vault ID; the server finds a vault by it, never by the ID), `enc_vault_id`, `enc_name`, `enc_password` (the owner's copies, AES-GCM under the vault key), `wrapped_vk_owner` (vault key under the account key), the share material of the current password generation (`pw_epoch`, `share_salt`, `verifier_hash` = SHA-256 of the verifier, `wrapped_vk_share`), the attempt counters (`failed_total`, `failed_ack` — the owner is warned while `failed_total − failed_ack > 10`; `failed_on_epoch` — at 20 the server sets `rotation_pending`, refuses attempts and revokes viewer sessions until the owner's browser rotates; `auto_rotated_at` — set by the rotation that cleared a pending one, until the owner dismisses the notice), `expires_at`, `max_expires_at`, `seq`, `bytes` | Ciphertext, wrapped keys and hashes only. `expires_at <= max_expires_at <= created_at + 168 h` (checks). `max_expires_at` = creation + `vault.maxLifetimeHours` at creation time, so lowering the setting never touches an existing vault. `seq` is the live-update sequence: +1 on every change, in the transaction that issues the `NOTIFY`. `bytes` = the ciphertext total of the items. Every owner query filters `owner_id` and `expires_at > now()`: an expired vault is absent everywhere |
| `vault_items` | One item: `vault_id` (→ `vaults`, cascade), `type` (`text` \| `file`), `position`, `rev` (optimistic revision; the ciphertext's AAD binds vault ID ‖ item id ‖ rev), `enc_payload` (text: AES-GCM of the Tiptap JSON; file: the manifest — name, type, size, chunk layout, file key, modification time and, since API 0.10 / web 0.11, the whole-file SHA-256 that proves a resumed upload is the same file; the server cannot read any of it), `bytes` (ciphertext stored: text, or manifest + received chunks); file-only (migration `00007`): `state` (`uploading` \| `ready`), `chunk_count`, `chunks_received` (bitmap, PostgreSQL `get_bit` numbering), `file_size` (declared plaintext size), `declared_bytes` (manifest + all chunks once complete) | The item id is chosen by the browser (its ciphertext is bound to it). Limits are checked with the vault row locked, so concurrent writes on any instance cannot pass them together; a new file counts what unfinished uploads still reserve (`declared_bytes − bytes`). The upload session is the row itself (no table of its own): any instance takes any chunk. Chunk bytes live in the S3-compatible chunk bucket (`[S3_PREFIX]chunks/<vault>/<item>/<index>`, staged first under `staging/`), never in the database; deleting the row (item, vault, account) removes its keys after the commit, and the vault retention job removes the keys of vaults and items with no row (`ExistingVaultIDs`, `ExistingItemIDs`, the latter served by the primary key). Partial index `vault_items_uploading_idx (created_at) WHERE state = 'uploading'` for the vault retention job, which deletes an upload that started, and last received a chunk (`updated_at`), more than 24 h ago |
| `job_schedules` | One row per retention job (migration `00008`, seeded): `job_key` (`vault-retention` \| `account-retention`), `paused_at`, `paused_by` | The pause switch of a job's schedule. A paused job inserts no scheduled run on any instance (and a scheduled run that finds it paused records "skipped"); "Run now" still runs it. Runs and their history are River's `river_job` rows: id (the run id), state, args `{trigger, requestedBy, correlationId}` (`{vaultRowId}` for `vault-expiry`), timestamps, errors, and metadata `output` = `{name, retentionDays, skipped, removed: {vaults, uploads, orphanFolders, stagingFiles, sessions, viewerSessions, viewerAttempts, viewerStreams, viewers, rateEvents, oidcStates, accounts, registrations}}`. Finished runs are kept 7 days, failed or cancelled ones 30 |
| `viewers` | One viewer without an account (migration `00006`): a random id issued by the server on the first `hello`, kept in the signed `zara_viewer` cookie (400 days), `first_seen_at` | No address, no name. Issuing is limited per client address (`viewer-issue`, 30/hour) |
| `viewer_attempts` | One password attempt: `vault_id` (cascade), `viewer_id` (cascade), `pw_epoch`, `succeeded`, `attempted_at` (the share clock) | Only failures count (partial index on failures). Per viewer and vault: 3 failures in a rolling 24 h, 30 s after each; decided under the vault's row lock (`LockShareVault`), so concurrent guesses on any instance never pass a limit. Never reset by a rotation |
| `viewer_sessions` | A viewer session after a correct verifier: `vault_id`, `viewer_id`, `pw_epoch`, `token_hash` (keyed hash of the `zara_share` cookie token), `expires_at` (= the vault's `max_expires_at`) | Valid only while the vault lives and `pw_epoch` is the vault's current one. Every rotation, manual or automatic, deletes the vault's rows |
| `viewer_streams` | One open viewer stream: `vault_id`, `session_id` (→ `viewer_sessions`, cascade), `seen_at` (refreshed every 20 s by the instance holding the stream) | "Viewing now" = rows seen in the last 50 s, so the count is right across instances and a crashed instance's streams drop out by themselves |

Migrations (schema creation, goose, River) run under a session-level advisory lock keyed on
`hashtextextended('zara/migrate/' || <schema>, 0)`, so instances of one schema starting together
migrate one at a time (instances of other schemas do not wait). No schema change in draft 10.

The "first account becomes SuperAdmin" decision runs in one transaction under the advisory lock
`7361001`, so simultaneous first registrations on any number of instances yield one SuperAdmin.
Every administration change that could remove an active `Global-ReadWrite` account (demote,
disable, delete) runs under the advisory lock `7361002` and re-counts the other active
administrators inside that transaction, so two such changes can never both succeed. Disabling an
account or resetting its password deletes its `sessions` rows in the same transaction; deleting it
cascades them. Deleting an account or resetting its password also deletes its `vaults` (and their
`vault_items`) in the same transaction, announcing `vault.gone` to open streams — after a reset
nothing wrapped under the old account key can be opened again (plan assumption A-4).

Retention (migration `00008` adds the indexes it scans: `vaults (expires_at)`, `viewer_sessions
(expires_at)`, `viewer_attempts (attempted_at)`, `viewer_streams (seen_at)`, `rate_events
(occurred_at)`, `users (COALESCE(last_sign_in_at, created_at))`): expired vaults are deleted with
their items and viewer rows (cascade) and `vault.gone`; uploads idle for 24 h; expired `sessions`
and `viewer_sessions`; `viewer_attempts` older than 48 h; `viewer_streams` not refreshed for 10
minutes; `viewers` with no attempt and no session left after 48 h; `rate_events` older than twice
the longest rate window (2 h); `oidc_states` past `expires_at`. Accounts not signed in for `accounts.retentionDays` (from creation if
never signed in) and registrations pending as long are deleted like an administrator's delete;
never an account whose role grants `Global-ReadWrite`. `users.last_sign_in_at` is set on every
sign-in, password or single sign-on (and at an SSO account's creation).

Each vault also has one `river_job` row of kind `vault-expiry`, args `{vaultRowId}` (the vault's
`id` — never the vault ID, tag or name; also the row's `unique_key`, over the waiting, scheduled,
running and retrying states), `scheduled_at` = the vault's `expires_at`. It is written in the
transaction that creates the vault, replaced (deleted, then inserted) in the transaction that
changes `expires_at`, and deleted in any transaction that deletes the vault (owner, account
deletion or reset, account job, hourly sweep). Its metadata `output` adds `outcome`
(`deleted` \| `gone` \| `notDue`). It is matched by `args->>'vaultRowId'` among the rows of its
kind in a pending state; their number is about the number of live vaults, so no extra index is
added. River's `river_job_kind` and state indexes narrow the delete.

Live updates use the NOTIFY channel `<DB_SCHEMA>.vault_events` (payload `{vaultId, seq, type,
itemId?}`), delivered on commit to every instance's listener; nothing about them is stored beyond
`vaults.seq`. A rotation bumps `seq` (`share.rotated`); the owner-only events `attempts.changed`,
`rotation.required` and `viewers.changed` carry the current `seq` without bumping it, and so does
`file.progress` (payload adds `progress: {received, chunkCount}`); a new file and its completion
bump `seq` (`item.upserted`).

The share-password clock (30-second wait, 24-hour window) is the database clock. In the e2e stack
only (`ZARA_E2E_TEST_CLOCK=enabled`), it is the database clock plus the `settings` row
`test.clockOffsetSeconds` the suite writes; no other environment reads that row.

```mermaid
erDiagram
    permissions {
        text code PK
        text description
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    roles {
        text code PK
        text name
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    role_permissions {
        text role_code PK, FK
        text permission_code PK, FK
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    users {
        uuid id PK
        text email
        text role_code FK
        text status
        text auth_method
        text auth_hash
        uuid oidc_provider_id FK
        text oidc_subject
        bytea kdf_salt
        jsonb kdf_params
        bytea wrapped_account_key
        boolean must_change_password
        text validated_by
        timestamptz validated_at
        timestamptz last_sign_in_at
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    sessions {
        uuid id PK
        uuid user_id FK
        bytea token_hash UK
        timestamptz expires_at
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    rate_events {
        bigint id PK
        text kind
        bytea key_hash
        timestamptz occurred_at
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    oidc_providers {
        uuid id PK
        text name
        text issuer
        text client_id
        bytea enc_client_secret
        boolean enabled
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    oidc_states {
        bytea state_hash PK
        uuid provider_id FK
        bytea nonce_hash
        bytea enc_pkce_verifier
        bytea browser_hash
        timestamptz expires_at
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    settings {
        text key PK
        jsonb value
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    job_schedules {
        text job_key PK
        timestamptz paused_at
        text paused_by
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    goose_db_version {
        integer id PK
        bigint version_id
        boolean is_applied
        timestamp tstamp
    }
    river_migration {
        text line PK
        bigint version PK
        timestamptz created_at
    }
    river_job {
        bigint id PK
        river_job_state state
        smallint attempt
        smallint max_attempts
        timestamptz attempted_at
        timestamptz created_at
        timestamptz finalized_at
        timestamptz scheduled_at
        smallint priority
        jsonb args
        text kind
        jsonb metadata
        text queue
        varchar_array tags
        bytea unique_key
        bit unique_states
    }
    river_queue {
        text name PK
        timestamptz created_at
        jsonb metadata
        timestamptz paused_at
        timestamptz updated_at
    }
    river_leader {
        text name PK
        timestamptz elected_at
        timestamptz expires_at
        text leader_id
    }
    river_notification {
        text topic
        text payload
    }
    vaults {
        uuid id PK
        uuid owner_id FK
        bytea tag UK
        bytea enc_vault_id
        bytea enc_name
        bytea wrapped_vk_owner
        timestamptz expires_at
        timestamptz max_expires_at
        bigint seq
        integer pw_epoch
        bytea share_salt
        bytea verifier_hash
        bytea wrapped_vk_share
        bytea enc_password
        integer failed_total
        integer failed_ack
        integer failed_on_epoch
        boolean rotation_pending
        timestamptz auto_rotated_at
        bigint bytes
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    vault_items {
        uuid id PK
        uuid vault_id FK
        text type
        integer position
        bigint rev
        bytea enc_payload
        text state
        integer chunk_count
        bytea chunks_received
        bigint file_size
        bigint declared_bytes
        bigint bytes
        timestamptz created_at
        text created_by
        timestamptz updated_at
        text updated_by
    }
    viewers {
        uuid id PK
        timestamptz first_seen_at
    }
    viewer_attempts {
        uuid id PK
        uuid vault_id FK
        uuid viewer_id FK
        integer pw_epoch
        boolean succeeded
        timestamptz attempted_at
    }
    viewer_sessions {
        uuid id PK
        uuid vault_id FK
        uuid viewer_id FK
        integer pw_epoch
        bytea token_hash UK
        timestamptz expires_at
    }
    viewer_streams {
        uuid id PK
        uuid vault_id FK
        uuid session_id FK
        timestamptz seen_at
    }
    river_queue ||--o{ river_job : "queue name"
    roles ||--o{ role_permissions : "grants"
    permissions ||--o{ role_permissions : "granted by"
    roles ||--o{ users : "role"
    users ||--o{ sessions : "signed in"
    oidc_providers ||--o{ users : "identity of"
    oidc_providers ||--o{ oidc_states : "handshakes"
    users ||--o{ vaults : "owns"
    vaults ||--o{ vault_items : "holds"
    vaults ||--o{ viewer_attempts : "attempted on"
    viewers ||--o{ viewer_attempts : "made"
    vaults ||--o{ viewer_sessions : "opened"
    viewers ||--o{ viewer_sessions : "holds"
    viewer_sessions ||--o{ viewer_streams : "streams"
```
