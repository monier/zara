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
-- The password account with this email. SSO accounts are never found by email (plan section 6.1).
SELECT * FROM users WHERE email = @email AND auth_method = 'password';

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

-- name: LockAdministratorGuard :exec
-- Serialises every change that could remove an active Global-ReadWrite account (demote, disable,
-- delete) inside the caller's transaction, so two such changes cannot both pass the "is another
-- administrator left?" check (plan section 5, administration guards).
SELECT pg_advisory_xact_lock(7361002);

-- name: CountOtherActiveAdministrators :one
-- Active accounts other than @id whose role grants Global-ReadWrite.
SELECT count(*) FROM users u
WHERE u.status = 'active' AND u.id <> @id
  AND EXISTS (SELECT 1 FROM role_permissions rp
              WHERE rp.role_code = u.role_code AND rp.permission_code = 'Global-ReadWrite');

-- name: CountActiveAdministrators :one
SELECT count(*) FROM users u
WHERE u.status = 'active'
  AND EXISTS (SELECT 1 FROM role_permissions rp
              WHERE rp.role_code = u.role_code AND rp.permission_code = 'Global-ReadWrite');

-- name: RoleGrants :one
-- Whether @role_code grants @permission_code.
SELECT EXISTS (SELECT 1 FROM role_permissions
               WHERE role_code = @role_code AND permission_code = @permission_code) AS grants;

-- name: GetUserByIDForUpdate :one
SELECT * FROM users WHERE id = @id FOR UPDATE;

-- name: InsertAdministeredUser :one
-- An account created by an administrator: active at once, with key material computed in the
-- administrator's browser from a temporary password the server never sees.
INSERT INTO users (
    id, email, role_code, status, auth_method, auth_hash, kdf_salt, kdf_params, wrapped_account_key,
    must_change_password, validated_by, validated_at, created_by, updated_by
) VALUES (
    @id, @email, @role_code, 'active', 'password', @auth_hash, @kdf_salt, @kdf_params, @wrapped_account_key,
    true, @actor::text, now(), @actor::text, @actor::text
)
RETURNING *;

-- name: UpdateUserProfile :one
UPDATE users
SET email = @email, role_code = @role_code, status = @status, updated_at = now(), updated_by = @actor
WHERE id = @id
RETURNING *;

-- name: ApproveUser :one
UPDATE users
SET status = 'active', validated_by = @actor::text, validated_at = now(), updated_at = now(), updated_by = @actor::text
WHERE id = @id AND status = 'pending'
RETURNING *;

-- name: ResetUserKeys :one
-- A reset by an administrator: new key material from a temporary password, to be changed at the
-- next sign-in. The old account key is gone, so nothing wrapped under it can be opened again.
UPDATE users
SET auth_hash = @auth_hash, kdf_salt = @kdf_salt, kdf_params = @kdf_params,
    wrapped_account_key = @wrapped_account_key, must_change_password = true,
    updated_at = now(), updated_by = @actor
WHERE id = @id
RETURNING *;

-- name: DeleteUser :exec
DELETE FROM users WHERE id = @id;
