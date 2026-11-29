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
| `users` | One account. `auth_hash` = the server's Argon2id (PHC string) of the browser-derived auth key; `kdf_salt`, `kdf_params`, `wrapped_account_key` = what the browser needs to re-derive and unwrap its key | Never a password, passphrase or unwrapped key. `email` unique and lower-cased. Effective permissions come only from an `active` account's role |
| `sessions` | Server sessions: keyed hash (HMAC under `APP_SECRET`) of the cookie token, expiry 7 days sliding (refreshed at most once a minute) | Deleting a row ends the session on every instance |
| `rate_events` | `kind` (`register`, `sign-in-failure`, `prelogin`), keyed hash of the client address, time | Counted over a sliding window under an advisory lock per key; the address itself is never stored |
| `settings` | `instance.salt` (32 random bytes, base64url, created once by migration `00003`) | The UI-managed keys of plan section 9.1 arrive with the administration work |

The "first account becomes SuperAdmin" decision runs in one transaction under the advisory lock
`7361001`, so simultaneous first registrations on any number of instances yield one SuperAdmin.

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
        text email UK
        text role_code FK
        text status
        text auth_method
        text auth_hash
        uuid oidc_provider_id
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
    settings {
        text key PK
        jsonb value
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
    river_queue ||--o{ river_job : "queue name"
    roles ||--o{ role_permissions : "grants"
    permissions ||--o{ role_permissions : "granted by"
    roles ||--o{ users : "role"
    users ||--o{ sessions : "signed in"
```
