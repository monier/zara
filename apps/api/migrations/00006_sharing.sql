-- Sharing (plan sections 4, 6.2 and 7). A viewer has no account: the server issues a random
-- identifier on the first hello (kept in a signed cookie) and counts failed password attempts per
-- viewer and vault here, never in process memory. A correct verifier opens a viewer session bound
-- to the vault's current password generation (pw_epoch); a rotation deletes the vault's sessions.
--
-- viewer_streams holds one short-lived row per open viewer stream, refreshed while it is open:
-- "Viewing now" is the count of fresh rows, so it is right across instances (plan section 7).
-- Nothing here holds a vault ID, a password, a verifier or a token in clear: session tokens are
-- stored as keyed hashes.

-- +goose Up
CREATE TABLE IF NOT EXISTS viewers (
    id            uuid PRIMARY KEY,
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    created_at    timestamptz NOT NULL DEFAULT now(),
    created_by    text NOT NULL,
    updated_at    timestamptz NOT NULL DEFAULT now(),
    updated_by    text NOT NULL
);

CREATE TABLE IF NOT EXISTS viewer_attempts (
    id           uuid PRIMARY KEY,
    vault_id     uuid NOT NULL REFERENCES vaults (id) ON DELETE CASCADE,
    viewer_id    uuid NOT NULL REFERENCES viewers (id) ON DELETE CASCADE,
    pw_epoch     integer NOT NULL,
    succeeded    boolean NOT NULL,
    attempted_at timestamptz NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    created_by   text NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    updated_by   text NOT NULL
);
CREATE INDEX IF NOT EXISTS viewer_attempts_failures_idx
    ON viewer_attempts (vault_id, viewer_id, attempted_at) WHERE NOT succeeded;

CREATE TABLE IF NOT EXISTS viewer_sessions (
    id         uuid PRIMARY KEY,
    vault_id   uuid NOT NULL REFERENCES vaults (id) ON DELETE CASCADE,
    viewer_id  uuid NOT NULL REFERENCES viewers (id) ON DELETE CASCADE,
    pw_epoch   integer NOT NULL,
    token_hash bytea NOT NULL CHECK (length(token_hash) = 32),
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS viewer_sessions_token_hash_key ON viewer_sessions (token_hash);
CREATE INDEX IF NOT EXISTS viewer_sessions_vault_id_idx ON viewer_sessions (vault_id);

CREATE TABLE IF NOT EXISTS viewer_streams (
    id         uuid PRIMARY KEY,
    vault_id   uuid NOT NULL REFERENCES vaults (id) ON DELETE CASCADE,
    session_id uuid NOT NULL REFERENCES viewer_sessions (id) ON DELETE CASCADE,
    seen_at    timestamptz NOT NULL DEFAULT now(),
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);
CREATE INDEX IF NOT EXISTS viewer_streams_vault_id_idx ON viewer_streams (vault_id, seen_at);

-- +goose Down
DROP TABLE IF EXISTS viewer_streams;
DROP TABLE IF EXISTS viewer_sessions;
DROP TABLE IF EXISTS viewer_attempts;
DROP TABLE IF EXISTS viewers;
