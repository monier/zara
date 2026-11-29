package blobs

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// idPattern accepts only canonical lower-case UUIDs: no path separator, no "..", nothing a caller
// could use to leave BLOB_DIR.
var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// stagingPrefix marks staging files; Open and Size never return them.
const stagingPrefix = ".staging-"

// DiskStore is the Store on a local or mounted directory (a Compose volume shared by every
// instance). Directories are 0700 and files 0600: only the API's user reads them.
type DiskStore struct {
	root string
}

// NewDiskStore returns a store under root, creating it if needed, and checks that it is writable
// (the API refuses to start otherwise: an instance that cannot store chunks must not take uploads).
func NewDiskStore(root string) (*DiskStore, error) {
	if root == "" {
		return nil, errors.New("blob directory not set")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("blob directory: %w", err)
	}
	if err := os.MkdirAll(abs, 0o700); err != nil {
		return nil, fmt.Errorf("blob directory: %w", err)
	}
	probe, err := os.CreateTemp(abs, stagingPrefix+"probe-*")
	if err != nil {
		return nil, fmt.Errorf("blob directory is not writable: %w", err)
	}
	name := probe.Name()
	_ = probe.Close()
	_ = os.Remove(name)
	return &DiskStore{root: abs}, nil
}

// Root is the store's directory.
func (s *DiskStore) Root() string { return s.root }

func (s *DiskStore) itemDir(vaultID, itemID string) (string, error) {
	if !idPattern.MatchString(vaultID) || !idPattern.MatchString(itemID) {
		return "", fmt.Errorf("invalid blob id")
	}
	return filepath.Join(s.root, vaultID, itemID), nil
}

func (s *DiskStore) chunkPath(vaultID, itemID string, index int) (string, error) {
	if index < 0 {
		return "", fmt.Errorf("invalid chunk index")
	}
	dir, err := s.itemDir(vaultID, itemID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, strconv.Itoa(index)), nil
}

// Stage implements Store. The body is copied in 32 KiB steps (io.Copy): memory stays flat whatever
// the chunk size, and the file is synced before it can be committed.
func (s *DiskStore) Stage(vaultID, itemID string, index int, r io.Reader, size int64) (Staged, error) {
	final, err := s.chunkPath(vaultID, itemID, index)
	if err != nil {
		return nil, err
	}
	if size < 0 {
		return nil, ErrSizeMismatch
	}
	dir := filepath.Dir(final)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("chunk directory: %w", err)
	}
	f, err := os.CreateTemp(dir, stagingPrefix+strconv.Itoa(index)+"-*")
	if err != nil {
		return nil, fmt.Errorf("staging file: %w", err)
	}
	staged := &diskStaged{tmp: f.Name(), final: final}
	n, copyErr := io.Copy(f, io.LimitReader(r, size+1))
	syncErr := f.Sync()
	closeErr := f.Close()
	switch {
	case copyErr != nil:
		staged.Discard()
		return nil, fmt.Errorf("write chunk: %w", copyErr)
	case n != size:
		staged.Discard()
		return nil, ErrSizeMismatch
	case syncErr != nil:
		staged.Discard()
		return nil, fmt.Errorf("sync chunk: %w", syncErr)
	case closeErr != nil:
		staged.Discard()
		return nil, fmt.Errorf("close chunk: %w", closeErr)
	}
	return staged, nil
}

// Open implements Store.
func (s *DiskStore) Open(vaultID, itemID string, index int) (io.ReadCloser, int64, error) {
	path, err := s.chunkPath(vaultID, itemID, index)
	if err != nil {
		return nil, 0, ErrNotFound
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, fmt.Errorf("open chunk: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, 0, fmt.Errorf("stat chunk: %w", err)
	}
	return f, info.Size(), nil
}

// Size implements Store.
func (s *DiskStore) Size(vaultID, itemID string, index int) (int64, error) {
	path, err := s.chunkPath(vaultID, itemID, index)
	if err != nil {
		return 0, ErrNotFound
	}
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("stat chunk: %w", err)
	}
	return info.Size(), nil
}

// DeleteItem implements Store.
func (s *DiskStore) DeleteItem(vaultID, itemID string) error {
	dir, err := s.itemDir(vaultID, itemID)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete item chunks: %w", err)
	}
	return nil
}

// DeleteVault implements Store.
func (s *DiskStore) DeleteVault(vaultID string) error {
	if !idPattern.MatchString(vaultID) {
		return fmt.Errorf("invalid blob id")
	}
	if err := os.RemoveAll(filepath.Join(s.root, vaultID)); err != nil {
		return fmt.Errorf("delete vault chunks: %w", err)
	}
	return nil
}

// Vaults implements Store.
func (s *DiskStore) Vaults() ([]string, error) {
	entries, err := os.ReadDir(s.root)
	if err != nil {
		return nil, fmt.Errorf("list blob directory: %w", err)
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() && idPattern.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// SweepStaging implements Store. It looks only where staging files are written
// (<vault>/<item>/.staging-*), and a staging file in use is younger than olderThan: a chunk copy
// never takes a day.
func (s *DiskStore) SweepStaging(olderThan time.Duration) (int, error) {
	vaults, err := s.Vaults()
	if err != nil {
		return 0, err
	}
	cutoff := time.Now().Add(-olderThan)
	removed := 0
	for _, vault := range vaults {
		items, err := os.ReadDir(filepath.Join(s.root, vault))
		if err != nil {
			continue // removed meanwhile
		}
		for _, item := range items {
			if !item.IsDir() || !idPattern.MatchString(item.Name()) {
				continue
			}
			dir := filepath.Join(s.root, vault, item.Name())
			files, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, f := range files {
				if f.IsDir() || !strings.HasPrefix(f.Name(), stagingPrefix) {
					continue
				}
				info, err := f.Info()
				if err != nil || info.ModTime().After(cutoff) {
					continue
				}
				if err := os.Remove(filepath.Join(dir, f.Name())); err == nil {
					removed++
				}
			}
		}
	}
	return removed, nil
}

type diskStaged struct {
	tmp       string
	final     string
	committed bool
}

func (d *diskStaged) Commit() error {
	if err := os.Rename(d.tmp, d.final); err != nil {
		return fmt.Errorf("commit chunk: %w", err)
	}
	d.committed = true
	return nil
}

func (d *diskStaged) Discard() {
	if !d.committed {
		_ = os.Remove(d.tmp)
	}
}
