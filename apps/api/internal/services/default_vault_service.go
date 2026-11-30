package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/blobs"
)

// ItemTypeText is a rich-text item; file items arrive with the file work.
const ItemTypeText = "text"

// DefaultVaultService implements VaultService over PostgreSQL. Limits are read through the
// settings accessor on every request; changes lock the vault row so concurrent writes (from any
// instance) are checked against the same counts.
type DefaultVaultService struct {
	pool     *pgxpool.Pool
	settings SettingsService
	// blobs holds file chunks; deleting a file item or a vault removes them after the commit.
	blobs blobs.Store
	// expiry keeps each vault's expiry job in step with it, in the same transaction (nil in tests
	// that do not involve jobs).
	expiry VaultExpiryPlanner
	logger *slog.Logger
}

// NewVaultService returns the vault service.
func NewVaultService(pool *pgxpool.Pool, settings SettingsService, logger *slog.Logger) *DefaultVaultService {
	return &DefaultVaultService{pool: pool, settings: settings, logger: logger}
}

// WithBlobs sets the chunk store whose chunks deletions remove (nil in text-only tests).
func (s *DefaultVaultService) WithBlobs(store blobs.Store) *DefaultVaultService {
	s.blobs = store
	return s
}

// WithExpiry sets the planner of the per-vault expiry jobs (plan section 9.2).
func (s *DefaultVaultService) WithExpiry(planner VaultExpiryPlanner) *DefaultVaultService {
	s.expiry = planner
	return s
}

// List implements VaultService.
func (s *DefaultVaultService) List(ctx context.Context, owner pgtype.UUID) ([]VaultSummary, error) {
	rows, err := db.New(s.pool).ListOwnerVaults(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("list vaults: %w", err)
	}
	out := make([]VaultSummary, 0, len(rows))
	for _, r := range rows {
		out = append(out, VaultSummary{
			ID: uuidString(r.ID), EncVaultID: r.EncVaultID, EncName: r.EncName, WrappedVKOwner: r.WrappedVkOwner,
			CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, MaxExpiresAt: r.MaxExpiresAt.Time,
			Seq: r.Seq, ItemCount: r.ItemCount, FailedTotal: r.FailedTotal, FailedAck: r.FailedAck,
			RotationPending: r.RotationPending, AutoRotatedAt: optionalTime(r.AutoRotatedAt),
		})
	}
	return out, nil
}

// Create implements VaultService.
func (s *DefaultVaultService) Create(ctx context.Context, in CreateVaultInputs) (VaultDetail, error) {
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return VaultDetail{}, err
	}
	maxHours := int64(settings.MaxLifetime() / time.Hour)
	hours := int64(settings.DefaultLifetime() / time.Hour)
	if in.ExpiresInHours != nil {
		hours = *in.ExpiresInHours
	}
	if hours > maxHours {
		return VaultDetail{}, &LimitError{Kind: LimitLifetime, Limit: maxHours}
	}
	if hours < 1 {
		return VaultDetail{}, ErrExpiryInPast
	}
	id, err := newUUID()
	if err != nil {
		return VaultDetail{}, err
	}
	verifierHash := sha256.Sum256(in.Verifier)
	// The vault and its expiry job are one transaction: neither exists without the other.
	var row db.Vault
	err = inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		row, err = q.InsertVault(ctx, db.InsertVaultParams{
			ID: id, OwnerID: in.Owner, Tag: in.Tag, EncVaultID: in.EncVaultID, EncName: in.EncName,
			WrappedVkOwner: in.WrappedVKOwner, LifetimeHours: int32(hours), MaxLifetimeHours: int32(maxHours),
			ShareSalt: in.ShareSalt, VerifierHash: verifierHash[:], WrappedVkShare: in.WrappedVKShare,
			EncPassword: in.EncPassword, Actor: uuidString(in.Owner),
		})
		if isUniqueViolation(err) {
			return ErrTagTaken
		}
		if err != nil {
			return fmt.Errorf("create vault: %w", err)
		}
		return planExpiry(ctx, s.expiry, tx, id, row.ExpiresAt.Time)
	})
	if err != nil {
		return VaultDetail{}, err
	}
	s.logger.InfoContext(ctx, "vault created", slog.String("vaultId", uuidString(id)), slog.String("owner", uuidString(in.Owner)))
	return detail(row, nil), nil
}

