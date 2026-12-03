package services

// Real-database tests of files (plan section 3.4): the upload state kept in the item row, chunks
// on a shared blob store, resume on another instance, the limits before and after bytes, exact
// chunk lengths, completion checks, deletion of chunks with their item, vault and account, and the
// viewer's access limited to its own vault. The 2 GiB path is proven with declared sizes and
// streamed chunks (io.LimitReader over zeros), never a 2 GiB buffer.

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/blobs/blobtest"
)

type fileFixture struct {
	vaultFixture
	store *blobtest.Store
	files *DefaultFileService
}

// chunkKeys lists the committed chunk keys under vault (and item, when given), relative to the
// store's prefix.
func (f fileFixture) chunkKeys(t *testing.T, parts ...string) []string {
	t.Helper()
	rest := "chunks/"
	for _, part := range parts {
		rest += part + "/"
	}
	return f.store.Keys(t, rest)
}

func newFileFixture(t *testing.T) fileFixture {
	t.Helper()
	vf := newVaultFixture(t)
	store := blobtest.NewStore(t)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	vf.vaults.WithBlobs(store)
	vf.users.WithBlobs(store)
	return fileFixture{vaultFixture: vf, store: store, files: NewFileService(vf.pool, vf.settings, store, logger)}
}

// otherInstance is a second file service on the same database and bucket: a restarted or
// another instance, holding nothing in memory from the first.
func (f fileFixture) otherInstance() *DefaultFileService {
	return NewFileService(f.pool, NewSettingsService(f.pool), f.store, slog.New(slog.NewJSONHandler(io.Discard, nil)))
}

func (f fileFixture) createFile(t *testing.T, vault string, size int64) (pgtype.UUID, ItemChange) {
	t.Helper()
	id, err := newUUID()
	require.NoError(t, err)
	out, err := f.files.CreateFile(context.Background(), CreateFileInputs{
		Owner: f.owner, VaultID: mustUUID(t, vault), ItemID: id, EncPayload: randomBytes(t, 120), Size: size, ChunkCount: ChunkCountFor(size),
	})
	require.NoError(t, err)
	return id, out
}

// chunkBody is a deterministic chunk ciphertext of the length index requires.
func chunkBody(size int64, index int) []byte {
	return bytes.Repeat([]byte{byte(index + 1)}, int(ChunkCiphertextSize(size, int64(index))))
}

func (f fileFixture) put(t *testing.T, svc *DefaultFileService, vault string, item pgtype.UUID, size int64, index int) UploadState {
	t.Helper()
	ctx := context.Background()
	slot, err := svc.PrepareChunk(ctx, f.owner, mustUUID(t, vault), item, index)
	require.NoError(t, err)
	state, err := svc.StoreChunk(ctx, slot, bytes.NewReader(chunkBody(size, index)))
	require.NoError(t, err)
	return state
}

func (f fileFixture) vaultBytes(t *testing.T, vault string) int64 {
	t.Helper()
	var n int64
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT bytes FROM vaults WHERE id = $1", vault).Scan(&n))
	return n
}

func TestFiles_LayoutArithmetic(t *testing.T) {
	assert.Equal(t, int64(1), ChunkCountFor(0))
	assert.Equal(t, int64(16), ChunkCiphertextSize(0, 0), "an empty file is one empty sealed chunk")
	assert.Equal(t, int64(1), ChunkCountFor(FileChunkSize))
	assert.Equal(t, int64(2), ChunkCountFor(FileChunkSize+1))
	assert.Equal(t, int64(512), ChunkCountFor(HardMaxFileBytes))
	assert.Equal(t, FileChunkSize+16, ChunkCiphertextSize(HardMaxFileBytes, 511), "the last chunk of 2 GiB is full")
	assert.Equal(t, int64(1+16), ChunkCiphertextSize(FileChunkSize+1, 1))
	assert.Equal(t, HardMaxFileBytes+512*16, FileCiphertextSize(HardMaxFileBytes))
}

