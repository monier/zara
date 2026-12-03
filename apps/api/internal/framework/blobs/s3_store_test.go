package blobs_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/blobs"
	"zara/api/internal/framework/blobs/blobtest"
)

const (
	vaultA = "11111111-1111-4111-8111-111111111111"
	vaultB = "44444444-4444-4444-8444-444444444444"
	itemA  = "22222222-2222-4222-8222-222222222222"
	itemB  = "33333333-3333-4333-8333-333333333333"
)

func TestMain(m *testing.M) {
	code := m.Run()
	blobtest.Terminate()
	os.Exit(code)
}

var ctx = context.Background()

func stage(t *testing.T, s *blobtest.Store, vault, item string, index int, body []byte) blobs.Staged {
	t.Helper()
	staged, err := s.Stage(ctx, vault, item, index, bytes.NewReader(body), int64(len(body)))
	require.NoError(t, err)
	return staged
}

func TestStageCommitOpen(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	body := bytes.Repeat([]byte{7}, 100)
	staged := stage(t, s, vaultA, itemA, 0, body)

	_, _, err := s.Open(ctx, vaultA, itemA, 0)
	assert.ErrorIs(t, err, blobs.ErrNotFound, "invisible before commit")
	assert.Empty(t, s.Keys(t, "chunks/"))
	assert.Len(t, s.Keys(t, "staging/"), 1)

	require.NoError(t, staged.Commit(ctx))
	staged.Discard() // no-op after commit
	r, n, err := s.Open(ctx, vaultA, itemA, 0)
	require.NoError(t, err)
	defer func() { _ = r.Close() }()
	got, _ := io.ReadAll(r)
	assert.Equal(t, int64(100), n)
	assert.Equal(t, body, got)

	assert.Equal(t, []string{blobtest.ChunkKey(vaultA, itemA, 0)}, s.Keys(t, ""), "no staging object left")
}

func TestDiscardRemovesTheStagingObject(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	staged := stage(t, s, vaultA, itemA, 0, []byte("abc"))
	staged.Discard()
	assert.Empty(t, s.Keys(t, ""))
}

func TestStageRefusesWrongSizes(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	for _, n := range []int{0, 99, 101, 4096} {
		_, err := s.Stage(ctx, vaultA, itemA, 1, bytes.NewReader(make([]byte, n)), 100)
		assert.ErrorIs(t, err, blobs.ErrSizeMismatch, "body of %d bytes", n)
	}
	assert.Empty(t, s.Keys(t, ""), "refused bodies leave nothing behind")
}

// A body that fails midway (a dropped connection) leaves nothing behind either.
func TestStageBrokenBody(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	broken := io.MultiReader(bytes.NewReader(make([]byte, 10)), errReader{})
	_, err := s.Stage(ctx, vaultA, itemA, 0, broken, 100)
	require.Error(t, err)
	assert.NotErrorIs(t, err, blobs.ErrUnavailable, "the browser's fault, not the storage's")
	assert.Empty(t, s.Keys(t, ""))
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("connection reset") }

