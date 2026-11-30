-- Single sign-on (plan sections 4, 5 and 6.1): OpenID Connect providers managed by Global-ReadWrite,
-- the single-use handshakes of the authorisation-code flow, and the identity of an SSO account —
-- (provider, subject), never the email.
--
-- oidc_providers.enc_client_secret is AES-256-GCM under a key derived from APP_SECRET (write-only:
-- no route returns it). oidc_states keeps only keyed hashes of the state, the nonce and the
-- browser binding, and the PKCE verifier sealed under APP_SECRET; a row is consumed once by the
-- callback (on any instance) and swept by the vault retention job after expires_at.
--
-- users: the email stays informational for SSO accounts and is unique among password accounts
-- only, so an SSO identity whose email equals a password account's can never take that account.
-- Idempotent: objects are created only if absent.

-- +goose Up
CREATE TABLE IF NOT EXISTS oidc_providers (
    id                uuid PRIMARY KEY,
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    issuer            text NOT NULL CHECK (length(issuer) BETWEEN 1 AND 300),
    client_id         text NOT NULL CHECK (length(client_id) BETWEEN 1 AND 255),
    enc_client_secret bytea,
    enabled           boolean NOT NULL DEFAULT true,
    created_at        timestamptz NOT NULL DEFAULT now(),
    created_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    updated_by        text NOT NULL
);

CREATE TABLE IF NOT EXISTS oidc_states (
    state_hash        bytea PRIMARY KEY,
    provider_id       uuid NOT NULL REFERENCES oidc_providers (id) ON DELETE CASCADE,
    nonce_hash        bytea NOT NULL,
    enc_pkce_verifier bytea NOT NULL,
    browser_hash      bytea NOT NULL,
    expires_at        timestamptz NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    created_by        text NOT NULL,
    updated_at        timestamptz NOT NULL DEFAULT now(),
    updated_by        text NOT NULL
);
CREATE INDEX IF NOT EXISTS oidc_states_expires_at_idx ON oidc_states (expires_at);

-- +goose StatementBegin
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_oidc_provider_fkey') THEN
        ALTER TABLE users ADD CONSTRAINT users_oidc_provider_fkey
            FOREIGN KEY (oidc_provider_id) REFERENCES oidc_providers (id);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'users_oidc_identity_check') THEN
        ALTER TABLE users ADD CONSTRAINT users_oidc_identity_check CHECK (
            (auth_method = 'oidc' AND oidc_provider_id IS NOT NULL AND oidc_subject IS NOT NULL)
            OR (auth_method = 'password' AND oidc_provider_id IS NULL AND oidc_subject IS NULL));
    END IF;
END
$$;
-- +goose StatementEnd

DROP INDEX IF EXISTS users_email_key;
CREATE UNIQUE INDEX IF NOT EXISTS users_password_email_key ON users (email) WHERE auth_method = 'password';
CREATE UNIQUE INDEX IF NOT EXISTS users_oidc_identity_key ON users (oidc_provider_id, oidc_subject) WHERE auth_method = 'oidc';
CREATE INDEX IF NOT EXISTS users_email_idx ON users (email);

-- +goose Down
DROP INDEX IF EXISTS users_email_idx;
DROP INDEX IF EXISTS users_oidc_identity_key;
DROP INDEX IF EXISTS users_password_email_key;
DELETE FROM users WHERE auth_method = 'oidc';
CREATE UNIQUE INDEX IF NOT EXISTS users_email_key ON users (email);
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_oidc_identity_check;
ALTER TABLE users DROP CONSTRAINT IF EXISTS users_oidc_provider_fkey;
DROP TABLE IF EXISTS oidc_states;
DROP TABLE IF EXISTS oidc_providers;
