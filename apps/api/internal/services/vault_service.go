package services

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// VaultService is the owner side of vaults (plan sections 3.2, 3.3, 5 and 7): every method is
// scoped to the owner's own vaults — another person's vault, and an expired one, answer
// ErrNotFound. The service never sees a vault name, a vault ID, a share password or content: it
// stores ciphertext and validates sizes, counts, ownership, revisions and expiry.
//
// Every change increments the vault's seq and issues a NOTIFY in the same transaction, so every
// instance's open streams learn of it (EventHub).
type VaultService interface {
	// List returns the owner's live vaults, newest first.
	List(ctx context.Context, owner pgtype.UUID) ([]VaultSummary, error)
	// Create stores a new vault with its full share material. ErrTagTaken when another vault
	// already has the tag (the browser draws another vault ID); a LimitError for a lifetime above
	// vault.maxLifetimeHours.
	Create(ctx context.Context, in CreateVaultInputs) (VaultDetail, error)
	// Get returns one vault with its items, in order.
	Get(ctx context.Context, owner, id pgtype.UUID) (VaultDetail, error)
	// Update replaces the name and the expiry. The expiry must be in the future and no later than
	// the vault's ceiling (its creation + vault.maxLifetimeHours at that time, never above 7 days):
	// ErrExpiryInPast, or a LimitError of kind LimitLifetime.
	Update(ctx context.Context, in UpdateVaultInputs) (VaultDetail, error)
	// Delete removes the vault and its items at once.
	Delete(ctx context.Context, owner, id pgtype.UUID) error
	// GetItem returns one item of a vault (a live client fetches the item an event names).
	GetItem(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (VaultItem, error)
	// CreateItem appends a text item under the id the browser chose (its ciphertext is bound to
	// it). LimitErrors for limits.textItemBytes, limits.itemsPerVault and limits.vaultBytes;
	// ErrItemExists when the id is taken.
	CreateItem(ctx context.Context, in CreateItemInputs) (ItemChange, error)
	// UpdateItem replaces an item's ciphertext when BaseRev is still its revision, moving it to
	// BaseRev+1 (ErrRevisionConflict otherwise). The same limits apply.
	UpdateItem(ctx context.Context, in UpdateItemInputs) (ItemChange, error)
	// DeleteItem removes one item; it returns the vault's new seq.
	DeleteItem(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (int64, error)
	// ReorderItems sets the order of every item at once; ItemIDs must be exactly the vault's
	// items (ErrItemOrderMismatch). It returns the vault's new seq.
	ReorderItems(ctx context.Context, owner, vaultID pgtype.UUID, itemIDs []pgtype.UUID) (int64, error)
	// StreamState is what an open owner stream checks: the vault's current seq while the session
	// and the vault live; ErrNotFound once either is gone.
	StreamState(ctx context.Context, principal Principal, vaultID pgtype.UUID) (int64, error)
	// Rotate stores the share material of a new password generation computed in the owner's
	// browser (plan sections 3.2 and 6.2): pw_epoch+1, failed_on_epoch=0, rotation_pending
	// cleared, every viewer session revoked, share.rotated announced. The vault key and the
	// content stay. ErrRotationConflict when BasePwEpoch is no longer the current generation.
	Rotate(ctx context.Context, in RotateInputs) (VaultDetail, error)
	// Ack dismisses the failed-attempts warning (AckAttempts: failed_ack = failed_total) or the
	// "password changed automatically" notice (AckAutoRotation).
	Ack(ctx context.Context, owner, id pgtype.UUID, kind string) (VaultDetail, error)
	// ShareCounters returns the vault's share counters and seq for the owner stream.
	ShareCounters(ctx context.Context, principal Principal, vaultID pgtype.UUID) (ShareCounters, int64, error)
}

// What Ack dismisses.
const (
	AckAttempts     = "attempts"
	AckAutoRotation = "autoRotation"
)

// RotateInputs is a new password generation, all computed in the owner's browser.
type RotateInputs struct {
	Owner pgtype.UUID
	ID    pgtype.UUID
	// BasePwEpoch is the generation the browser replaces (two tabs never rotate twice).
	BasePwEpoch    int32
	ShareSalt      []byte
	Verifier       []byte
	WrappedVKShare []byte
	EncPassword    []byte
}

// Vault errors (plan sections 5 and 9.1).
var (
	// ErrTagTaken is a new vault whose tag another vault holds: the browser draws another ID.
	ErrTagTaken = errors.New("vault tag taken")
	// ErrItemExists is a new item whose id is already used.
	ErrItemExists = errors.New("item exists")
	// ErrRevisionConflict is an item update based on a revision that is no longer current.
	ErrRevisionConflict = errors.New("revision conflict")
	// ErrItemOrderMismatch is a reorder that does not list exactly the vault's items.
	ErrItemOrderMismatch = errors.New("item order mismatch")
	// ErrExpiryInPast is an expiry that is not in the future.
	ErrExpiryInPast = errors.New("expiry in the past")
)

// Limit kinds of a LimitError (plan section 9.1).
const (
	LimitTextItemBytes = "textItemBytes"
	LimitItemsPerVault = "itemsPerVault"
	LimitVaultBytes    = "vaultBytes"
	// LimitLifetime: Limit is in hours.
	LimitLifetime = "lifetimeHours"
)

// LimitError is a request over a limit; Limit carries the value so the message can name it
// ("when they hit a limit, the error message carries the value", plan section 9.1).
type LimitError struct {
	Kind  string
	Limit int64
}

func (e *LimitError) Error() string { return fmt.Sprintf("over the %s limit of %d", e.Kind, e.Limit) }

// VaultSummary is one vault in the owner's list: ciphertext the browser opens with the account key.
type VaultSummary struct {
	ID string
	// EncVaultID is AES-GCM(VK, vault ID): the owner's copy, so the link shows on any device.
	EncVaultID []byte
	// EncName is AES-GCM(VK, name).
	EncName []byte
	// WrappedVKOwner is AES-GCM(UK, VK).
	WrappedVKOwner []byte
	CreatedAt      time.Time
	ExpiresAt      time.Time
	// MaxExpiresAt is the latest expiry the vault can be given.
	MaxExpiresAt time.Time
	Seq          int64
	ItemCount    int64
	FailedTotal  int32
	FailedAck    int32
	// RotationPending: 20 failures on the password; the owner's browser must rotate it.
	RotationPending bool
	// AutoRotatedAt is set by a rotation that cleared a pending automatic one, until acknowledged.
	AutoRotatedAt *time.Time
}

// VaultDetail is one vault with its items.
type VaultDetail struct {
	VaultSummary
	// EncPassword is AES-GCM(VK, share password): the owner's copy.
	EncPassword   []byte
	PwEpoch       int32
	FailedOnEpoch int32
	// Viewers is the count of open viewer streams ("Viewing now").
	Viewers int32
	// Bytes is the ciphertext total of the items, counted against limits.vaultBytes.
	Bytes int64
	Items []VaultItem
}

// VaultItem is one item: its ciphertext is bound to (vault ID, ID, Rev) by its AAD.
type VaultItem struct {
	ID         string
	Type       string
	Position   int32
	Rev        int64
	EncPayload []byte
	State      string
	Bytes      int64
	// File items only: the chunk count and how many chunks the server holds (upload progress).
	ChunkCount     int32
	ChunksReceived int32
}

// ItemChange is an item after a change, with the vault's new seq.
type ItemChange struct {
	Item VaultItem
	Seq  int64
}

// CreateVaultInputs is a new vault: everything was computed in the owner's browser (plan 3.2).
type CreateVaultInputs struct {
	Owner pgtype.UUID
	// Tag is HKDF(Argon2id(vault ID, instanceSalt), "zara/tag"), 16 bytes — the lookup key.
	Tag            []byte
	EncVaultID     []byte
	EncName        []byte
	WrappedVKOwner []byte
	ShareSalt      []byte
	// Verifier is the share verifier; only its SHA-256 is stored.
	Verifier       []byte
	WrappedVKShare []byte
	EncPassword    []byte
	// ExpiresInHours is the vault's life; nil means vault.defaultLifetimeHours.
	ExpiresInHours *int64
}

// UpdateVaultInputs replaces the mutable fields of a vault.
type UpdateVaultInputs struct {
	Owner     pgtype.UUID
	ID        pgtype.UUID
	EncName   []byte
	ExpiresAt time.Time
}

// CreateItemInputs is a new text item.
type CreateItemInputs struct {
	Owner      pgtype.UUID
	VaultID    pgtype.UUID
	ItemID     pgtype.UUID
	EncPayload []byte
}

// UpdateItemInputs is new ciphertext for an item, encrypted for revision BaseRev+1.
type UpdateItemInputs struct {
	Owner      pgtype.UUID
	VaultID    pgtype.UUID
	ItemID     pgtype.UUID
	BaseRev    int64
	EncPayload []byte
}
