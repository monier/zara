-- Accounts and access (plan sections 4 and 6.1, deviation D-3): the permission codes, the two seeded
-- roles and their links, users, server sessions and the database-backed rate-limit events.
-- Idempotent: every object is created only if absent and every seed is an upsert that leaves an
-- unchanged row (and its audit columns) untouched. Only referential data is seeded — never a user.

-- +goose Up
CREATE TABLE IF NOT EXISTS permissions (
    code        text PRIMARY KEY,
    description text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  text NOT NULL
);

INSERT INTO permissions (code, description, created_by, updated_by) VALUES
    ('Global-ReadWrite', 'Every operation, administration included', 'system', 'system'),
    ('Vault-Read', 'Read your own vaults', 'system', 'system'),
    ('Vault-Write', 'Create, change and delete your own vaults', 'system', 'system')
ON CONFLICT (code) DO UPDATE
    SET description = EXCLUDED.description, updated_at = now(), updated_by = 'system'
    WHERE permissions.description IS DISTINCT FROM EXCLUDED.description;

CREATE TABLE IF NOT EXISTS roles (
    code       text PRIMARY KEY,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);

INSERT INTO roles (code, name, created_by, updated_by) VALUES
    ('SuperAdmin', 'Super administrator', 'system', 'system'),
    ('Standard', 'Standard', 'system', 'system')
ON CONFLICT (code) DO UPDATE
    SET name = EXCLUDED.name, updated_at = now(), updated_by = 'system'
    WHERE roles.name IS DISTINCT FROM EXCLUDED.name;

CREATE TABLE IF NOT EXISTS role_permissions (
    role_code       text NOT NULL REFERENCES roles (code),
    permission_code text NOT NULL REFERENCES permissions (code),
    created_at      timestamptz NOT NULL DEFAULT now(),
    created_by      text NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    updated_by      text NOT NULL,
    PRIMARY KEY (role_code, permission_code)
);

INSERT INTO role_permissions (role_code, permission_code, created_by, updated_by) VALUES
    ('SuperAdmin', 'Global-ReadWrite', 'system', 'system'),
    ('Standard', 'Vault-Read', 'system', 'system'),
    ('Standard', 'Vault-Write', 'system', 'system')
ON CONFLICT (role_code, permission_code) DO NOTHING;

-- One row per account. The server never holds a password, a passphrase or an unwrapped key:
-- auth_hash is the server's own Argon2id of the browser-derived auth key, kdf_salt / kdf_params let
-- the browser re-derive its keys, and wrapped_account_key is AES-GCM(KEK, UK) (plan section 3.1).
CREATE TABLE IF NOT EXISTS users (
    id                   uuid PRIMARY KEY,
    email                text NOT NULL CHECK (email = lower(email)),
    role_code            text NOT NULL REFERENCES roles (code),
    status               text NOT NULL CHECK (status IN ('pending', 'active', 'disabled')),
    auth_method          text NOT NULL CHECK (auth_method IN ('password', 'oidc')),
    auth_hash            text,
    oidc_provider_id     uuid,
    oidc_subject         text,
    kdf_salt             bytea,
    kdf_params           jsonb,
    wrapped_account_key  bytea,
    must_change_password boolean NOT NULL DEFAULT false,
    validated_by         text,
    validated_at         timestamptz,
    last_sign_in_at      timestamptz,
    created_at           timestamptz NOT NULL DEFAULT now(),
    created_by           text NOT NULL,
    updated_at           timestamptz NOT NULL DEFAULT now(),
    updated_by           text NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS users_email_key ON users (email);
CREATE INDEX IF NOT EXISTS users_status_idx ON users (status);

-- Server sessions: the cookie carries a random token; only its keyed hash is stored. Seven days,
-- sliding. Deleting a row ends the session on every instance at once.
CREATE TABLE IF NOT EXISTS sessions (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    token_hash bytea NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    created_by text NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    updated_by text NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS sessions_token_hash_key ON sessions (token_hash);
CREATE INDEX IF NOT EXISTS sessions_user_id_idx ON sessions (user_id);
CREATE INDEX IF NOT EXISTS sessions_expires_at_idx ON sessions (expires_at);

-- Rate-limit events (registration, sign-in, …), counted per kind and keyed hash of the client
-- address over a sliding window. Insert-only; the retention job (draft 8) removes old rows.
CREATE TABLE IF NOT EXISTS rate_events (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind        text NOT NULL,
    key_hash    bytea NOT NULL,
    occurred_at timestamptz NOT NULL DEFAULT now(),
    created_at  timestamptz NOT NULL DEFAULT now(),
    created_by  text NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    updated_by  text NOT NULL
);
CREATE INDEX IF NOT EXISTS rate_events_lookup_idx ON rate_events (kind, key_hash, occurred_at);

-- +goose Down
DROP TABLE IF EXISTS rate_events;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS users;
DROP TABLE IF EXISTS role_permissions;
DROP TABLE IF EXISTS roles;
DROP TABLE IF EXISTS permissions;
