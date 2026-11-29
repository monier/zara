# Database Models

<!-- Update this file whenever a model or schema changes in any app.
     Add one erDiagram block per database. -->

## zara (PostgreSQL, owned by `apps/api`, schema `DB_SCHEMA` = `zara`)

No application table exists yet: the first ones (permissions, roles, users, sessions, rate events)
arrive with the registration work, each with the audit columns `created_at`, `created_by`,
`updated_at`, `updated_by`. The tables below are owned by libraries — goose's version table and
River's job store — and keep the shape those libraries define (no audit columns).

```mermaid
erDiagram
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
```