// The largest chunk (4 MiB + tag) streams to the service: the store never holds the body in
// memory, so a 2 GiB file (512 such chunks) costs the same memory as one.
func TestStageStreamsLargeChunk(t *testing.T) {
	s := blobtest.NewStore(t)
	const size = 4<<20 + 16
	// Warm the client's connection pool so the measure is the PUT itself.
	stage(t, s, vaultA, itemA, 0, []byte("warm")).Discard()

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	staged, err := s.Stage(ctx, vaultA, itemA, 511, io.LimitReader(zeroReader{}, size), size)
	runtime.ReadMemStats(&after)
	require.NoError(t, err)
	allocated := after.TotalAlloc - before.TotalAlloc
	assert.Less(t, allocated, uint64(size/2), "a %d-byte chunk allocated %d bytes: it was buffered, not streamed", size, allocated)

	require.NoError(t, staged.Commit(ctx))
	sizes, err := s.Sizes(ctx, vaultA, itemA)
	require.NoError(t, err)
	assert.Equal(t, map[int]int64{511: size}, sizes)
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestIdsCannotLeaveTheirKeys(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	for _, id := range []string{"../x", "a/b", "", strings.ToUpper("aaaaaaaa-1111-4111-8111-111111111111"), vaultA + "/.."} {
		_, err := s.Stage(ctx, id, itemA, 0, bytes.NewReader(nil), 0)
		assert.Error(t, err, id)
		_, err = s.Stage(ctx, vaultA, id, 0, bytes.NewReader(nil), 0)
		assert.Error(t, err, id)
		assert.Error(t, s.DeleteVault(ctx, id), id)
		assert.Error(t, s.DeleteItem(ctx, vaultA, id), id)
		_, err = s.Items(ctx, id)
		assert.Error(t, err, id)
		_, _, err = s.Open(ctx, id, itemA, 0)
		assert.ErrorIs(t, err, blobs.ErrNotFound, id)
	}
	_, err := s.Stage(ctx, vaultA, itemA, -1, bytes.NewReader(nil), 0)
	assert.Error(t, err)
	assert.Empty(t, s.Keys(t, ""))
}

// Two instances receiving the same chunk at once: each stages under its own key, both commit, and
// the chunk is whole.
func TestConcurrentStagesOfTheSameChunk(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	body := bytes.Repeat([]byte("zara"), 64<<10)
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			staged, err := s.Stage(ctx, vaultA, itemA, 3, bytes.NewReader(body), int64(len(body)))
			if err == nil {
				err = staged.Commit(ctx)
			}
			errs[i] = err
		}()
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	assert.Equal(t, body, s.Get(t, blobtest.ChunkKey(vaultA, itemA, 3)))
	assert.Equal(t, []string{blobtest.ChunkKey(vaultA, itemA, 3)}, s.Keys(t, ""))
}

func TestDeleteItemAndVault(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	for _, item := range []string{itemA, itemB} {
		require.NoError(t, stage(t, s, vaultA, item, 0, []byte("x")).Commit(ctx))
	}
	require.NoError(t, stage(t, s, vaultB, itemA, 0, []byte("y")).Commit(ctx))
	vaults, err := s.Vaults(ctx)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{vaultA, vaultB}, vaults)
	items, err := s.Items(ctx, vaultA)
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{itemA, itemB}, items)

	require.NoError(t, s.DeleteItem(ctx, vaultA, itemA))
	_, _, err = s.Open(ctx, vaultA, itemA, 0)
	assert.ErrorIs(t, err, blobs.ErrNotFound)
	items, _ = s.Items(ctx, vaultA)
	assert.Equal(t, []string{itemB}, items)

	require.NoError(t, s.DeleteVault(ctx, vaultA))
	require.NoError(t, s.DeleteVault(ctx, vaultA), "absent is fine")
	require.NoError(t, s.DeleteItem(ctx, vaultA, itemB), "absent is fine")
	vaults, _ = s.Vaults(ctx)
	assert.Equal(t, []string{vaultB}, vaults, "another vault is untouched")
}

// Listings and deletions page past the service's 1000-key pages and batches.
func TestListingsAndDeletesPagePastAThousandKeys(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	const n = 1003
	var wg sync.WaitGroup
	sem := make(chan struct{}, 32)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			s.Put(t, blobtest.ChunkKey(vaultA, itemA, i), []byte{1})
		}()
	}
	wg.Wait()
	sizes, err := s.Sizes(ctx, vaultA, itemA)
	require.NoError(t, err)
	assert.Len(t, sizes, n)
	assert.Equal(t, int64(1), sizes[n-1])

	require.NoError(t, s.DeleteVault(ctx, vaultA))
	assert.Empty(t, s.Keys(t, ""))
}