func TestFiles_UploadCompleteDownload(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	const size = 10
	item, created := f.createFile(t, vault.ID, size)
	assert.Equal(t, ItemStateUploading, created.Item.State)
	assert.Equal(t, int32(1), created.Item.ChunkCount)
	assert.Equal(t, vault.Seq+1, created.Seq, "a new file is a change (item.upserted)")
	assert.Equal(t, int64(120), f.vaultBytes(t, vault.ID), "only the manifest is stored yet")

	state, err := f.files.Upload(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err)
	assert.Empty(t, state.Received)

	// A body of the wrong length is refused and leaves nothing.
	slot, err := f.files.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	require.NoError(t, err)
	assert.Equal(t, int64(26), slot.Size)
	_, err = f.files.StoreChunk(ctx, slot, bytes.NewReader(make([]byte, 25)))
	assert.ErrorIs(t, err, ErrChunkSize)
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	assert.ErrorIs(t, err, ErrUploadIncomplete)

	state = f.put(t, f.files, vault.ID, item, size, 0)
	assert.Equal(t, []int32{0}, state.Received)
	assert.Equal(t, int64(120+26), f.vaultBytes(t, vault.ID))
	// A resent chunk is accepted and counted once.
	slot, err = f.files.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	require.NoError(t, err)
	assert.True(t, slot.Received)
	_, err = f.files.StoreChunk(ctx, slot, bytes.NewReader(nil))
	require.NoError(t, err)
	assert.Equal(t, int64(120+26), f.vaultBytes(t, vault.ID))

	// Before completion the owner reads recorded chunks only (resume verification).
	r0, _, err := f.files.OpenOwnerChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	require.NoError(t, err)
	_ = r0.Close()

	done, err := f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err)
	assert.Equal(t, ItemStateReady, done.Item.State)
	assert.Equal(t, created.Seq+1, done.Seq, "progress never moved seq; completion does")
	again, err := f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err, "completing twice is harmless")
	assert.Equal(t, done.Seq, again.Seq)

	r, n, err := f.files.OpenOwnerChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	require.NoError(t, err)
	got, _ := io.ReadAll(r)
	_ = r.Close()
	assert.Equal(t, int64(26), n)
	assert.Equal(t, chunkBody(size, 0), got)
	_, _, err = f.files.OpenOwnerChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 1)
	assert.ErrorIs(t, err, ErrNotFound)

	_, err = f.files.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	assert.ErrorIs(t, err, ErrUploadFinished)
	// Another account cannot touch it.
	_, err = f.files.PrepareChunk(ctx, f.other, mustUUID(t, vault.ID), item, 0)
	assert.ErrorIs(t, err, ErrNotFound)
	_, _, err = f.files.OpenOwnerChunk(ctx, f.other, mustUUID(t, vault.ID), item, 0)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestFiles_AnUploadResumesOnAnotherInstanceSendingOnlyTheMissingChunks(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	size := 2*FileChunkSize + 5
	item, _ := f.createFile(t, vault.ID, size)
	f.put(t, f.files, vault.ID, item, size, 1)

	peer := f.otherInstance()
	state, err := peer.Upload(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err)
	assert.Equal(t, []int32{1}, state.Received, "the peer knows what the first instance received")
	_, _, err = peer.OpenOwnerChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
	assert.ErrorIs(t, err, ErrFileNotReady, "a chunk not received yet")
	r, n, err := peer.OpenOwnerChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 1)
	require.NoError(t, err, "a recorded chunk of an unfinished file, for the owner")
	_ = r.Close()
	assert.Equal(t, ChunkCiphertextSize(size, 1), n)
	for _, i := range []int{0, 2} {
		f.put(t, peer, vault.ID, item, size, i)
	}
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err)
	assert.Equal(t, int64(120)+FileCiphertextSize(size), f.vaultBytes(t, vault.ID))
}

func TestFiles_TheSameChunkFromTwoInstancesAtOnceIsStoredOnce(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	item, _ := f.createFile(t, vault.ID, 100)
	services := []*DefaultFileService{f.files, f.otherInstance(), f.otherInstance(), f.otherInstance()}
	var wg sync.WaitGroup
	for _, svc := range services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slot, err := svc.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), item, 0)
			if err != nil {
				return
			}
			_, _ = svc.StoreChunk(ctx, slot, bytes.NewReader(chunkBody(100, 0)))
		}()
	}
	wg.Wait()
	assert.Equal(t, int64(120+116), f.vaultBytes(t, vault.ID), "counted once")
	assert.Len(t, f.chunkKeys(t, vault.ID, uuidString(item)), 1, "one chunk")
	assert.Empty(t, f.store.Keys(t, "staging/"), "no staging leftovers")
}

