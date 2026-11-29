-- Retention jobs (plan section 9.2). The jobs themselves, their runs and their history live in
-- River's own tables (river_job, river_leader, …, created by rivermigrate in the same schema). This
-- table holds what River does not: whether an administrator paused a job's schedule. A paused job
-- inserts no scheduled run on any instance; "Run now" still runs it. One row per job, seeded here.
--
-- The indexes below serve the vault retention job's sweeps (every minute): expired vaults, expired
-- server and viewer sessions, old viewer attempts and rate events, and the account retention job's
-- scan of last sign-ins.

-- +goose Up
CREATE TABLE IF NOT EXISTS job_schedules (
    job_key    text PRIMARY KEY CHECK (job_key IN ('vault-retention', 'account-retention')),
    paused_at  timestamptz,
    paused_by  text,
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);

INSERT INTO job_schedules (job_key, created_by, updated_by) VALUES
    ('vault-retention', 'system', 'system'),
    ('account-retention', 'system', 'system')
ON CONFLICT (job_key) DO NOTHING;

CREATE INDEX IF NOT EXISTS vaults_expires_at_idx ON vaults (expires_at);
CREATE INDEX IF NOT EXISTS viewer_sessions_expires_at_idx ON viewer_sessions (expires_at);
CREATE INDEX IF NOT EXISTS viewer_attempts_attempted_at_idx ON viewer_attempts (attempted_at);
CREATE INDEX IF NOT EXISTS viewer_streams_seen_at_idx ON viewer_streams (seen_at);
CREATE INDEX IF NOT EXISTS rate_events_occurred_at_idx ON rate_events (occurred_at);
CREATE INDEX IF NOT EXISTS users_last_activity_idx ON users ((COALESCE(last_sign_in_at, created_at)));

-- +goose Down
DROP INDEX IF EXISTS users_last_activity_idx;
DROP INDEX IF EXISTS rate_events_occurred_at_idx;
DROP INDEX IF EXISTS viewer_streams_seen_at_idx;
DROP INDEX IF EXISTS viewer_attempts_attempted_at_idx;
DROP INDEX IF EXISTS viewer_sessions_expires_at_idx;
DROP INDEX IF EXISTS vaults_expires_at_idx;
DROP TABLE IF EXISTS job_schedules;
