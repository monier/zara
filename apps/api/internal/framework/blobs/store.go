// Package blobs stores file chunk ciphertext (plan sections 3.4 and 4) outside the database, in one
// private bucket of an S3-compatible service that every instance shares
// (temp/s3-storage/plan.md sections 2 and 3). Keys are built from server-issued identifiers only:
// the store never sees a name, a type or any plaintext, only opaque bytes.
package blobs

import (
	"context"
	"errors"
	"io"
	"time"
)

// ErrSizeMismatch is a chunk body whose length is not the length the upload declared.
var ErrSizeMismatch = errors.New("chunk size mismatch")

// ErrNotFound is a chunk that is not stored.
var ErrNotFound = errors.New("chunk not found")

// ErrUnavailable wraps every failure of the storage service itself (unreachable, timing out,
// refusing the credentials): the request may succeed later, so the API answers 503.
var ErrUnavailable = errors.New("chunk storage unavailable")

// Store is where chunk ciphertext lives. Every method is safe to call from several instances at
// once: a chunk is written under a private staging key first and becomes visible under its final
// key only when committed, so a reader never sees a half-written chunk, two instances receiving
// the same chunk never mix their bytes, and a chunk refused after it was received never replaces
// a stored one.
type Store interface {
	// Stage streams exactly size bytes from r under a private staging key. A body shorter or
	// longer than size fails with ErrSizeMismatch and leaves nothing behind. The chunk is not
	// visible until the returned Staged is committed.
	Stage(ctx context.Context, vaultID, itemID string, index int, r io.Reader, size int64) (Staged, error)
	// Open returns the chunk for reading and its length; ErrNotFound when it is not stored.
	Open(ctx context.Context, vaultID, itemID string, index int) (io.ReadCloser, int64, error)
	// Sizes returns the length of every stored chunk of a file item, by index, in one listing.
	Sizes(ctx context.Context, vaultID, itemID string) (map[int]int64, error)
	// DeleteItem removes every chunk of a file item. Absent is not an error.
	DeleteItem(ctx context.Context, vaultID, itemID string) error
	// DeleteVault removes every chunk of every item of a vault. Absent is not an error.
	DeleteVault(ctx context.Context, vaultID string) error
	// Vaults lists the vault ids that have chunks — for the retention job's sweep of chunks whose
	// vault no longer exists.
	Vaults(ctx context.Context) ([]string, error)
	// Items lists the item ids that have chunks in a vault — for the sweep of chunks whose item no
	// longer exists.
	Items(ctx context.Context, vaultID string) ([]string, error)
	// SweepStaging removes staging objects older than olderThan (left by an instance that stopped
	// in the middle of a chunk, or whose cleanup failed) and reports how many it removed.
	SweepStaging(ctx context.Context, olderThan time.Duration) (int, error)
}

// Staged is a chunk written under its staging key, not yet visible.
type Staged interface {
	// Commit makes the chunk visible under its final key, replacing any earlier copy (a resent
	// chunk has the same ciphertext: same key, nonce and plaintext).
	Commit(ctx context.Context) error
	// Discard removes the staging object. Safe after Commit (then a no-op).
	Discard()
}
