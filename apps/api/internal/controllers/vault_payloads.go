package controllers

import (
	"time"

	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// CreateVaultRequest is the body of POST /api/v1/vaults: a vault with the full share material of
// plan section 3.2, computed in the owner's browser. Byte values are base64url; none is plaintext.
type CreateVaultRequest struct {
	// Tag is HKDF(Argon2id(vault ID, instanceSalt), "zara/tag") — the lookup key, never the ID.
	Tag string `json:"tag" validate:"required,b64url=16"`
	// EncVaultID is AES-GCM(VK, vault ID), the owner's copy.
	EncVaultID string `json:"encVaultId" validate:"required,sealed=256"`
	// EncName is AES-GCM(VK, name).
	EncName string `json:"encName" validate:"required,sealed=2048"`
	// WrappedVKOwner is AES-GCM(UK, VK).
	WrappedVKOwner string `json:"wrappedVkOwner" validate:"required,b64url=60"`
	// ShareSalt is the random salt of the first password generation.
	ShareSalt string `json:"shareSalt" validate:"required,b64url=16"`
	// Verifier is HMAC(HKDF(LS, "zara/share-auth"), shareSalt ‖ password); only its SHA-256 is kept.
	Verifier string `json:"verifier" validate:"required,b64url=32"`
	// WrappedVKShare is AES-GCM(wrapKey, VK), released to a viewer after a correct verifier.
	WrappedVKShare string `json:"wrappedVkShare" validate:"required,b64url=60"`
	// EncPassword is AES-GCM(VK, share password), the owner's copy.
	EncPassword string `json:"encPassword" validate:"required,sealed=256"`
	// ExpiresInHours is the vault's life; omitted = vault.defaultLifetimeHours.
	ExpiresInHours *int64 `json:"expiresInHours,omitempty" validate:"omitempty,min=1"`
}

// RotateRequest is the body of POST /api/v1/vaults/{id}/rotate: the share material of a new
// password generation, computed in the owner's browser (plan section 3.2).
type RotateRequest struct {
	// PwEpoch is the generation being replaced; a newer one answers 409 ROTATION_CONFLICT.
	PwEpoch        int32  `json:"pwEpoch" validate:"required,min=1"`
	ShareSalt      string `json:"shareSalt" validate:"required,b64url=16"`
	Verifier       string `json:"verifier" validate:"required,b64url=32"`
	WrappedVKShare string `json:"wrappedVkShare" validate:"required,b64url=60"`
	EncPassword    string `json:"encPassword" validate:"required,sealed=256"`
}

// AckRequest is the body of POST /api/v1/vaults/{id}/ack: what the owner dismisses.
type AckRequest struct {
	Kind string `json:"kind" validate:"required,oneof=attempts autoRotation"`
}

// UpdateVaultRequest is the body of PUT /api/v1/vaults/{id}: every mutable field (plan section 5's
// PATCH, mapped to PUT).
type UpdateVaultRequest struct {
	// EncName is AES-GCM(VK, name).
	EncName string `json:"encName" validate:"required,sealed=2048"`
	// ExpiresAt is the new expiry: in the future, no later than the vault's maxExpiresAt.
	ExpiresAt time.Time `json:"expiresAt" validate:"required"`
}

// CreateItemRequest is the body of POST /api/v1/vaults/{id}/items: a text item under the id the
// browser chose (its ciphertext's AAD binds vault ID, item id and revision 1).
//
// A file item (type "file") carries its manifest sealed under the vault key, plus the plaintext
// size and the chunk count (4 MiB chunks): the server checks them against limits.fileBytes,
// limits.vaultBytes and limits.itemsPerVault before any chunk is sent.
type CreateItemRequest struct {
	ID         string `json:"id" validate:"required,uuid"`
	Type       string `json:"type" validate:"required,oneof=text file"`
	EncPayload string `json:"encPayload" validate:"required"`
	Size       *int64 `json:"size,omitempty" validate:"omitempty,min=0"`
	ChunkCount *int64 `json:"chunkCount,omitempty" validate:"omitempty,min=1"`
}

// UpdateItemRequest is the body of PUT /api/v1/vaults/{id}/items/{itemId}: ciphertext encrypted for
// revision baseRev+1, accepted only while baseRev is the item's revision.
type UpdateItemRequest struct {
	BaseRev    int64  `json:"baseRev" validate:"required,min=1"`
	EncPayload string `json:"encPayload" validate:"required"`
}

// ReorderItemsRequest is the body of PUT /api/v1/vaults/{id}/items/order: every item id, in order.
type ReorderItemsRequest struct {
	ItemIDs []string `json:"itemIds" validate:"required,max=1000,dive,uuid"`
}

// VaultSummaryPayload is one vault of the owner's list.
type VaultSummaryPayload struct {
	ID             string `json:"id"`
	EncVaultID     string `json:"encVaultId"`
	EncName        string `json:"encName"`
	WrappedVKOwner string `json:"wrappedVkOwner"`
	CreatedAt      string `json:"createdAt"`
	ExpiresAt      string `json:"expiresAt"`
	MaxExpiresAt   string `json:"maxExpiresAt"`
	Seq            int64  `json:"seq"`
	ItemCount      int64  `json:"itemCount"`
	FailedTotal    int32  `json:"failedTotal"`
	FailedAck      int32  `json:"failedAck"`
	// RotationPending: the owner's browser must rotate the password (20 failures on it).
	RotationPending bool `json:"rotationPending"`
	// AutoRotatedAt is set after an automatic rotation until the owner acknowledges it.
	AutoRotatedAt *string `json:"autoRotatedAt"`
}

// VaultDetailPayload is one vault with its items.
type VaultDetailPayload struct {
	VaultSummaryPayload
	EncPassword   string        `json:"encPassword"`
	PwEpoch       int32         `json:"pwEpoch"`
	FailedOnEpoch int32         `json:"failedOnEpoch"`
	Viewers       int32         `json:"viewers"`
	Bytes         int64         `json:"bytes"`
	Items         []ItemPayload `json:"items"`
	// FileBytesLimit is limits.fileBytes, sent with GET /vaults/{id} so the owner's browser can
	// name it and refuse a larger file before the upload starts (the server checks it again).
	FileBytesLimit int64 `json:"fileBytesLimit,omitempty"`
}

// ItemPayload is one item.
type ItemPayload struct {
	ID         string `json:"id"`
	Type       string `json:"type"`
	Position   int32  `json:"position"`
	Rev        int64  `json:"rev"`
	EncPayload string `json:"encPayload"`
	State      string `json:"state"`
	Bytes      int64  `json:"bytes"`
	// File items only: chunk count and chunks the server holds (upload progress).
	ChunkCount     int32 `json:"chunkCount,omitempty"`
	ChunksReceived int32 `json:"chunksReceived,omitempty"`
}

// VaultListResponse is the data of GET /api/v1/vaults.
type VaultListResponse struct {
	Vaults []VaultSummaryPayload `json:"vaults"`
}

// VaultResponse is the data of the single-vault routes.
type VaultResponse struct {
	Vault VaultDetailPayload `json:"vault"`
}

// ItemResponse is the data of the item routes; Seq is the vault's seq after the change.
type ItemResponse struct {
	Item ItemPayload `json:"item"`
	Seq  int64       `json:"seq,omitempty"`
}

// SeqResponse is the data of a change that returns only the vault's new seq.
type SeqResponse struct {
	Seq int64 `json:"seq"`
}

// LimitData is the data of a limit error.
type LimitData struct {
	Limit int64 `json:"limit"`
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func toVaultSummaryPayload(v services.VaultSummary) VaultSummaryPayload {
	return VaultSummaryPayload{
		ID: v.ID, EncVaultID: validation.EncodeBase64URL(v.EncVaultID), EncName: validation.EncodeBase64URL(v.EncName),
		WrappedVKOwner: validation.EncodeBase64URL(v.WrappedVKOwner), CreatedAt: formatTime(v.CreatedAt),
		ExpiresAt: formatTime(v.ExpiresAt), MaxExpiresAt: formatTime(v.MaxExpiresAt), Seq: v.Seq,
		ItemCount: v.ItemCount, FailedTotal: v.FailedTotal, FailedAck: v.FailedAck,
		RotationPending: v.RotationPending, AutoRotatedAt: optionalTimeText(v.AutoRotatedAt),
	}
}

func optionalTimeText(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := formatTime(*t)
	return &s
}

func toVaultDetailPayload(v services.VaultDetail) VaultDetailPayload {
	items := make([]ItemPayload, 0, len(v.Items))
	for _, item := range v.Items {
		items = append(items, toItemPayload(item))
	}
	return VaultDetailPayload{
		VaultSummaryPayload: toVaultSummaryPayload(v.VaultSummary),
		EncPassword:         validation.EncodeBase64URL(v.EncPassword),
		PwEpoch:             v.PwEpoch, FailedOnEpoch: v.FailedOnEpoch, Viewers: v.Viewers,
		Bytes: v.Bytes, Items: items,
	}
}

func toItemPayload(item services.VaultItem) ItemPayload {
	return ItemPayload{
		ID: item.ID, Type: item.Type, Position: item.Position, Rev: item.Rev,
		EncPayload: validation.EncodeBase64URL(item.EncPayload), State: item.State, Bytes: item.Bytes,
		ChunkCount: item.ChunkCount, ChunksReceived: item.ChunksReceived,
	}
}