func TestFiles_LimitsAreCheckedBeforeBytesAndAgainAfter(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	create := func(size, count int64) error {
		id, err := newUUID()
		require.NoError(t, err)
		_, err = f.files.CreateFile(ctx, CreateFileInputs{Owner: f.owner, VaultID: mustUUID(t, vault.ID), ItemID: id, EncPayload: randomBytes(t, 120), Size: size, ChunkCount: count})
		return err
	}

	// 2 GiB is accepted (512 chunks), one byte more is not — at the defaults.
	require.NoError(t, create(HardMaxFileBytes, 512))
	assert.Equal(t, HardMaxFileBytes, limitOf(t, create(HardMaxFileBytes+1, 513), LimitFileBytes))
	assert.ErrorIs(t, create(100, 2), ErrBadFileLayout)
	assert.ErrorIs(t, create(-1, 1), ErrBadFileLayout)
	// The last chunk of the 2 GiB file is 4 MiB + 16, streamed, never buffered.
	var big pgtype.UUID
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT id FROM vault_items WHERE vault_id = $1 AND file_size = $2", vault.ID, HardMaxFileBytes).Scan(&big))
	slot, err := f.files.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), big, 511)
	require.NoError(t, err)
	assert.Equal(t, FileChunkSize+16, slot.Size)
	_, err = f.files.StoreChunk(ctx, slot, io.LimitReader(zeros{}, slot.Size))
	require.NoError(t, err)
	_, err = f.files.PrepareChunk(ctx, f.owner, mustUUID(t, vault.ID), big, 512)
	assert.ErrorIs(t, err, ErrNotFound)

	// A lower file limit applies to new files.
	f.setLimits(t, func(s *Settings) { s.FileBytes = 1 * MiB })
	assert.Equal(t, 1*MiB, limitOf(t, create(MiB+1, 1), LimitFileBytes))

	// The vault total counts what unfinished uploads still reserve.
	other := f.createVault(t, f.owner)
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 10 * MiB })
	first, _ := f.createFile(t, other.ID, 6*MiB)
	id, _ := newUUID()
	_, err = f.files.CreateFile(ctx, CreateFileInputs{Owner: f.owner, VaultID: mustUUID(t, other.ID), ItemID: id, EncPayload: randomBytes(t, 120), Size: 6 * MiB, ChunkCount: 2})
	assert.Equal(t, 10*MiB, limitOf(t, err, LimitVaultBytes), "refused before any byte")

	// A vault over its (lowered) quota refuses the next chunk, and completion.
	f.put(t, f.files, other.ID, first, 6*MiB, 0)
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 5 * MiB })
	_, err = f.files.PrepareChunk(ctx, f.owner, mustUUID(t, other.ID), first, 1)
	assert.Equal(t, 5*MiB, limitOf(t, err, LimitVaultBytes))
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 10 * MiB })
	slot, err = f.files.PrepareChunk(ctx, f.owner, mustUUID(t, other.ID), first, 1)
	require.NoError(t, err)
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 5 * MiB })
	_, err = f.files.StoreChunk(ctx, slot, bytes.NewReader(chunkBody(6*MiB, 1)))
	assert.Equal(t, 5*MiB, limitOf(t, err, LimitVaultBytes), "re-checked under the lock after the body")
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 10 * MiB })
	f.put(t, f.files, other.ID, first, 6*MiB, 1)
	f.setLimits(t, func(s *Settings) { s.VaultBytes = 5 * MiB })
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, other.ID), first)
	assert.Equal(t, 5*MiB, limitOf(t, err, LimitVaultBytes), "and again on completion")

	// Items count files too.
	f.setLimits(t, func(s *Settings) { s.ItemsPerVault = 1 })
	third := f.createVault(t, f.owner)
	f.createFile(t, third.ID, 1)
	_, err = f.files.CreateFile(ctx, CreateFileInputs{Owner: f.owner, VaultID: mustUUID(t, third.ID), ItemID: id, EncPayload: randomBytes(t, 120), Size: 1, ChunkCount: 1})
	assert.Equal(t, int64(1), limitOf(t, err, LimitItemsPerVault))
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestFiles_CompletionChecksTheStoredBytes(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	item, _ := f.createFile(t, vault.ID, 10)
	f.put(t, f.files, vault.ID, item, 10, 0)
	require.NoError(t, f.store.DeleteItem(ctx, vault.ID, uuidString(item)))
	_, err := f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	assert.ErrorIs(t, err, ErrUploadIncomplete, "a missing chunk")

	// A stored chunk of the wrong length (altered in storage) fails completion too.
	f.store.Put(t, blobtest.ChunkKey(vault.ID, uuidString(item), 0), make([]byte, 3))
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, vault.ID), item)
	assert.ErrorIs(t, err, ErrUploadIncomplete, "a chunk of the wrong length")
}