// Get implements VaultService.
func (s *DefaultVaultService) Get(ctx context.Context, owner, id pgtype.UUID) (VaultDetail, error) {
	q := db.New(s.pool)
	row, err := q.GetOwnerVault(ctx, db.GetOwnerVaultParams{ID: id, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return VaultDetail{}, ErrNotFound
	}
	if err != nil {
		return VaultDetail{}, fmt.Errorf("read vault: %w", err)
	}
	items, err := q.ListVaultItems(ctx, id)
	if err != nil {
		return VaultDetail{}, fmt.Errorf("read items: %w", err)
	}
	out := detail(row, items)
	if out.Viewers, err = countViewers(ctx, q, id); err != nil {
		return VaultDetail{}, err
	}
	return out, nil
}

// Update implements VaultService.
func (s *DefaultVaultService) Update(ctx context.Context, in UpdateVaultInputs) (VaultDetail, error) {
	var out VaultDetail
	err := inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		locked, err := lockVault(ctx, q, in.Owner, in.ID)
		if err != nil {
			return err
		}
		if !in.ExpiresAt.After(locked.DbNow.Time) {
			return ErrExpiryInPast
		}
		if in.ExpiresAt.After(locked.MaxExpiresAt.Time) {
			hours := int64(locked.MaxExpiresAt.Time.Sub(locked.CreatedAt.Time).Round(time.Hour) / time.Hour)
			return &LimitError{Kind: LimitLifetime, Limit: hours}
		}
		row, err := q.UpdateVaultMeta(ctx, db.UpdateVaultMetaParams{
			ID: in.ID, EncName: in.EncName, ExpiresAt: pgtype.Timestamptz{Time: in.ExpiresAt, Valid: true}, Actor: uuidString(in.Owner),
		})
		if err != nil {
			return fmt.Errorf("update vault: %w", err)
		}
		items, err := q.ListVaultItems(ctx, in.ID)
		if err != nil {
			return fmt.Errorf("read items: %w", err)
		}
		out = detail(row, items)
		// The expiry job follows the expiry, in this transaction: the pending one is replaced.
		if !row.ExpiresAt.Time.Equal(locked.ExpiresAt.Time) {
			if err := planExpiry(ctx, s.expiry, tx, in.ID, row.ExpiresAt.Time); err != nil {
				return err
			}
		}
		return notifyVault(ctx, q, in.ID, row.Seq, EventVaultUpdated, pgtype.UUID{})
	})
	return out, err
}

// Delete implements VaultService.
func (s *DefaultVaultService) Delete(ctx context.Context, owner, id pgtype.UUID) error {
	// Immediate (plan section 9.2): rows and vault.gone in this transaction, which also removes the
	// vault's pending expiry job; chunks right after it commits. No job is involved.
	err := inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		row, err := q.DeleteOwnerVault(ctx, db.DeleteOwnerVaultParams{ID: id, OwnerID: owner})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("delete vault: %w", err)
		}
		if err := cancelExpiry(ctx, s.expiry, tx, []pgtype.UUID{row.ID}); err != nil {
			return err
		}
		return notifyVault(ctx, q, row.ID, row.Seq+1, EventVaultGone, pgtype.UUID{})
	})
	if err == nil {
		removeBlobs(ctx, s.blobs, s.logger, []pgtype.UUID{id}, pgtype.UUID{}, pgtype.UUID{})
		s.logger.InfoContext(ctx, "vault deleted", slog.String("vaultId", uuidString(id)), slog.String("owner", uuidString(owner)))
	}
	return err
}

