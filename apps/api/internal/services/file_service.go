package services

import (
	"context"
	"errors"
	"io"
	"math/bits"

	"github.com/jackc/pgx/v5/pgtype"
)

// File layout (plan sections 3.3 and 3.4): plaintext chunks of 4 MiB, each sealed with AES-GCM
// (nonce implied by the index), so a stored chunk is its plaintext length plus a 16-byte tag. The
// server never sees a chunk's plaintext; it checks every chunk's ciphertext length against the
// declared file size, so the vault's byte counters are exact before any byte is accepted.
const (
	FileChunkSize int64 = 4 * MiB
	ChunkTagSize  int64 = 16
	// MaxChunkCiphertextSize is the longest chunk body (a full chunk and its tag), the bound of
	// what the API reads of a request body it refuses (httpx.DrainUnreadBody).
	MaxChunkCiphertextSize = FileChunkSize + ChunkTagSize
	// HardMaxFileBytes is the ceiling of limits.fileBytes (plan section 9.1): 2 GiB, 512 chunks.
	HardMaxFileBytes = 2 * GiB
	// MaxManifestBytes caps a file manifest's ciphertext (name, type, sizes, file key).
	MaxManifestBytes = 16 * 1024
	// ItemTypeFile is a file item.
	ItemTypeFile = "file"
	// Item states.
	ItemStateUploading = "uploading"
	ItemStateReady     = "ready"
	// LimitFileBytes is a LimitError kind: a file over limits.fileBytes (Limit in bytes).
	LimitFileBytes = "fileBytes"
)

// File errors.
var (
	// ErrBadFileLayout is a declared size and chunk count that do not match the 4 MiB layout.
	ErrBadFileLayout = errors.New("file layout does not match its size")
	// ErrChunkSize is a chunk whose ciphertext length is not the one its index requires.
	ErrChunkSize = errors.New("chunk length does not match the file")
	// ErrUploadIncomplete is a complete request while chunks are missing.
	ErrUploadIncomplete = errors.New("upload incomplete")
	// ErrUploadFinished is a chunk sent to a file that is already complete.
	ErrUploadFinished = errors.New("upload already complete")
	// ErrFileNotReady is a chunk the server has not received yet of a file still uploading.
	ErrFileNotReady = errors.New("file not complete")
)

// ChunkCountFor is the number of chunks of a file of size bytes: an empty file still has one
// (empty, last) chunk, so truncation stays detectable.
func ChunkCountFor(size int64) int64 {
	if size <= 0 {
		return 1
	}
	return (size + FileChunkSize - 1) / FileChunkSize
}

// ChunkCiphertextSize is the stored length of chunk index of a file of size bytes.
func ChunkCiphertextSize(size int64, index int64) int64 {
	count := ChunkCountFor(size)
	if index < count-1 {
		return FileChunkSize + ChunkTagSize
	}
	return size - (count-1)*FileChunkSize + ChunkTagSize
}

// FileCiphertextSize is the stored total of all chunks of a file of size bytes.
func FileCiphertextSize(size int64) int64 { return size + ChunkCountFor(size)*ChunkTagSize }

// countBits counts the set bits of a received-chunk bitmap.
func countBits(bitmap []byte) int {
	n := 0
	for _, b := range bitmap {
		n += bits.OnesCount8(b)
	}
	return n
}

// bitSet reads bit index with PostgreSQL's get_bit numbering (byte index/8, bit index%8 from the
// least significant).
func bitSet(bitmap []byte, index int) bool {
	if index < 0 || index/8 >= len(bitmap) {
		return false
	}
	return bitmap[index/8]&(1<<(index%8)) != 0
}

// CreateFileInputs is a new file item: its sealed manifest and the two numbers the server needs
// to enforce the limits before any byte arrives.
type CreateFileInputs struct {
	Owner   pgtype.UUID
	VaultID pgtype.UUID
	ItemID  pgtype.UUID
	// EncPayload is the manifest sealed under the vault key (AAD = vault ID ‖ item id ‖ 1).
	EncPayload []byte
	// Size is the plaintext size; ChunkCount must be ChunkCountFor(Size).
	Size       int64
	ChunkCount int64
}

// ChunkSlot is a chunk the server is ready to receive: the checks made before reading its body.
type ChunkSlot struct {
	Owner   pgtype.UUID
	VaultID pgtype.UUID
	ItemID  pgtype.UUID
	Index   int
	// Size is the exact ciphertext length the chunk must have.
	Size int64
	// Received: the chunk is already stored (a resent chunk) — its body need not be read.
	Received bool
}

// UploadState is what a resuming browser needs: which chunks the server holds.
type UploadState struct {
	ItemID     string
	State      string
	ChunkCount int32
	Received   []int32
}

// FileService is the file side of vaults (plan section 3.4): chunked, resumable uploads by the
// owner, chunk downloads by the owner or a viewer session. Upload state lives in the item row
// (bitmap and counters) and the chunks in the blob store — never in process memory — so any
// instance takes any chunk, across restarts.
type FileService interface {
	// CreateFile stores a file item in state uploading. LimitErrors for limits.fileBytes (also
	// above HardMaxFileBytes), limits.itemsPerVault and limits.vaultBytes (counting what unfinished
	// uploads still reserve); ErrBadFileLayout; ErrItemExists.
	CreateFile(ctx context.Context, in CreateFileInputs) (ItemChange, error)
	// PrepareChunk checks a chunk before its body is read: the owner's live vault, a file still
	// uploading (ErrUploadFinished), an index in range (ErrNotFound) and room in the vault.
	PrepareChunk(ctx context.Context, owner, vaultID, itemID pgtype.UUID, index int) (ChunkSlot, error)
	// StoreChunk streams the body to the blob store (exactly slot.Size bytes, ErrChunkSize
	// otherwise), then records it under the vault lock, re-checking the vault limit, and announces
	// file.progress. A chunk already recorded is accepted and ignored (same ciphertext).
	StoreChunk(ctx context.Context, slot ChunkSlot, body io.Reader) (UploadState, error)
	// Upload lists the received chunks (resume).
	Upload(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (UploadState, error)
	// Complete marks the file ready once every chunk is stored with its exact length
	// (ErrUploadIncomplete otherwise), re-checking limits.fileBytes and limits.vaultBytes; it
	// bumps seq and announces item.upserted. Completing a ready file returns it unchanged.
	Complete(ctx context.Context, owner, vaultID, itemID pgtype.UUID) (ItemChange, error)
	// OpenOwnerChunk opens a chunk of the owner's live vault: any chunk of a complete file, or a
	// recorded chunk of an unfinished one (resume verification); ErrFileNotReady for a chunk not
	// received yet.
	OpenOwnerChunk(ctx context.Context, owner, vaultID, itemID pgtype.UUID, index int) (io.ReadCloser, int64, error)
	// OpenViewerChunk opens a chunk of a complete file of the vault the session is bound to.
	OpenViewerChunk(ctx context.Context, session ViewerSession, itemID pgtype.UUID, index int) (io.ReadCloser, int64, error)
}
