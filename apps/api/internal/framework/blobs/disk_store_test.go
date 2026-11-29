package blobs

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	vaultA = "11111111-1111-4111-8111-111111111111"
	itemA  = "22222222-2222-4222-8222-222222222222"
	itemB  = "33333333-3333-4333-8333-333333333333"
)

func newStore(t *testing.T) *DiskStore {
	t.Helper()
	s, err := NewDiskStore(filepath.Join(t.TempDir(), "blobs"))
	require.NoError(t, err)
	return s
}

func TestStageCommitOpen(t *testing.T) {
	s := newStore(t)
	body := bytes.Repeat([]byte{7}, 100)
	staged, err := s.Stage(vaultA, itemA, 0, bytes.NewReader(body), 100)
	require.NoError(t, err)

	_, err = s.Size(vaultA, itemA, 0)
	assert.ErrorIs(t, err, ErrNotFound, "invisible before commit")

	require.NoError(t, staged.Commit())
	staged.Discard() // no-op after commit
	r, n, err := s.Open(vaultA, itemA, 0)
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	got, _ := io.ReadAll(r)
	assert.Equal(t, int64(100), n)
	assert.Equal(t, body, got)

	entries, _ := os.ReadDir(filepath.Join(s.Root(), vaultA, itemA))
	assert.Len(t, entries, 1, "no staging file left")
}

func TestStageRefusesWrongSizes(t *testing.T) {
	s := newStore(t)
	for _, n := range []int{99, 101} {
		_, err := s.Stage(vaultA, itemA, 1, bytes.NewReader(make([]byte, n)), 100)
		assert.ErrorIs(t, err, ErrSizeMismatch)
	}
	entries, _ := os.ReadDir(filepath.Join(s.Root(), vaultA, itemA))
	assert.Empty(t, entries, "refused bodies leave nothing behind")
}

// A body that fails midway (a dropped connection) leaves nothing behind either.
func TestStageBrokenBody(t *testing.T) {
	s := newStore(t)
	broken := io.MultiReader(bytes.NewReader(make([]byte, 10)), errReader{})
	_, err := s.Stage(vaultA, itemA, 0, broken, 100)
	require.Error(t, err)
	entries, _ := os.ReadDir(filepath.Join(s.Root(), vaultA, itemA))
	assert.Empty(t, entries)
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// The largest chunk (4 MiB + tag) streams through a fixed copy buffer: the store never needs the
// body in memory, so a 2 GiB file (512 such chunks) costs the same memory as one.
func TestStageStreamsLargeChunk(t *testing.T) {
	s := newStore(t)
	const size = 4<<20 + 16
	staged, err := s.Stage(vaultA, itemA, 511, io.LimitReader(zeroReader{}, size), size)
	require.NoError(t, err)
	require.NoError(t, staged.Commit())
	n, err := s.Size(vaultA, itemA, 511)
	require.NoError(t, err)
	assert.Equal(t, int64(size), n)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestIdsCannotLeaveTheRoot(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"../x", "a/b", "", strings.ToUpper("aaaaaaaa-1111-4111-8111-111111111111")} {
		_, err := s.Stage(id, itemA, 0, bytes.NewReader(nil), 0)
		assert.Error(t, err, id)
		assert.Error(t, s.DeleteVault(id), id)
	}
	_, err := s.Stage(vaultA, itemA, -1, bytes.NewReader(nil), 0)
	assert.Error(t, err)
}

func TestDeleteItemAndVault(t *testing.T) {
	s := newStore(t)
	for _, item := range []string{itemA, itemB} {
		staged, err := s.Stage(vaultA, item, 0, bytes.NewReader([]byte("x")), 1)
		require.NoError(t, err)
		require.NoError(t, staged.Commit())
	}
	vaults, err := s.Vaults()
	require.NoError(t, err)
	assert.Equal(t, []string{vaultA}, vaults)

	require.NoError(t, s.DeleteItem(vaultA, itemA))
	_, err = s.Size(vaultA, itemA, 0)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = s.Size(vaultA, itemB, 0)
	assert.NoError(t, err)

	require.NoError(t, s.DeleteVault(vaultA))
	require.NoError(t, s.DeleteVault(vaultA), "absent is fine")
	vaults, _ = s.Vaults()
	assert.Empty(t, vaults)
}

func TestSweepStagingRemovesOnlyOldStagingFiles(t *testing.T) {
	s := newStore(t)
	staged, err := s.Stage(vaultA, itemA, 0, bytes.NewReader([]byte("abc")), 3)
	require.NoError(t, err)
	require.NoError(t, staged.Commit())
	fresh, err := s.Stage(vaultA, itemA, 1, bytes.NewReader([]byte("def")), 3)
	require.NoError(t, err)
	defer fresh.Discard()
	old, err := s.Stage(vaultA, itemB, 0, bytes.NewReader([]byte("ghi")), 3)
	require.NoError(t, err)
	oldPath := old.(*diskStaged).tmp
	past := time.Now().Add(-48 * time.Hour)
	require.NoError(t, os.Chtimes(oldPath, past, past))
	// A committed chunk is never a staging file, however old.
	chunk := filepath.Join(s.Root(), vaultA, itemA, "0")
	require.NoError(t, os.Chtimes(chunk, past, past))

	removed, err := s.SweepStaging(24 * time.Hour)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	assert.NoFileExists(t, oldPath)
	assert.FileExists(t, fresh.(*diskStaged).tmp)
	assert.FileExists(t, chunk)
}