// GetItem implements VaultService.
func (s *DefaultVaultService) GetItem(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (VaultItem, error) {
	q := db.New(s.pool)
	if _, err := q.GetOwnerVault(ctx, db.GetOwnerVaultParams{ID: vaultID, OwnerID: owner}); errors.Is(err, pgx.ErrNoRows) {
		return VaultItem{}, ErrNotFound
	} else if err != nil {
		return VaultItem{}, fmt.Errorf("read vault: %w", err)
	}
	item, err := q.GetVaultItem(ctx, db.GetVaultItemParams{ID: itemID, VaultID: vaultID})
	if errors.Is(err, pgx.ErrNoRows) {
		return VaultItem{}, ErrNotFound
	}
	if err != nil {
		return VaultItem{}, fmt.Errorf("read item: %w", err)
	}
	return toItem(item), nil
}

// CreateItem implements VaultService.
func (s *DefaultVaultService) CreateItem(ctx context.Context, in CreateItemInputs) (ItemChange, error) {
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ItemChange{}, err
	}
	size := int64(len(in.EncPayload))
	if size > settings.TextItemBytes {
		return ItemChange{}, &LimitError{Kind: LimitTextItemBytes, Limit: settings.TextItemBytes}
	}
	var out ItemChange
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		locked, err := lockVault(ctx, q, in.Owner, in.VaultID)
		if err != nil {
			return err
		}
		count, err := q.CountVaultItems(ctx, in.VaultID)
		if err != nil {
			return fmt.Errorf("count items: %w", err)
		}
		if count.N >= settings.ItemsPerVault {
			return &LimitError{Kind: LimitItemsPerVault, Limit: settings.ItemsPerVault}
		}
		if locked.Bytes+size > settings.VaultBytes {
			return &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
		}
		item, err := q.InsertVaultItem(ctx, db.InsertVaultItemParams{
			ID: in.ItemID, VaultID: in.VaultID, Type: ItemTypeText, Position: count.LastPosition + 1,
			EncPayload: in.EncPayload, Bytes: size, Actor: uuidString(in.Owner),
		})
		if isUniqueViolation(err) {
			return ErrItemExists
		}
		if err != nil {
			return fmt.Errorf("create item: %w", err)
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: in.VaultID, BytesDelta: size, Actor: uuidString(in.Owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		out = ItemChange{Item: toItem(item), Seq: bumped.Seq}
		return notifyVault(ctx, q, in.VaultID, bumped.Seq, EventItemUpserted, in.ItemID)
	})
	return out, err
}

