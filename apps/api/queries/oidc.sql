-- Single sign-on (plan sections 4, 5 and 6.1). Times come from the database clock, so every
-- instance agrees on when a handshake expires.

-- name: ListOidcProviders :many
SELECT * FROM oidc_providers ORDER BY created_at, id;

-- name: ListEnabledOidcProviders :many
SELECT id, name FROM oidc_providers WHERE enabled ORDER BY created_at, id;

-- name: GetOidcProvider :one
SELECT * FROM oidc_providers WHERE id = @id;

-- name: InsertOidcProvider :one
INSERT INTO oidc_providers (id, name, issuer, client_id, enc_client_secret, enabled, created_by, updated_by)
VALUES (@id, @name, @issuer, @client_id, @enc_client_secret, @enabled, @actor, @actor)
RETURNING *;

-- name: UpdateOidcProvider :one
UPDATE oidc_providers
SET name = @name, issuer = @issuer, client_id = @client_id, enc_client_secret = @enc_client_secret,
    enabled = @enabled, updated_at = now(), updated_by = @actor
WHERE id = @id
RETURNING *;

-- name: GetOidcProviderForUpdate :one
SELECT * FROM oidc_providers WHERE id = @id FOR UPDATE;

-- name: DeleteOidcProvider :exec
DELETE FROM oidc_providers WHERE id = @id;

-- name: CountOidcProviderAccounts :one
-- Accounts whose identity belongs to the provider: its issuer cannot change and it cannot be
-- removed while any exists (subjects are only unique within one issuer).
SELECT count(*) FROM users WHERE oidc_provider_id = @provider_id;

-- name: InsertOidcState :exec
INSERT INTO oidc_states (state_hash, provider_id, nonce_hash, enc_pkce_verifier, browser_hash, expires_at, created_by, updated_by)
VALUES (@state_hash, @provider_id, @nonce_hash, @enc_pkce_verifier, @browser_hash,
        now() + make_interval(secs => @lifetime_seconds::double precision), 'system', 'system');

-- name: ConsumeOidcState :one
-- Takes a handshake once: the row is deleted by the same statement that reads it, so a replayed
-- or concurrent callback (on any instance) finds nothing.
DELETE FROM oidc_states WHERE state_hash = @state_hash AND expires_at > now()
RETURNING *;

-- name: DeleteExpiredOidcStates :execrows
DELETE FROM oidc_states WHERE expires_at <= now();

-- name: GetOidcUser :one
SELECT * FROM users WHERE auth_method = 'oidc' AND oidc_provider_id = @provider_id AND oidc_subject = @subject;

-- name: InsertOidcUser :one
INSERT INTO users (
    id, email, role_code, status, auth_method, oidc_provider_id, oidc_subject,
    validated_by, validated_at, last_sign_in_at, created_by, updated_by
) VALUES (
    @id, @email, @role_code, @status, 'oidc', @provider_id, @subject,
    sqlc.narg(validated_by), sqlc.narg(validated_at), now(), @actor, @actor
)
RETURNING *;

-- name: SetFirstUserKeys :execrows
-- An SSO account's first encryption passphrase: allowed only while the account has no key yet.
UPDATE users
SET auth_hash = @auth_hash, kdf_salt = @kdf_salt, kdf_params = @kdf_params,
    wrapped_account_key = @wrapped_account_key, updated_at = now(), updated_by = @actor
WHERE id = @id AND auth_hash IS NULL AND wrapped_account_key IS NULL;
