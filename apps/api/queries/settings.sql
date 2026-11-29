-- Instance settings.

-- name: GetSetting :one
SELECT value FROM settings WHERE key = @key;
