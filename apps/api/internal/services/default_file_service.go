package services

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/blobs"
)

// DefaultFileService implements FileService over PostgreSQL and a blob store.
type DefaultFileService struct {
	pool     *pgxpool.Pool
	settings SettingsService
	blobs    blobs.Store
	logger   *slog.Logger
}

// NewFileService returns the file service.
func NewFileService(pool *pgxpool.Pool, settings SettingsService, store blobs.Store, logger *slog.Logger) *DefaultFileService {
	return &DefaultFileService{pool: pool, settings: settings, blobs: store, logger: logger}
}

// CreateFile implements FileService.
func (s *DefaultFileService) CreateFile(ctx context.Context, in CreateFileInputs) (ItemChange, error) {
	if in.Size < 0 || in.ChunkCount != ChunkCountFor(in.Size) {
		return ItemChange{}, ErrBadFileLayout
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ItemChange{}, err
	}
	fileLimit := min(settings.FileBytes, HardMaxFileBytes)
	if in.Size > fileLimit {
		return ItemChange{}, &LimitError{Kind: LimitFileBytes, Limit: fileLimit}
	}
	manifest := int64(len(in.EncPayload))
	declared := manifest + FileCiphertextSize(in.Size)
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
		reserved, err := q.ReservedUploadBytes(ctx, in.VaultID)
		if err != nil {
			return fmt.Errorf("reserved bytes: %w", err)
		}
		if locked.Bytes+reserved+declared > settings.VaultBytes {
			return &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
		}
		item, err := q.InsertFileItem(ctx, db.InsertFileItemParams{
			ID: in.ItemID, VaultID: in.VaultID, Position: count.LastPosition + 1, EncPayload: in.EncPayload,
			ChunkCount:     pgtype.Int4{Int32: int32(in.ChunkCount), Valid: true},
			ChunksReceived: make([]byte, (in.ChunkCount+7)/8),
			FileSize:       pgtype.Int8{Int64: in.Size, Valid: true},
			DeclaredBytes:  pgtype.Int8{Int64: declared, Valid: true},
			Bytes:          manifest, Actor: uuidString(in.Owner),
		})
		if isUniqueViolation(err) {
			return ErrItemExists
		}
		if err != nil {
			return fmt.Errorf("create file item: %w", err)
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: in.VaultID, BytesDelta: manifest, Actor: uuidString(in.Owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		out = ItemChange{Item: toItem(item), Seq: bumped.Seq}
		return notifyVault(ctx, q, in.VaultID, bumped.Seq, EventItemUpserted, in.ItemID)
	})
	return out, err
}

