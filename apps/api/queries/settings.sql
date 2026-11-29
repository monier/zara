-- Instance settings.

-- name: GetSetting :one
SELECT value FROM settings WHERE key = @key;

-- name: ListSettings :many
SELECT key, value FROM settings WHERE key = ANY(@keys::text[]);

-- name: UpsertSetting :exec
INSERT INTO settings (key, value, created_by, updated_by) VALUES (@key, @value, @actor, @actor)
ON CONFLICT (key) DO UPDATE
    SET value = EXCLUDED.value, updated_at = now(), updated_by = EXCLUDED.updated_by
    WHERE settings.value IS DISTINCT FROM EXCLUDED.value;
