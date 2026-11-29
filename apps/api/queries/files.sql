-- File items and their chunks (plan sections 3.4, 4 and 5). Chunk bytes live in the blob store;
-- these rows hold the upload state: the received-chunk bitmap and the byte counters.

-- name: InsertFileItem :one
-- A file item in state 'uploading' with an all-zero bitmap; bytes counts the manifest only.
INSERT INTO vault_items (
    id, vault_id, type, position, rev, enc_payload, state, chunk_count, chunks_received, file_size,
    declared_bytes, bytes, created_by, updated_by
) VALUES (
    @id, @vault_id, 'file', @position, 1, @enc_payload, 'uploading', @chunk_count,
    @chunks_received, @file_size, @declared_bytes, @bytes,
    @actor::text, @actor::text
)
RETURNING *;

-- name: ReservedUploadBytes :one
-- What unfinished uploads of a vault will still add: counted against limits.vaultBytes when a
-- new file starts, so two uploads cannot together promise more than the vault may hold.
SELECT COALESCE(sum(declared_bytes - bytes), 0)::bigint AS reserved
FROM vault_items WHERE vault_id = @vault_id AND state = 'uploading';

-- name: GetOwnerFileItem :one
-- A file item of a live vault of the owner, with the vault's stored total (no lock: the checks
-- made before a chunk body is read; they are made again under the vault lock).
SELECT i.*, v.bytes AS vault_bytes
FROM vault_items i
JOIN vaults v ON v.id = i.vault_id
WHERE i.id = @id AND i.vault_id = @vault_id AND i.type = 'file'
  AND v.owner_id = @owner_id AND v.expires_at > now();

-- name: GetFileItemForUpdate :one
SELECT * FROM vault_items WHERE id = @id AND vault_id = @vault_id AND type = 'file' FOR UPDATE;

-- name: MarkChunkReceived :one
UPDATE vault_items
SET chunks_received = set_bit(chunks_received, @chunk_index::int, 1), bytes = bytes + @size::bigint,
    updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING *;

-- name: AddVaultBytes :one
-- A received chunk: the vault's stored total grows, seq does not move (file.progress is not a
-- change a client must reload for).
UPDATE vaults SET bytes = bytes + @size::bigint, updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING seq, bytes;

-- name: MarkFileReady :one
UPDATE vault_items SET state = 'ready', updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING *;

-- name: GetSharedFileItem :one
-- A complete file item of the vault a viewer session is bound to (the session is re-checked in
-- the same statement: live vault, current password generation).
SELECT i.*
FROM vault_items i
JOIN viewer_sessions s ON s.vault_id = i.vault_id
JOIN vaults v ON v.id = i.vault_id
WHERE s.id = @session_id AND i.id = @id AND i.type = 'file' AND i.state = 'ready'
  AND s.expires_at > now() AND v.expires_at > now() AND s.pw_epoch = v.pw_epoch;
