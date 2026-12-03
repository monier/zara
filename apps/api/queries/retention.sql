-- Retention (plan section 9.2). Every decision uses the database clock, so instances agree, and
-- every delete re-checks its condition on the row it locks: a vault whose expiry an owner pushes
-- back at the same moment, an upload that receives a chunk, an account that signs in or is promoted
-- while the job runs — each is left alone.

-- name: DeleteExpiredVaults :many
-- One batch of expired vaults. Rows an owner's change holds locked are skipped (SKIP LOCKED) and
-- re-evaluated by the next batch or run; the outer condition is checked again on the locked row.
DELETE FROM vaults
WHERE id IN (
    SELECT c.id FROM vaults c WHERE c.expires_at <= now()
    ORDER BY c.expires_at, c.id
    LIMIT @batch_size::int
    FOR UPDATE SKIP LOCKED
)
  AND expires_at <= now()
RETURNING id, seq;

-- name: ListStaleUploads :many
-- File items of live vaults still uploading that started, and last received a chunk, more than
-- @idle_seconds ago (vault_items_uploading_idx narrows by start time).
SELECT i.id, i.vault_id
FROM vault_items i
JOIN vaults v ON v.id = i.vault_id
WHERE i.state = 'uploading'
  AND i.created_at < now() - make_interval(secs => @idle_seconds::double precision)
  AND i.updated_at < now() - make_interval(secs => @idle_seconds::double precision)
  AND v.expires_at > now()
ORDER BY i.created_at, i.id
LIMIT @batch_size::int;

-- name: LockLiveVault :one
-- Takes a live vault's row lock (the lock every owner change takes) without an owner check.
SELECT id, owner_id FROM vaults WHERE id = @id AND expires_at > now() FOR UPDATE;

-- name: DeleteStaleUpload :one
-- Deletes the upload only if it is still unfinished and still idle under the vault's lock.
DELETE FROM vault_items
WHERE id = @id AND vault_id = @vault_id AND state = 'uploading'
  AND created_at < now() - make_interval(secs => @idle_seconds::double precision)
  AND updated_at < now() - make_interval(secs => @idle_seconds::double precision)
RETURNING bytes;

-- name: ExistingVaultIDs :many
-- Which of @ids still have a vault row (expired or not): the others' stored chunks are orphans.
SELECT id FROM vaults WHERE id = ANY(@ids::uuid[]);

-- name: ExistingItemIDs :many
-- Which of @ids are still items of vault @vault_id: the others' stored chunks are orphans.
-- Served by the primary key of vault_items (id), one probe per id.
SELECT id FROM vault_items WHERE vault_id = @vault_id AND id = ANY(@ids::uuid[]);

-- name: DeleteExpiredSessions :execrows
DELETE FROM sessions WHERE expires_at <= now();

-- name: DeleteExpiredViewerSessions :execrows
DELETE FROM viewer_sessions WHERE expires_at <= now();

-- name: DeleteOldViewerAttempts :execrows
-- Attempts older than every window that reads them (the rolling 24 hours, with a margin).
DELETE FROM viewer_attempts WHERE attempted_at < now() - make_interval(secs => @older_than_seconds::double precision);

-- name: DeleteStaleViewerStreams :execrows
-- "Viewing now" rows a crashed instance never closed (an open stream refreshes its row every 20 s).
DELETE FROM viewer_streams WHERE seen_at < now() - make_interval(secs => @older_than_seconds::double precision);

-- name: DeleteIdleViewers :execrows
-- Viewer identifiers with no attempt and no session left: a browser still holding the cookie is
-- simply issued a new identifier at its next hello.
DELETE FROM viewers v
WHERE v.first_seen_at < now() - make_interval(secs => @older_than_seconds::double precision)
  AND NOT EXISTS (SELECT 1 FROM viewer_attempts a WHERE a.viewer_id = v.id)
  AND NOT EXISTS (SELECT 1 FROM viewer_sessions s WHERE s.viewer_id = v.id);

-- name: DeleteOldRateEvents :execrows
-- Rate events older than the longest rate window (with a margin) can no longer count.
DELETE FROM rate_events WHERE occurred_at < now() - make_interval(secs => @older_than_seconds::double precision);

-- name: ListRetainedAccountCandidates :many
-- Accounts past the retention period: active or disabled ones whose last sign-in (or creation, if
-- they never signed in) is older than @retention_days, and registrations still pending after that
-- time. Never an account whose role grants Global-ReadWrite (checked through the permission).
SELECT u.id
FROM users u
WHERE ((u.status IN ('active', 'disabled')
        AND COALESCE(u.last_sign_in_at, u.created_at) < now() - make_interval(days => @retention_days::int))
    OR (u.status = 'pending' AND u.created_at < now() - make_interval(days => @retention_days::int)))
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp
                  WHERE rp.role_code = u.role_code AND rp.permission_code = 'Global-ReadWrite')
ORDER BY u.id
LIMIT @batch_size::int;

-- name: RetainedAccountStatus :one
-- The same condition for one account, read after its row is locked (GetUserByIDForUpdate), in a
-- statement of its own so it sees whatever committed before the lock was granted: a sign-in or a
-- promotion in the meantime takes the account out of the job's reach.
SELECT u.status
FROM users u
WHERE u.id = @id
  AND ((u.status IN ('active', 'disabled')
        AND COALESCE(u.last_sign_in_at, u.created_at) < now() - make_interval(days => @retention_days::int))
    OR (u.status = 'pending' AND u.created_at < now() - make_interval(days => @retention_days::int)))
  AND NOT EXISTS (SELECT 1 FROM role_permissions rp
                  WHERE rp.role_code = u.role_code AND rp.permission_code = 'Global-ReadWrite');

-- name: LockVaultForExpiry :one
-- The vault a per-vault expiry job is about, under its row lock (the lock every owner change
-- takes), with the database clock: the job decides on what is committed, not on its schedule.
SELECT id, seq, expires_at, now()::timestamptz AS db_now FROM vaults WHERE id = @id FOR UPDATE;

-- name: DeleteExpiredVault :one
-- Deletes one vault whose expiry has passed (re-checked on the locked row).
DELETE FROM vaults WHERE id = @id AND expires_at <= now() RETURNING id, seq;

-- name: ListVaultExpiries :many
-- Every vault (expired or not) with its expiry, by row id, a page at a time: the startup backfill
-- of per-vault expiry jobs (vaults_pkey serves the order).
SELECT id, expires_at FROM vaults WHERE id > @after ORDER BY id LIMIT @batch_size::int;
