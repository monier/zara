-- Sharing (plan sections 5, 6.2 and 7). A vault is found by its tag only, and an expired vault is
-- absent (expires_at > now(), the database clock). Attempt windows use the share clock the
-- service passes in (@now): the database clock in production.

-- name: DatabaseNow :one
SELECT now()::timestamptz AS now;

-- name: TestClockNow :one
-- e2e only (the API's ZARA_E2E_TEST_CLOCK flag): the database clock moved by an offset the e2e
-- suite writes. Never read when the flag is off.
SELECT (now() + make_interval(secs => COALESCE(
    (SELECT (value #>> '{}')::double precision FROM settings WHERE key = 'test.clockOffsetSeconds'), 0
)))::timestamptz AS now;

-- name: InsertViewer :exec
INSERT INTO viewers (id, created_by, updated_by) VALUES (@id, 'viewer', 'viewer');

-- name: ViewerExists :one
SELECT EXISTS (SELECT 1 FROM viewers WHERE id = @id) AS present;

-- name: GetShareVault :one
SELECT * FROM vaults WHERE tag = @tag AND expires_at > now();

-- name: LockShareVault :one
-- One row lock per vault: concurrent attempts on any instance are decided one after the other.
SELECT * FROM vaults WHERE tag = @tag AND expires_at > now() FOR UPDATE;

-- name: ListViewerFailures :many
-- The viewer's failed attempts on the vault inside the rolling window, oldest first.
SELECT attempted_at FROM viewer_attempts
WHERE vault_id = @vault_id AND viewer_id = @viewer_id AND NOT succeeded AND attempted_at > @since
ORDER BY attempted_at;

-- name: InsertViewerAttempt :exec
INSERT INTO viewer_attempts (id, vault_id, viewer_id, pw_epoch, succeeded, attempted_at, created_by, updated_by)
VALUES (@id, @vault_id, @viewer_id, @pw_epoch, @succeeded, @attempted_at, 'viewer', 'viewer');

-- name: RecordShareFailure :one
-- Counts one failed attempt; at @rotate_at failures on the current password the vault waits for
-- its owner's browser to rotate it (the server never knows a password to rotate to).
UPDATE vaults
SET failed_total = failed_total + 1,
    failed_on_epoch = failed_on_epoch + 1,
    rotation_pending = rotation_pending OR failed_on_epoch + 1 >= @rotate_at::int,
    updated_at = now(), updated_by = 'viewer'
WHERE id = @id
RETURNING failed_total, failed_on_epoch, rotation_pending, seq;

-- name: InsertViewerSession :exec
INSERT INTO viewer_sessions (id, vault_id, viewer_id, pw_epoch, token_hash, expires_at, created_by, updated_by)
VALUES (@id, @vault_id, @viewer_id, @pw_epoch, @token_hash, @expires_at, 'viewer', 'viewer');

-- name: GetViewerSession :one
-- A session counts only while its vault lives and its password generation is the current one.
SELECT s.id AS session_id, s.viewer_id, v.id AS vault_id
FROM viewer_sessions s
JOIN vaults v ON v.id = s.vault_id
WHERE s.token_hash = @token_hash AND v.tag = @tag
  AND s.expires_at > now() AND v.expires_at > now() AND s.pw_epoch = v.pw_epoch;

-- name: DeleteVaultViewerSessions :exec
DELETE FROM viewer_sessions WHERE vault_id = @vault_id;

-- name: ShareStreamState :one
-- What an open viewer stream re-checks: the vault lives and the session is still valid.
SELECT v.seq
FROM viewer_sessions s
JOIN vaults v ON v.id = s.vault_id
WHERE s.id = @session_id AND s.expires_at > now() AND v.expires_at > now() AND s.pw_epoch = v.pw_epoch;

-- name: VaultSeq :one
SELECT seq FROM vaults WHERE id = @id;

-- name: InsertViewerStream :exec
INSERT INTO viewer_streams (id, vault_id, session_id, created_by, updated_by)
VALUES (@id, @vault_id, @session_id, 'viewer', 'viewer');

-- name: TouchViewerStream :exec
UPDATE viewer_streams SET seen_at = now(), updated_at = now() WHERE id = @id;

-- name: DeleteViewerStream :exec
DELETE FROM viewer_streams WHERE id = @id;

-- name: CountViewerStreams :one
SELECT count(*)::int AS n FROM viewer_streams
WHERE vault_id = @vault_id AND seen_at > now() - make_interval(secs => @fresh_seconds::double precision);

-- name: RotateShare :one
-- A new password generation: new salt, verifier and wrapped key; the vault key and the content
-- stay (plan section 3.2). auto_rotated_at records a rotation that cleared a pending automatic one.
UPDATE vaults
SET share_salt = @share_salt, verifier_hash = @verifier_hash, wrapped_vk_share = @wrapped_vk_share,
    enc_password = @enc_password, pw_epoch = pw_epoch + 1, failed_on_epoch = 0,
    auto_rotated_at = CASE WHEN rotation_pending THEN now() ELSE NULL END,
    rotation_pending = false, seq = seq + 1, updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING *;

-- name: AckFailures :one
UPDATE vaults SET failed_ack = failed_total, updated_at = now(), updated_by = @actor::text
WHERE id = @id RETURNING *;

-- name: AckAutoRotation :one
UPDATE vaults SET auto_rotated_at = NULL, updated_at = now(), updated_by = @actor::text
WHERE id = @id RETURNING *;

-- name: GetVaultByID :one
SELECT * FROM vaults WHERE id = @id AND expires_at > now();
