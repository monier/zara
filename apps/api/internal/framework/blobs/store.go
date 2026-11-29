// Package blobs stores file chunk ciphertext (plan sections 3.4 and 4) outside the database, in a
// volume every instance shares. The layout is BLOB_DIR/<vault id>/<item id>/<index>: the store
// never sees a name, a type or any plaintext, only opaque bytes under server-issued identifiers.
package blobs

import (
	"errors"
	"io"
	"time"
)

// ErrSizeMismatch is a chunk body whose length is not the length the upload declared.
var ErrSizeMismatch = errors.New("chunk size mismatch")

// ErrNotFound is a chunk that is not stored.
var ErrNotFound = errors.New("chunk not found")

// Store is where chunk ciphertext lives. Every method is safe to call from several instances at
// once on the same volume: a chunk is written to a private staging file first and becomes visible
// only by an atomic rename, so a reader never sees a half-written chunk, and two instances
// receiving the same chunk never interleave their bytes.
type Store interface {
	// Stage streams exactly size bytes from r to a private staging file next to the chunk. A body
	// shorter or longer than size fails with ErrSizeMismatch and leaves nothing behind. The chunk
	// is not visible until the returned Staged is committed.
	Stage(vaultID, itemID string, index int, r io.Reader, size int64) (Staged, error)
	// Open returns the chunk for reading and its length; ErrNotFound when it is not stored.
	Open(vaultID, itemID string, index int) (io.ReadCloser, int64, error)
	// Size returns the stored chunk's length; ErrNotFound when it is not stored.
	Size(vaultID, itemID string, index int) (int64, error)
	// DeleteItem removes every chunk of a file item (and its staging files). Absent is not an error.
	DeleteItem(vaultID, itemID string) error
	// DeleteVault removes every chunk of every item of a vault. Absent is not an error.
	DeleteVault(vaultID string) error
	// Vaults lists the vault ids that have a directory — for the retention job's sweep of chunk
	// directories whose vault no longer exists (draft 8).
	Vaults() ([]string, error)
	// SweepStaging removes staging files older than olderThan (left by an instance that stopped in
	// the middle of a chunk) and reports how many it removed.
	SweepStaging(olderThan time.Duration) (int, error)
}

// Staged is a chunk written to its staging file, not yet visible.
type Staged interface {
	// Commit makes the chunk visible under its final name, replacing any earlier copy (a resent
	// chunk has the same ciphertext: same key, nonce and plaintext).
	Commit() error
	// Discard removes the staging file. Safe after Commit (then a no-op).
	Discard()
}