// UpdateItem implements VaultService.
func (s *DefaultVaultService) UpdateItem(ctx context.Context, in UpdateItemInputs) (ItemChange, error) {
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ItemChange{}, err
	}
	size := int64(len(in.EncPayload))
	if size > settings.TextItemBytes {
		return ItemChange{}, &LimitError{Kind: LimitTextItemBytes, Limit: settings.TextItemBytes}
	}
	var out ItemChange
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		locked, err := lockVault(ctx, q, in.Owner, in.VaultID)
		if err != nil {
			return err
		}
		current, err := q.GetVaultItem(ctx, db.GetVaultItemParams{ID: in.ItemID, VaultID: in.VaultID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read item: %w", err)
		}
		if current.Type != ItemTypeText {
			return ErrNotFound
		}
		if current.Rev != in.BaseRev {
			return ErrRevisionConflict
		}
		delta := size - current.Bytes
		if delta > 0 && locked.Bytes+delta > settings.VaultBytes {
			return &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
		}
		item, err := q.UpdateVaultItemPayload(ctx, db.UpdateVaultItemPayloadParams{
			ID: in.ItemID, VaultID: in.VaultID, BaseRev: in.BaseRev, EncPayload: in.EncPayload, Bytes: size, Actor: uuidString(in.Owner),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrRevisionConflict
		}
		if err != nil {
			return fmt.Errorf("update item: %w", err)
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: in.VaultID, BytesDelta: delta, Actor: uuidString(in.Owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		out = ItemChange{Item: toItem(item), Seq: bumped.Seq}
		return notifyVault(ctx, q, in.VaultID, bumped.Seq, EventItemUpserted, in.ItemID)
	})
	return out, err
}

// DeleteItem implements VaultService.
func (s *DefaultVaultService) DeleteItem(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (int64, error) {
	var seq int64
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := lockVault(ctx, q, owner, vaultID); err != nil {
			return err
		}
		size, err := q.DeleteVaultItem(ctx, db.DeleteVaultItemParams{ID: itemID, VaultID: vaultID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("delete item: %w", err)
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: vaultID, BytesDelta: -size, Actor: uuidString(owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		seq = bumped.Seq
		return notifyVault(ctx, q, vaultID, seq, EventItemDeleted, itemID)
	})
	if err == nil {
		removeBlobs(ctx, s.blobs, s.logger, nil, vaultID, itemID)
	}
	return seq, err
}

// ReorderItems implements VaultService.
func (s *DefaultVaultService) ReorderItems(ctx context.Context, owner, vaultID pgtype.UUID, itemIDs []pgtype.UUID) (int64, error) {
	var seq int64
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := lockVault(ctx, q, owner, vaultID); err != nil {
			return err
		}
		items, err := q.ListVaultItems(ctx, vaultID)
		if err != nil {
			return fmt.Errorf("read items: %w", err)
		}
		if !samePermutation(items, itemIDs) {
			return ErrItemOrderMismatch
		}
		for i, id := range itemIDs {
			if err := q.SetVaultItemPosition(ctx, db.SetVaultItemPositionParams{ID: id, VaultID: vaultID, Position: int32(i + 1), Actor: uuidString(owner)}); err != nil {
				return fmt.Errorf("reorder: %w", err)
			}
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: vaultID, BytesDelta: 0, Actor: uuidString(owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		seq = bumped.Seq
		return notifyVault(ctx, q, vaultID, seq, EventItemsReordered, pgtype.UUID{})
	})
	return seq, err
}

// StreamState implements VaultService.
func (s *DefaultVaultService) StreamState(ctx context.Context, principal Principal, vaultID pgtype.UUID) (int64, error) {
	seq, err := db.New(s.pool).VaultStreamState(ctx, db.VaultStreamStateParams{ID: vaultID, OwnerID: principal.UserID, SessionID: principal.SessionID})
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("stream state: %w", err)
	}
	return seq, nil
}

// deleteVaultsOfOwner removes every vault of an account inside the caller's transaction and tells
// their open streams (account deleted, or its account key replaced by a reset — plan A-4). It
// returns the vault ids: the caller removes their chunks (removeBlobs) once the transaction has
// committed. Their pending expiry jobs are removed in the same transaction (expiry may be nil).
func deleteVaultsOfOwner(ctx context.Context, tx pgx.Tx, q *db.Queries, expiry VaultExpiryPlanner, owner pgtype.UUID) ([]pgtype.UUID, error) {
	rows, err := q.DeleteVaultsOfOwner(ctx, owner)
	if err != nil {
		return nil, fmt.Errorf("delete vaults: %w", err)
	}
	ids := make([]pgtype.UUID, 0, len(rows))
	for _, row := range rows {
		if err := notifyVault(ctx, q, row.ID, row.Seq+1, EventVaultGone, pgtype.UUID{}); err != nil {
			return nil, err
		}
		ids = append(ids, row.ID)
	}
	if err := cancelExpiry(ctx, expiry, tx, ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func lockVault(ctx context.Context, q *db.Queries, owner, id pgtype.UUID) (db.LockOwnerVaultRow, error) {
	row, err := q.LockOwnerVault(ctx, db.LockOwnerVaultParams{ID: id, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.LockOwnerVaultRow{}, ErrNotFound
	}
	if err != nil {
		return db.LockOwnerVaultRow{}, fmt.Errorf("lock vault: %w", err)
	}
	return row, nil
}

func samePermutation(items []db.VaultItem, ids []pgtype.UUID) bool {
	if len(items) != len(ids) {
		return false
	}
	want := make(map[[16]byte]bool, len(items))
	for _, item := range items {
		want[item.ID.Bytes] = true
	}
	for _, id := range ids {
		if !id.Valid || !want[id.Bytes] {
			return false
		}
		delete(want, id.Bytes)
	}
	return len(want) == 0
}

func inTx(ctx context.Context, pool *pgxpool.Pool, fn func(q *db.Queries) error) error {
	return inTxWith(ctx, pool, func(_ pgx.Tx, q *db.Queries) error { return fn(q) })
}

// inTxWith is inTx for work that also needs the transaction itself (River's transactional API).
func inTxWith(ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx, q *db.Queries) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(tx, db.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

func detail(v db.Vault, items []db.VaultItem) VaultDetail {
	out := VaultDetail{
		VaultSummary: VaultSummary{
			ID: uuidString(v.ID), EncVaultID: v.EncVaultID, EncName: v.EncName, WrappedVKOwner: v.WrappedVkOwner,
			CreatedAt: v.CreatedAt.Time, ExpiresAt: v.ExpiresAt.Time, MaxExpiresAt: v.MaxExpiresAt.Time,
			Seq: v.Seq, ItemCount: int64(len(items)), FailedTotal: v.FailedTotal, FailedAck: v.FailedAck,
			RotationPending: v.RotationPending, AutoRotatedAt: optionalTime(v.AutoRotatedAt),
		},
		EncPassword: v.EncPassword, PwEpoch: v.PwEpoch, FailedOnEpoch: v.FailedOnEpoch,
		Bytes: v.Bytes, Items: make([]VaultItem, 0, len(items)),
	}
	for _, item := range items {
		out.Items = append(out.Items, toItem(item))
	}
	return out
}

func toItem(item db.VaultItem) VaultItem {
	return VaultItem{
		ID: uuidString(item.ID), Type: item.Type, Position: item.Position, Rev: item.Rev,
		EncPayload: item.EncPayload, State: item.State, Bytes: item.Bytes,
		ChunkCount: item.ChunkCount.Int32, ChunksReceived: int32(countBits(item.ChunksReceived)),
	}
}
