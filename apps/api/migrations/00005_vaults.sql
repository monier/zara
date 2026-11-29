-- Vaults and their items (plan sections 3.2, 3.3 and 4). Every byte column holds ciphertext, a
-- wrapped key or a hash: the server never sees a vault name, a vault ID, a share password or any
-- content. A vault is found by its tag (HKDF of the Argon2id of the vault ID, plan section 3.2),
-- never by the ID itself.
--
-- seq is the vault's live-update sequence (plan section 7): every change increments it in the same
-- transaction that issues the NOTIFY, so a reconnecting client compares its last seq with this one.
-- The share columns (pw_epoch … auto_rotated_at) are written at creation; the viewer side uses them.

-- +goose Up
CREATE TABLE IF NOT EXISTS vaults (
    id               uuid PRIMARY KEY,
    owner_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tag              bytea NOT NULL CHECK (length(tag) = 16),
    enc_vault_id     bytea NOT NULL,
    enc_name         bytea NOT NULL,
    wrapped_vk_owner bytea NOT NULL,
    expires_at       timestamptz NOT NULL,
    max_expires_at   timestamptz NOT NULL,
    seq              bigint NOT NULL DEFAULT 1,
    pw_epoch         integer NOT NULL DEFAULT 1,
    share_salt       bytea NOT NULL,
    verifier_hash    bytea NOT NULL CHECK (length(verifier_hash) = 32),
    wrapped_vk_share bytea NOT NULL,
    enc_password     bytea NOT NULL,
    failed_total     integer NOT NULL DEFAULT 0,
    failed_ack       integer NOT NULL DEFAULT 0,
    failed_on_epoch  integer NOT NULL DEFAULT 0,
    rotation_pending boolean NOT NULL DEFAULT false,
    auto_rotated_at  timestamptz,
    bytes            bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    created_at       timestamptz NOT NULL DEFAULT now(),
    created_by       text NOT NULL,
    updated_at       timestamptz NOT NULL DEFAULT now(),
    updated_by       text NOT NULL,
    CHECK (expires_at <= max_expires_at),
    CHECK (max_expires_at <= created_at + interval '168 hours')
);
CREATE UNIQUE INDEX IF NOT EXISTS vaults_tag_key ON vaults (tag);
CREATE INDEX IF NOT EXISTS vaults_owner_id_idx ON vaults (owner_id);
CREATE INDEX IF NOT EXISTS vaults_expires_at_idx ON vaults (expires_at);

-- One row per item, in the owner's order. rev is the optimistic-concurrency revision the item's
-- ciphertext is bound to (its AAD, plan section 3.3). The file columns (state, chunk_count,
-- chunks_received) are used by file items only.
CREATE TABLE IF NOT EXISTS vault_items (
    id              uuid PRIMARY KEY,
    vault_id        uuid NOT NULL REFERENCES vaults (id) ON DELETE CASCADE,
    type            text NOT NULL CHECK (type IN ('text', 'file')),
    position        integer NOT NULL,
    rev             bigint NOT NULL DEFAULT 1 CHECK (rev >= 1),
    enc_payload     bytea NOT NULL,
    state           text NOT NULL DEFAULT 'ready' CHECK (state IN ('ready', 'uploading')),
    chunk_count     integer,
    chunks_received bytea,
    bytes           bigint NOT NULL DEFAULT 0 CHECK (bytes >= 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    created_by      text NOT NULL,
    updated_at      timestamptz NOT NULL DEFAULT now(),
    updated_by      text NOT NULL
);
CREATE INDEX IF NOT EXISTS vault_items_vault_position_idx ON vault_items (vault_id, position);

-- +goose Down
DROP TABLE IF EXISTS vault_items;
DROP TABLE IF EXISTS vaults;
