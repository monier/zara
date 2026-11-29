-- Vaults and items (plan sections 4, 5 and 7). Every owner query is scoped by owner_id and treats
-- an expired vault as absent (expires_at > now(), the database clock, so instances agree).

-- name: InsertVault :one
-- A new vault with its full share material; its life and its ceiling start at the database clock.
INSERT INTO vaults (
    id, owner_id, tag, enc_vault_id, enc_name, wrapped_vk_owner, expires_at, max_expires_at,
    share_salt, verifier_hash, wrapped_vk_share, enc_password, created_by, updated_by
) VALUES (
    @id, @owner_id, @tag, @enc_vault_id, @enc_name, @wrapped_vk_owner,
    now() + make_interval(hours => @lifetime_hours::int),
    now() + make_interval(hours => @max_lifetime_hours::int),
    @share_salt, @verifier_hash, @wrapped_vk_share, @enc_password, @actor::text, @actor::text
)
RETURNING *;

-- name: ListOwnerVaults :many
SELECT v.*, (SELECT count(*) FROM vault_items i WHERE i.vault_id = v.id)::bigint AS item_count
FROM vaults v
WHERE v.owner_id = @owner_id AND v.expires_at > now()
ORDER BY v.created_at DESC, v.id;

-- name: GetOwnerVault :one
SELECT * FROM vaults WHERE id = @id AND owner_id = @owner_id AND expires_at > now();

-- name: LockOwnerVault :one
-- Locks a live vault of the owner for a change; db_now is the database clock of the decision.
SELECT v.*, now()::timestamptz AS db_now
FROM vaults v
WHERE v.id = @id AND v.owner_id = @owner_id AND v.expires_at > now()
FOR UPDATE;

-- name: UpdateVaultMeta :one
UPDATE vaults
SET enc_name = @enc_name, expires_at = @expires_at, seq = seq + 1, updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING *;

-- name: BumpVault :one
-- Records a change of the vault's items: the next seq and the new ciphertext total.
UPDATE vaults
SET seq = seq + 1, bytes = bytes + @bytes_delta::bigint, updated_at = now(), updated_by = @actor::text
WHERE id = @id
RETURNING seq, bytes;

-- name: DeleteOwnerVault :one
DELETE FROM vaults WHERE id = @id AND owner_id = @owner_id AND expires_at > now()
RETURNING id, seq;

-- name: DeleteVaultsOfOwner :many
-- Every vault of an account (account deleted, or its account key replaced by a reset).
DELETE FROM vaults WHERE owner_id = @owner_id
RETURNING id, seq;

-- name: ListVaultItems :many
SELECT * FROM vault_items WHERE vault_id = @vault_id ORDER BY position, id;

-- name: GetVaultItem :one
SELECT * FROM vault_items WHERE id = @id AND vault_id = @vault_id;

-- name: CountVaultItems :one
SELECT count(*)::bigint AS n, COALESCE(max(position), 0)::int AS last_position
FROM vault_items WHERE vault_id = @vault_id;

-- name: InsertVaultItem :one
INSERT INTO vault_items (id, vault_id, type, position, rev, enc_payload, bytes, created_by, updated_by)
VALUES (@id, @vault_id, @type, @position, 1, @enc_payload, @bytes, @actor::text, @actor::text)
RETURNING *;

-- name: UpdateVaultItemPayload :one
-- Optimistic concurrency: only the revision the browser edited is replaced, by the next one.
UPDATE vault_items
SET enc_payload = @enc_payload, bytes = @bytes, rev = rev + 1, updated_at = now(), updated_by = @actor::text
WHERE id = @id AND vault_id = @vault_id AND rev = @base_rev
RETURNING *;

-- name: DeleteVaultItem :one
DELETE FROM vault_items WHERE id = @id AND vault_id = @vault_id
RETURNING bytes;

-- name: SetVaultItemPosition :exec
UPDATE vault_items SET position = @position, updated_at = now(), updated_by = @actor::text
WHERE id = @id AND vault_id = @vault_id;

-- name: NotifyVaultEvent :exec
-- Live updates (plan section 7): delivered to every instance's listener when the transaction
-- commits. The channel is per schema, so instances on other schemas of the database never see it.
SELECT pg_notify(current_schema() || '.vault_events', @payload::text);

-- name: VaultStreamState :one
-- What an open owner stream re-checks: the session still exists and the vault is still live.
SELECT v.seq
FROM vaults v
WHERE v.id = @id AND v.owner_id = @owner_id AND v.expires_at > now()
  AND EXISTS (SELECT 1 FROM sessions s WHERE s.id = @session_id AND s.expires_at > now());