// PrepareChunk implements FileService.
func (s *DefaultFileService) PrepareChunk(ctx context.Context, owner, vaultID, itemID pgtype.UUID, index int) (ChunkSlot, error) {
	row, err := db.New(s.pool).GetOwnerFileItem(ctx, db.GetOwnerFileItemParams{ID: itemID, VaultID: vaultID, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return ChunkSlot{}, ErrNotFound
	}
	if err != nil {
		return ChunkSlot{}, fmt.Errorf("read file item: %w", err)
	}
	if index < 0 || index >= int(row.ChunkCount.Int32) {
		return ChunkSlot{}, ErrNotFound
	}
	if row.State != ItemStateUploading {
		return ChunkSlot{}, ErrUploadFinished
	}
	slot := ChunkSlot{
		Owner: owner, VaultID: vaultID, ItemID: itemID, Index: index,
		Size: ChunkCiphertextSize(row.FileSize.Int64, int64(index)), Received: bitSet(row.ChunksReceived, index),
	}
	if slot.Received {
		return slot, nil
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ChunkSlot{}, err
	}
	if row.VaultBytes+slot.Size > settings.VaultBytes {
		return ChunkSlot{}, &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
	}
	return slot, nil
}

// StoreChunk implements FileService.
func (s *DefaultFileService) StoreChunk(ctx context.Context, slot ChunkSlot, body io.Reader) (UploadState, error) {
	if slot.Received {
		return s.Upload(ctx, slot.Owner, slot.VaultID, slot.ItemID)
	}
	vaultText, itemText := uuidString(slot.VaultID), uuidString(slot.ItemID)
	// The body goes to storage first, with no lock held: a slow upload never blocks the vault.
	staged, err := s.blobs.Stage(ctx, vaultText, itemText, slot.Index, body, slot.Size)
	if errors.Is(err, blobs.ErrSizeMismatch) {
		return UploadState{}, ErrChunkSize
	}
	if err != nil {
		return UploadState{}, err
	}
	defer staged.Discard()
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return UploadState{}, err
	}
	var out UploadState
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		locked, err := lockVault(ctx, q, slot.Owner, slot.VaultID)
		if err != nil {
			return err
		}
		item, err := q.GetFileItemForUpdate(ctx, db.GetFileItemForUpdateParams{ID: slot.ItemID, VaultID: slot.VaultID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read file item: %w", err)
		}
		if item.State != ItemStateUploading {
			return ErrUploadFinished
		}
		if bitSet(item.ChunksReceived, slot.Index) {
			// Another instance stored the same chunk meanwhile: same ciphertext, nothing to do.
			out = uploadState(item)
			return nil
		}
		if locked.Bytes+slot.Size > settings.VaultBytes {
			return &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
		}
		// Visible in storage before the bit is set; if the commit then fails, the bit stays unset
		// and the browser sends the chunk again (same bytes).
		if err := staged.Commit(ctx); err != nil {
			return err
		}
		updated, err := q.MarkChunkReceived(ctx, db.MarkChunkReceivedParams{ID: slot.ItemID, ChunkIndex: int32(slot.Index), Size: slot.Size, Actor: uuidString(slot.Owner)})
		if err != nil {
			return fmt.Errorf("record chunk: %w", err)
		}
		vault, err := q.AddVaultBytes(ctx, db.AddVaultBytesParams{ID: slot.VaultID, Size: slot.Size, Actor: uuidString(slot.Owner)})
		if err != nil {
			return fmt.Errorf("vault bytes: %w", err)
		}
		out = uploadState(updated)
		return notifyFileProgress(ctx, q, slot.VaultID, vault.Seq, slot.ItemID, FileProgress{Received: int32(len(out.Received)), ChunkCount: out.ChunkCount})
	})
	return out, err
}

// Upload implements FileService.
func (s *DefaultFileService) Upload(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (UploadState, error) {
	row, err := db.New(s.pool).GetOwnerFileItem(ctx, db.GetOwnerFileItemParams{ID: itemID, VaultID: vaultID, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return UploadState{}, ErrNotFound
	}
	if err != nil {
		return UploadState{}, fmt.Errorf("read file item: %w", err)
	}
	return UploadState{
		ItemID: uuidString(row.ID), State: row.State, ChunkCount: row.ChunkCount.Int32,
		Received: receivedIndices(row.ChunksReceived, int(row.ChunkCount.Int32)),
	}, nil
}

// Complete implements FileService.
func (s *DefaultFileService) Complete(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (ItemChange, error) {
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return ItemChange{}, err
	}
	var out ItemChange
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		locked, err := lockVault(ctx, q, owner, vaultID)
		if err != nil {
			return err
		}
		item, err := q.GetFileItemForUpdate(ctx, db.GetFileItemForUpdateParams{ID: itemID, VaultID: vaultID})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read file item: %w", err)
		}
		if item.State == ItemStateReady {
			out = ItemChange{Item: toItem(item), Seq: locked.Seq}
			return nil
		}
		count := int(item.ChunkCount.Int32)
		if countBits(item.ChunksReceived) != count {
			return ErrUploadIncomplete
		}
		// The stored bytes must be exactly the declared ones, chunk by chunk — read in one listing,
		// not one request per chunk, since the vault row is locked meanwhile.
		sizes, err := s.blobs.Sizes(ctx, uuidString(vaultID), uuidString(itemID))
		if err != nil {
			return err
		}
		for i := range count {
			size, ok := sizes[i]
			if !ok || size != ChunkCiphertextSize(item.FileSize.Int64, int64(i)) {
				return ErrUploadIncomplete
			}
		}
		fileLimit := min(settings.FileBytes, HardMaxFileBytes)
		if item.FileSize.Int64 > fileLimit {
			return &LimitError{Kind: LimitFileBytes, Limit: fileLimit}
		}
		if locked.Bytes > settings.VaultBytes {
			return &LimitError{Kind: LimitVaultBytes, Limit: settings.VaultBytes}
		}
		ready, err := q.MarkFileReady(ctx, db.MarkFileReadyParams{ID: itemID, Actor: uuidString(owner)})
		if err != nil {
			return fmt.Errorf("mark ready: %w", err)
		}
		bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: vaultID, BytesDelta: 0, Actor: uuidString(owner)})
		if err != nil {
			return fmt.Errorf("bump vault: %w", err)
		}
		out = ItemChange{Item: toItem(ready), Seq: bumped.Seq}
		return notifyVault(ctx, q, vaultID, bumped.Seq, EventItemUpserted, itemID)
	})
	return out, err
}