// Instances with different prefixes share one bucket without seeing each other's chunks.
func TestPrefixesIsolateInstances(t *testing.T) {
	t.Parallel()
	one, two := blobtest.NewStore(t), blobtest.NewStore(t)
	require.NoError(t, stage(t, one, vaultA, itemA, 0, []byte("one")).Commit(ctx))
	vaults, err := two.Vaults(ctx)
	require.NoError(t, err)
	assert.Empty(t, vaults)
	_, _, err = two.Open(ctx, vaultA, itemA, 0)
	assert.ErrorIs(t, err, blobs.ErrNotFound)
	require.NoError(t, two.DeleteVault(ctx, vaultA))
	assert.Len(t, one.Keys(t, "chunks/"), 1)
}

func TestSweepStagingRemovesOnlyOldStagingObjects(t *testing.T) {
	t.Parallel()
	s := blobtest.NewStore(t)
	require.NoError(t, stage(t, s, vaultA, itemA, 0, []byte("abc")).Commit(ctx))
	old := stage(t, s, vaultA, itemB, 0, []byte("ghi"))
	defer old.Discard()
	// Object times have a one-second resolution: let the first ones age past the threshold.
	time.Sleep(3 * time.Second)
	fresh := stage(t, s, vaultA, itemA, 1, []byte("def"))
	defer fresh.Discard()

	removed, err := s.SweepStaging(ctx, 2*time.Second)
	require.NoError(t, err)
	assert.Equal(t, 1, removed)
	staging := s.Keys(t, "staging/")
	require.Len(t, staging, 1)
	assert.Contains(t, staging[0], itemA+"/1-", "the fresh staging object stays")
	assert.Equal(t, []string{blobtest.ChunkKey(vaultA, itemA, 0)}, s.Keys(t, "chunks/"), "a committed chunk is never swept, however old")
}

// A stopped service gives ErrUnavailable within the calls' deadlines — never a hang — and the
// readiness probe says so; once it is back, everything works again.
func TestAStoppedServiceIsUnavailableNotAHang(t *testing.T) {
	t.Parallel()
	server, err := blobtest.Start(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = server.Container.Terminate(context.Background()) })
	s := blobtest.NewStoreOn(t, server)
	require.NoError(t, stage(t, s, vaultA, itemA, 0, []byte("abc")).Commit(ctx))

	timeout := 5 * time.Second
	require.NoError(t, server.Container.Stop(ctx, &timeout))

	started := time.Now()
	assert.ErrorIs(t, s.Check(ctx), blobs.ErrUnavailable)
	_, err = s.Stage(ctx, vaultA, itemA, 1, bytes.NewReader([]byte("x")), 1)
	assert.ErrorIs(t, err, blobs.ErrUnavailable)
	_, _, err = s.Open(ctx, vaultA, itemA, 0)
	assert.ErrorIs(t, err, blobs.ErrUnavailable)
	_, err = s.Sizes(ctx, vaultA, itemA)
	assert.ErrorIs(t, err, blobs.ErrUnavailable)
	assert.ErrorIs(t, s.DeleteVault(ctx, vaultA), blobs.ErrUnavailable)
	assert.Less(t, time.Since(started), 2*time.Minute, "every call gave up within its deadline")

	require.NoError(t, server.Container.Start(ctx))
	// The mapped port may change on restart: a store on the new endpoint finds the chunk again.
	endpoint, err := server.Container.PortEndpoint(ctx, "7070/tcp", "http")
	require.NoError(t, err)
	server.Endpoint = endpoint
	again := blobtest.NewStoreOn(t, server)
	require.NoError(t, again.Check(ctx))
	_, err = again.Sizes(ctx, vaultA, itemA)
	require.NoError(t, err, fmt.Sprintf("the service answers again at %s", endpoint))
}

func TestNewS3StoreRefusesAnUnusableBucket(t *testing.T) {
	t.Parallel()
	server := blobtest.Shared(t)
	shortCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	_, err := blobs.NewS3Store(shortCtx, blobs.S3Options{
		Endpoint: server.Endpoint, Region: "us-east-1", Bucket: "no-such-bucket",
		AccessKeyID: "test-access", SecretAccessKey: "test-secret-not-a-credential", ForcePathStyle: true,
	}, discardLogger())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "test-secret-not-a-credential")
}