func TestFiles_DeletingAnItemAVaultOrAnAccountRemovesTheChunks(t *testing.T) {
	f := newFileFixture(t)
	ctx := context.Background()
	exists := func(parts ...string) bool { return len(f.chunkKeys(t, parts...)) > 0 }
	vault := f.createVault(t, f.owner)
	item, _ := f.createFile(t, vault.ID, 10)
	f.put(t, f.files, vault.ID, item, 10, 0)
	kept, _ := f.createFile(t, vault.ID, 10)
	f.put(t, f.files, vault.ID, kept, 10, 0)
	_, err := f.vaults.DeleteItem(ctx, f.owner, mustUUID(t, vault.ID), item)
	require.NoError(t, err)
	assert.False(t, exists(vault.ID, uuidString(item)))
	assert.True(t, exists(vault.ID, uuidString(kept)))
	assert.Equal(t, int64(120+26), f.vaultBytes(t, vault.ID), "its bytes left the vault total")

	require.NoError(t, f.vaults.Delete(ctx, f.owner, mustUUID(t, vault.ID)))
	assert.False(t, exists(vault.ID))

	for _, reset := range []bool{true, false} {
		v := f.createVault(t, f.owner)
		it, _ := f.createFile(t, v.ID, 10)
		f.put(t, f.files, v.ID, it, 10, 0)
		if reset {
			_, err = f.users.ResetPassword(ctx, ResetPasswordInputs{Actor: f.adminID(t), ID: f.owner, Keys: keyMaterial(t)})
		} else {
			err = f.users.Delete(ctx, f.adminID(t), f.owner)
		}
		require.NoError(t, err)
		assert.False(t, exists(v.ID), "reset=%v", reset)
	}
}

func TestFiles_ProgressIsAnnouncedWithoutMovingSeq(t *testing.T) {
	f := newFileFixture(t)
	hub := startHub(t, f.vaultFixture)
	vault := f.createVault(t, f.owner)
	sub := hub.Subscribe(vault.ID)
	defer sub.Close()
	size := FileChunkSize + 1
	item, created := f.createFile(t, vault.ID, size)
	assert.Equal(t, EventItemUpserted, receive(t, sub).Type)
	f.put(t, f.files, vault.ID, item, size, 1)
	event := receive(t, sub)
	assert.Equal(t, EventFileProgress, event.Type)
	assert.Equal(t, created.Seq, event.Seq)
	require.NotNil(t, event.Progress)
	assert.Equal(t, FileProgress{Received: 1, ChunkCount: 2}, *event.Progress)
	assert.Equal(t, uuidString(item), event.ItemID)
}

func TestFiles_AViewerReadsCompleteFilesOfItsOwnVaultOnly(t *testing.T) {
	sf := newShareFixture(t)
	ctx := context.Background()
	store := blobtest.NewStore(t)
	f := fileFixture{vaultFixture: sf.vaultFixture, store: store, files: NewFileService(sf.pool, sf.settings, store, slog.New(slog.NewJSONHandler(io.Discard, nil)))}

	viewer, address := sf.viewer(t)
	unlocked, err := sf.unlock(viewer, address, sf.verifier)
	require.NoError(t, err)
	session, err := sf.shares.ResolveSession(ctx, sf.tag, unlocked.Token)
	require.NoError(t, err)

	mine, _ := f.createFile(t, sf.vault.ID, 10)
	f.put(t, f.files, sf.vault.ID, mine, 10, 0)
	_, _, err = f.files.OpenViewerChunk(ctx, session, mine, 0)
	assert.ErrorIs(t, err, ErrNotFound, "not before completion")
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, sf.vault.ID), mine)
	require.NoError(t, err)
	r, _, err := f.files.OpenViewerChunk(ctx, session, mine, 0)
	require.NoError(t, err)
	_ = r.Close()

	otherVault := f.createVault(t, f.owner)
	theirs, _ := f.createFile(t, otherVault.ID, 10)
	f.put(t, f.files, otherVault.ID, theirs, 10, 0)
	_, err = f.files.Complete(ctx, f.owner, mustUUID(t, otherVault.ID), theirs)
	require.NoError(t, err)
	_, _, err = f.files.OpenViewerChunk(ctx, session, theirs, 0)
	assert.ErrorIs(t, err, ErrNotFound, "another vault's file")
}
