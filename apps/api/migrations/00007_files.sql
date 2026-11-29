-- File items (plan sections 3.3, 3.4 and 4). The manifest (name, type, size, chunk layout, file
-- key) is enc_payload, sealed under the vault key: the server never sees a name or a type. What it
-- does see, and needs to enforce the limits before accepting bytes, is the declared plaintext size
-- (file_size) and the chunk count — sizes are server-visible metadata (constraint 3).
--
-- The upload session is the item row itself: state = 'uploading', chunks_received is a bitmap of
-- chunk_count bits (PostgreSQL get_bit/set_bit numbering), bytes is the ciphertext stored so far
-- (manifest + received chunks) and declared_bytes what the item holds once complete. Any instance
-- can take any chunk: nothing about an upload lives in process memory. The chunks themselves are
-- in BLOB_DIR/<vault_id>/<item_id>/<index>. Uploads unfinished for 24 h (created_at, state) are
-- removed by the vault retention job (draft 8) through the partial index below.

-- +goose Up
ALTER TABLE vault_items ADD COLUMN IF NOT EXISTS file_size bigint CHECK (file_size >= 0);
ALTER TABLE vault_items ADD COLUMN IF NOT EXISTS declared_bytes bigint CHECK (declared_bytes >= 0);
-- Re-runnable like every migration here: the constraint is replaced, never added twice.
ALTER TABLE vault_items DROP CONSTRAINT IF EXISTS vault_items_file_columns;
ALTER TABLE vault_items ADD CONSTRAINT vault_items_file_columns CHECK (
    type = 'text'
    OR (chunk_count >= 1 AND file_size IS NOT NULL AND declared_bytes IS NOT NULL
        AND chunks_received IS NOT NULL AND length(chunks_received) = (chunk_count + 7) / 8)
);
CREATE INDEX IF NOT EXISTS vault_items_uploading_idx ON vault_items (created_at) WHERE state = 'uploading';

-- +goose Down
DROP INDEX IF EXISTS vault_items_uploading_idx;
ALTER TABLE vault_items DROP CONSTRAINT IF EXISTS vault_items_file_columns;
ALTER TABLE vault_items DROP COLUMN IF EXISTS declared_bytes;
ALTER TABLE vault_items DROP COLUMN IF EXISTS file_size;
