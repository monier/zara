-- Server sessions: seven days, sliding; the token's keyed hash is the only stored form. Times come
-- from the database clock, so every instance agrees on expiry.

-- name: InsertSession :one
INSERT INTO sessions (user_id, token_hash, expires_at, created_by, updated_by)
SELECT u.id, @token_hash, now() + make_interval(secs => @lifetime_seconds::double precision), u.id::text, u.id::text
FROM users u WHERE u.id = @user_id
RETURNING id, expires_at;

-- name: GetActiveSession :one
SELECT s.id AS session_id, s.expires_at, s.updated_at AS session_updated_at, u.*
FROM sessions s
JOIN users u ON u.id = s.user_id
WHERE s.token_hash = @token_hash AND s.expires_at > now();

-- name: SlideSession :one
-- Pushes expiry to now + lifetime, at most once per refresh interval (fewer writes per request).
UPDATE sessions
SET expires_at = now() + make_interval(secs => @lifetime_seconds::double precision),
    updated_at = now(), updated_by = user_id::text
WHERE id = @id AND updated_at < now() - make_interval(secs => @refresh_after_seconds::double precision)
RETURNING expires_at;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE id = @id;

-- name: DeleteOtherSessions :exec
DELETE FROM sessions WHERE user_id = @user_id AND id <> @keep_id;

-- name: DeleteUserSessions :exec
-- Revokes every session of an account at once (disable, reset), on every instance.
DELETE FROM sessions WHERE user_id = @user_id;