// OpenOwnerChunk implements FileService.
func (s *DefaultFileService) OpenOwnerChunk(ctx context.Context, owner, vaultID, itemID pgtype.UUID, index int) (io.ReadCloser, int64, error) {
	row, err := db.New(s.pool).GetOwnerFileItem(ctx, db.GetOwnerFileItemParams{ID: itemID, VaultID: vaultID, OwnerID: owner})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read file item: %w", err)
	}
	// An unfinished file: the owner may read the chunks the server recorded, so a resuming browser
	// can prove the dropped file is the one already partly uploaded (re-encrypt and compare).
	if row.State != ItemStateReady && !bitSet(row.ChunksReceived, index) {
		if index < 0 || index >= int(row.ChunkCount.Int32) {
			return nil, 0, ErrNotFound
		}
		return nil, 0, ErrFileNotReady
	}
	return s.open(ctx, vaultID, itemID, index, int(row.ChunkCount.Int32))
}

// OpenViewerChunk implements FileService.
func (s *DefaultFileService) OpenViewerChunk(ctx context.Context, session ViewerSession, itemID pgtype.UUID, index int) (io.ReadCloser, int64, error) {
	item, err := db.New(s.pool).GetSharedFileItem(ctx, db.GetSharedFileItemParams{SessionID: session.SessionID, ID: itemID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("read file item: %w", err)
	}
	return s.open(ctx, item.VaultID, itemID, index, int(item.ChunkCount.Int32))
}

func (s *DefaultFileService) open(ctx context.Context, vaultID, itemID pgtype.UUID, index, count int) (io.ReadCloser, int64, error) {
	if index < 0 || index >= count {
		return nil, 0, ErrNotFound
	}
	r, n, err := s.blobs.Open(ctx, uuidString(vaultID), uuidString(itemID), index)
	if errors.Is(err, blobs.ErrNotFound) {
		return nil, 0, ErrNotFound
	}
	return r, n, err
}

func uploadState(item db.VaultItem) UploadState {
	return UploadState{
		ItemID: uuidString(item.ID), State: item.State, ChunkCount: item.ChunkCount.Int32,
		Received: receivedIndices(item.ChunksReceived, int(item.ChunkCount.Int32)),
	}
}

func receivedIndices(bitmap []byte, count int) []int32 {
	out := make([]int32, 0, count)
	for i := range count {
		if bitSet(bitmap, i) {
			out = append(out, int32(i))
		}
	}
	return out
}

// removeBlobs deletes chunks after the transaction that deleted their rows committed. It runs
// detached from the request (a browser that leaves does not cancel it) under its own deadline. A
// failure is logged, not returned: the rows are gone, so nothing can reach the chunks, and the
// retention job's sweeps of chunks without a vault or an item remove what is left.
func removeBlobs(ctx context.Context, store blobs.Store, logger *slog.Logger, vaultIDs []pgtype.UUID, vaultID, itemID pgtype.UUID) {
	if store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), removeBlobsTimeout)
	defer cancel()
	for _, id := range vaultIDs {
		if err := store.DeleteVault(ctx, uuidString(id)); err != nil {
			logger.WarnContext(ctx, "vault chunks not removed", slog.String("vaultId", uuidString(id)), slog.String("error", err.Error()))
		}
	}
	if vaultID.Valid && itemID.Valid {
		if err := store.DeleteItem(ctx, uuidString(vaultID), uuidString(itemID)); err != nil {
			logger.WarnContext(ctx, "item chunks not removed", slog.String("itemId", uuidString(itemID)), slog.String("error", err.Error()))
		}
	}
}

// removeBlobsTimeout bounds the removal of the chunks of one deletion (a vault holds at most a
// few thousand chunks: a handful of list and batch-delete calls).
const removeBlobsTimeout = 2 * time.Minute
