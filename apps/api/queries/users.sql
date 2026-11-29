-- Accounts (plan sections 4 and 6.1).

-- name: AnyUserExists :one
SELECT EXISTS (SELECT 1 FROM users) AS exists;

-- name: LockFirstAccountDecision :exec
-- Serialises registrations inside the caller's transaction, so "is this the first account?" and the
-- insert that acts on the answer cannot interleave between two instances (plan section 6.1).
SELECT pg_advisory_xact_lock(7361001);

-- name: InsertPasswordUser :one
INSERT INTO users (
    id, email, role_code, status, auth_method, auth_hash, kdf_salt, kdf_params, wrapped_account_key,
    validated_by, validated_at, created_by, updated_by
) VALUES (
    @id, @email, @role_code, @status, 'password', @auth_hash, @kdf_salt, @kdf_params, @wrapped_account_key,
    sqlc.narg(validated_by), sqlc.narg(validated_at), @actor, @actor
)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE email = @email;

-- name: GetUserByID :one
SELECT * FROM users WHERE id = @id;

-- name: RecordSignIn :exec
UPDATE users SET last_sign_in_at = now() WHERE id = @id;

-- name: UpdateUserKeys :exec
-- Password or passphrase change: the account key is re-wrapped in the browser; nothing else changes.
UPDATE users
SET auth_hash = @auth_hash, kdf_salt = @kdf_salt, kdf_params = @kdf_params,
    wrapped_account_key = @wrapped_account_key, must_change_password = false,
    updated_at = now(), updated_by = @actor
WHERE id = @id;

-- name: CountUsers :one
SELECT count(*) FROM users WHERE (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status)::text);

-- name: ListUsers :many
SELECT * FROM users
WHERE (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status)::text)
ORDER BY (status = 'pending') DESC, created_at, id
OFFSET @skip LIMIT @take;
