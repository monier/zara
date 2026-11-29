-- Effective permissions — the ONE derivation (runner standards/iam-model.md → "Effective permissions
-- are computed ONE way"). Only an active account's role grants anything: pending and disabled
-- accounts hold no permission at all.

-- name: ListEffectivePermissions :many
SELECT rp.permission_code
FROM users u
JOIN role_permissions rp ON rp.role_code = u.role_code
WHERE u.id = @user_id AND u.status = 'active'
ORDER BY rp.permission_code;
