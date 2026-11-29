package services

// Real-database tests of the viewer side (plan section 6.2): only failed attempts count; 3 per
// viewer per rolling 24 h with 30 s between them, enforced under the vault's row lock (also under
// concurrency); the owner warning; automatic rotation at 20 failures on one password; rotation
// revoking viewer sessions without resetting the per-viewer limit; viewer sessions bound to the
// password generation. A ManualClock stands in for the share clock, so nothing sleeps.

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/security"
)

type shareFixture struct {
	vaultFixture
	shares   *DefaultShareService
	clock    *ManualClock
	vault    VaultDetail
	tag      []byte
	verifier []byte
}

func newShareFixture(t *testing.T) shareFixture {
	t.Helper()
	vf := newVaultFixture(t)
	clock := NewManualClock(time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	shares := NewShareService(vf.pool, NewPostgresRateLimiter(vf.pool), security.NewKeyedHasher("share-test-secret-share-test-secret"), clock,
		slog.New(slog.NewJSONHandler(io.Discard, nil)))
	in := vf.newVaultInputs(t, vf.owner)
	vault, err := vf.vaults.Create(context.Background(), in)
	require.NoError(t, err)
	return shareFixture{vaultFixture: vf, shares: shares, clock: clock, vault: vault, tag: in.Tag, verifier: in.Verifier}
}

var addressCounter struct {
	sync.Mutex
	n int
}

// newAddress is a distinct client address, so per-address limits never couple the viewers.
func newAddress() string {
	addressCounter.Lock()
	defer addressCounter.Unlock()
	addressCounter.n++
	return fmt.Sprintf("198.51.%d.%d", addressCounter.n/250, addressCounter.n%250+1)
}

// viewer issues a new viewer identifier through hello.
func (f shareFixture) viewer(t *testing.T) (pgtype.UUID, string) {
	t.Helper()
	address := newAddress()
	out, err := f.shares.Hello(context.Background(), HelloInputs{Tag: f.tag, ClientAddress: address})
	require.NoError(t, err)
	require.True(t, out.Issued)
	require.True(t, out.Found)
	return out.ViewerID, address
}

func (f shareFixture) unlock(viewer pgtype.UUID, address string, verifier []byte) (UnlockOutputs, error) {
	return f.shares.Unlock(context.Background(), UnlockInputs{Tag: f.tag, ViewerID: viewer, PwEpoch: f.vault.PwEpoch, Verifier: verifier, ClientAddress: address})
}

func (f shareFixture) wrong(t *testing.T) []byte { return randomBytes(t, 32) }

func (f shareFixture) counters(t *testing.T) (total, onEpoch int32, pending bool) {
	t.Helper()
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT failed_total, failed_on_epoch, rotation_pending FROM vaults WHERE id = $1", f.vault.ID).
		Scan(&total, &onEpoch, &pending))
	return
}

func attemptKind(t *testing.T, err error) AttemptError {
	t.Helper()
	var attempt *AttemptError
	require.ErrorAs(t, err, &attempt)
	return *attempt
}

func TestShare_HelloIssuesAViewerAndAnswersUnknownAndExpiredTagsAlike(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	viewer, address := f.viewer(t)

	again, err := f.shares.Hello(ctx, HelloInputs{Tag: f.tag, ViewerID: viewer, ClientAddress: address})
	require.NoError(t, err)
	assert.False(t, again.Issued, "a known viewer keeps its identifier")
	assert.Equal(t, 3, again.State.AttemptsLeft)
	assert.Nil(t, again.State.RetryAt)
	assert.Equal(t, int32(1), again.PwEpoch)

	unknown, err := f.shares.Hello(ctx, HelloInputs{Tag: randomBytes(t, 16), ViewerID: viewer, ClientAddress: address})
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE vaults SET expires_at = now() - interval '1 second' WHERE id = $1", f.vault.ID)
	require.NoError(t, err)
	expired, err := f.shares.Hello(ctx, HelloInputs{Tag: f.tag, ViewerID: viewer, ClientAddress: address})
	require.NoError(t, err)
	assert.Equal(t, unknown, expired, "unknown and expired tags are the same answer")
	assert.False(t, expired.Found)
	_, err = f.unlock(viewer, address, f.verifier)
	assert.ErrorIs(t, err, ErrNotFound, "the right password opens no expired vault")
}

func TestShare_OnlyFailuresCountWithA30SecondWaitAndA24HourLock(t *testing.T) {
	f := newShareFixture(t)
	viewer, address := f.viewer(t)
	first := f.clock.now

	attempt := attemptKind(t, func() error { _, err := f.unlock(viewer, address, f.wrong(t)); return err }())
	assert.Equal(t, AttemptWrong, attempt.Kind)
	assert.Equal(t, 2, attempt.State.AttemptsLeft)
	require.NotNil(t, attempt.State.RetryAt)
	assert.Equal(t, first.Add(30*time.Second), *attempt.State.RetryAt)

	// Inside the wait: refused, neither compared nor counted — even the right password.
	f.clock.Advance(29 * time.Second)
	_, err := f.unlock(viewer, address, f.verifier)
	assert.Equal(t, AttemptWait, attemptKind(t, err).Kind)
	total, _, _ := f.counters(t)
	assert.Equal(t, int32(1), total)

	f.clock.Advance(time.Second)
	assert.Equal(t, AttemptWrong, attemptKind(t, func() error { _, err := f.unlock(viewer, address, f.wrong(t)); return err }()).Kind)
	f.clock.Advance(30 * time.Second)
	third := attemptKind(t, func() error { _, err := f.unlock(viewer, address, f.wrong(t)); return err }())
	assert.Equal(t, AttemptWrong, third.Kind)
	assert.Equal(t, 0, third.State.AttemptsLeft)
	require.NotNil(t, third.State.LockedUntil)
	assert.Equal(t, first.Add(24*time.Hour), *third.State.LockedUntil, "locked until the oldest of the three is 24 h old")

	// A fourth attempt, right or wrong, is refused and not counted for the whole lock.
	f.clock.Advance(23 * time.Hour)
	_, err = f.unlock(viewer, address, f.verifier)
	assert.Equal(t, AttemptLocked, attemptKind(t, err).Kind)
	total, onEpoch, _ := f.counters(t)
	assert.Equal(t, int32(3), total)
	assert.Equal(t, int32(3), onEpoch)

	// Rolling window: once the first failure is 24 h old, one attempt is back.
	f.clock.Set(first.Add(24*time.Hour - time.Second))
	_, err = f.unlock(viewer, address, f.verifier)
	assert.Equal(t, AttemptLocked, attemptKind(t, err).Kind)
	f.clock.Set(first.Add(24 * time.Hour))
	hello, err := f.shares.Hello(context.Background(), HelloInputs{Tag: f.tag, ViewerID: viewer, ClientAddress: address})
	require.NoError(t, err)
	assert.Equal(t, 1, hello.State.AttemptsLeft)
	assert.Nil(t, hello.State.LockedUntil)
	opened, err := f.unlock(viewer, address, f.verifier)
	require.NoError(t, err, "the right password opens it once the lock ends")
	assert.NotEmpty(t, opened.Token)
}

func TestShare_ANewViewerHasThreeFreshAttempts(t *testing.T) {
	f := newShareFixture(t)
	a, addrA := f.viewer(t)
	for range 3 {
		_, err := f.unlock(a, addrA, f.wrong(t))
		require.Equal(t, AttemptWrong, attemptKind(t, err).Kind)
		f.clock.Advance(31 * time.Second)
	}
	b, addrB := f.viewer(t)
	hello, err := f.shares.Hello(context.Background(), HelloInputs{Tag: f.tag, ViewerID: b, ClientAddress: addrB})
	require.NoError(t, err)
	assert.Equal(t, 3, hello.State.AttemptsLeft)
	_, err = f.unlock(b, addrB, f.verifier)
	require.NoError(t, err)
}

func TestShare_WrongEpochAndMalformedVerifierAreCountedLikeAWrongPassword(t *testing.T) {
	f := newShareFixture(t)
	viewer, address := f.viewer(t)
	_, err := f.shares.Unlock(context.Background(), UnlockInputs{Tag: f.tag, ViewerID: viewer, PwEpoch: 2, Verifier: f.verifier, ClientAddress: address})
	wrongEpoch := attemptKind(t, err)
	f.clock.Advance(31 * time.Second)
	_, err = f.unlock(viewer, address, []byte("short"))
	malformed := attemptKind(t, err)
	assert.Equal(t, AttemptWrong, wrongEpoch.Kind)
	assert.Equal(t, AttemptWrong, malformed.Kind)
	total, _, _ := f.counters(t)
	assert.Equal(t, int32(2), total)

	_, err = f.shares.Unlock(context.Background(), UnlockInputs{Tag: f.tag, PwEpoch: 1, Verifier: f.verifier, ClientAddress: address})
	assert.ErrorIs(t, err, ErrViewerRequired, "no unlock without a viewer identifier")
}

func TestShare_ConcurrentGuessesOfOneViewerCountOnce(t *testing.T) {
	f := newShareFixture(t)
	viewer, address := f.viewer(t)
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.unlock(viewer, address, f.wrong(t))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	kinds := map[string]int{}
	for err := range results {
		kinds[attemptKind(t, err).Kind]++
	}
	assert.Equal(t, map[string]int{AttemptWrong: 1, AttemptWait: 9}, kinds)
	total, _, _ := f.counters(t)
	assert.Equal(t, int32(1), total)
}

func TestShare_TwentyFailuresOnOnePasswordPauseTheVaultForItsOwnersRotation(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	hub := startHub(t, f.vaultFixture)
	sub := hub.Subscribe(f.vault.ID)
	defer sub.Close()

	// An unlocked viewer, whose session the pending rotation must revoke.
	reader, readerAddr := f.viewer(t)
	opened, err := f.unlock(reader, readerAddr, f.verifier)
	require.NoError(t, err)
	session, err := f.shares.ResolveSession(ctx, f.tag, opened.Token)
	require.NoError(t, err)

	// 25 viewers guess at once: the row lock lets exactly 20 count.
	var wg sync.WaitGroup
	results := make(chan error, 25)
	for range 25 {
		viewer, address := f.viewer(t)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.unlock(viewer, address, f.wrong(t))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wrong, paused := 0, 0
	for err := range results {
		if errors.Is(err, ErrSharePaused) {
			paused++
		} else if attemptKind(t, err).Kind == AttemptWrong {
			wrong++
		}
	}
	assert.Equal(t, 20, wrong)
	assert.Equal(t, 5, paused, "refused while pending, not counted")
	total, onEpoch, pending := f.counters(t)
	assert.Equal(t, int32(20), total)
	assert.Equal(t, int32(20), onEpoch)
	assert.True(t, pending)

	_, err = f.shares.ResolveSession(ctx, f.tag, opened.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated, "viewer sessions are revoked")
	_, err = f.shares.StreamState(ctx, session)
	assert.ErrorIs(t, err, ErrNotFound)
	hello, err := f.shares.Hello(ctx, HelloInputs{Tag: f.tag, ViewerID: reader, ClientAddress: readerAddr})
	require.NoError(t, err)
	assert.True(t, hello.Paused)
	_, err = f.unlock(reader, readerAddr, f.verifier)
	assert.ErrorIs(t, err, ErrSharePaused, "even the right password waits for the rotation")

	seen := map[string]bool{}
	for !seen[EventRotationRequired] {
		event := receive(t, sub)
		seen[event.Type] = true
		assert.Equal(t, int64(1), event.Seq, "owner-only events do not move seq")
	}
	assert.True(t, seen[EventAttemptsChanged])

	// The owner's browser rotates: content stays, the pending flag clears, the notice is recorded.
	newVerifier := randomBytes(t, 32)
	rotated, err := f.vaults.Rotate(ctx, RotateInputs{Owner: f.owner, ID: mustUUID(t, f.vault.ID), BasePwEpoch: 1,
		ShareSalt: randomBytes(t, 16), Verifier: newVerifier, WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34)})
	require.NoError(t, err)
	assert.Equal(t, int32(2), rotated.PwEpoch)
	assert.False(t, rotated.RotationPending)
	assert.NotNil(t, rotated.AutoRotatedAt)
	assert.Equal(t, int32(0), rotated.FailedOnEpoch)
	assert.Equal(t, int32(20), rotated.FailedTotal, "the total survives the rotation")
	assert.Equal(t, int64(2), rotated.Seq)
	for event := receive(t, sub); event.Type != EventShareRotated; event = receive(t, sub) {
	}

	f.vault.PwEpoch = 2
	_, err = f.unlock(reader, readerAddr, f.verifier)
	assert.Equal(t, AttemptWrong, attemptKind(t, err).Kind, "the old password no longer opens it")
	f.clock.Advance(31 * time.Second)
	_, err = f.unlock(reader, readerAddr, newVerifier)
	require.NoError(t, err)

	acked, err := f.vaults.Ack(ctx, f.owner, mustUUID(t, f.vault.ID), AckAutoRotation)
	require.NoError(t, err)
	assert.Nil(t, acked.AutoRotatedAt)
}

func TestShare_ManualRotationRevokesSessionsButNotThePerViewerLimit(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	reader, readerAddr := f.viewer(t)
	opened, err := f.unlock(reader, readerAddr, f.verifier)
	require.NoError(t, err)
	guesser, guesserAddr := f.viewer(t)
	for range 3 {
		_, err := f.unlock(guesser, guesserAddr, f.wrong(t))
		require.Equal(t, AttemptWrong, attemptKind(t, err).Kind)
		f.clock.Advance(31 * time.Second)
	}

	newVerifier := randomBytes(t, 32)
	rotated, err := f.vaults.Rotate(ctx, RotateInputs{Owner: f.owner, ID: mustUUID(t, f.vault.ID), BasePwEpoch: 1,
		ShareSalt: randomBytes(t, 16), Verifier: newVerifier, WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34)})
	require.NoError(t, err)
	assert.Nil(t, rotated.AutoRotatedAt, "a manual rotation is not an automatic one")
	var hash []byte
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT verifier_hash FROM vaults WHERE id = $1", f.vault.ID).Scan(&hash))
	sum := sha256.Sum256(newVerifier)
	assert.Equal(t, sum[:], hash)

	_, err = f.shares.ResolveSession(ctx, f.tag, opened.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated)
	var sessions int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM viewer_sessions WHERE vault_id = $1", f.vault.ID).Scan(&sessions))
	assert.Zero(t, sessions)

	f.vault.PwEpoch = 2
	_, err = f.unlock(guesser, guesserAddr, newVerifier)
	assert.Equal(t, AttemptLocked, attemptKind(t, err).Kind, "rotation does not reset the per-viewer limit")

	_, err = f.vaults.Rotate(ctx, RotateInputs{Owner: f.owner, ID: mustUUID(t, f.vault.ID), BasePwEpoch: 1,
		ShareSalt: randomBytes(t, 16), Verifier: newVerifier, WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34)})
	assert.ErrorIs(t, err, ErrRotationConflict, "a stale tab never rotates twice")
	_, err = f.vaults.Rotate(ctx, RotateInputs{Owner: f.other, ID: mustUUID(t, f.vault.ID), BasePwEpoch: 2,
		ShareSalt: randomBytes(t, 16), Verifier: newVerifier, WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34)})
	assert.ErrorIs(t, err, ErrNotFound, "only the owner rotates")
}

func TestShare_TheWarningCountsAcrossViewersUntilDismissed(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	for range 11 {
		viewer, address := f.viewer(t)
		_, err := f.unlock(viewer, address, f.wrong(t))
		require.Equal(t, AttemptWrong, attemptKind(t, err).Kind)
	}
	got, err := f.vaults.Get(ctx, f.owner, mustUUID(t, f.vault.ID))
	require.NoError(t, err)
	assert.Greater(t, got.FailedTotal-got.FailedAck, int32(WarningThreshold))
	acked, err := f.vaults.Ack(ctx, f.owner, mustUUID(t, f.vault.ID), AckAttempts)
	require.NoError(t, err)
	assert.Equal(t, int32(11), acked.FailedAck)
	_, err = f.vaults.Ack(ctx, f.other, mustUUID(t, f.vault.ID), AckAttempts)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestShare_ASessionReadsTheVaultAndCountsAsViewingWhileItsStreamIsOpen(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	item := f.addItem(t, f.owner, f.vault.ID, 64)
	viewer, address := f.viewer(t)
	opened, err := f.unlock(viewer, address, f.verifier)
	require.NoError(t, err)
	assert.Equal(t, int32(1), opened.PwEpoch)
	session, err := f.shares.ResolveSession(ctx, f.tag, opened.Token)
	require.NoError(t, err)
	_, err = f.shares.ResolveSession(ctx, randomBytes(t, 16), opened.Token)
	assert.ErrorIs(t, err, ErrNotFound, "the session belongs to its own vault only")

	shared, err := f.shares.Read(ctx, session)
	require.NoError(t, err)
	require.Len(t, shared.Items, 1)
	assert.Equal(t, item.Item.ID, shared.Items[0].ID)
	assert.Equal(t, int64(2), shared.Seq)
	got, err := f.shares.ReadItem(ctx, session, mustUUID(t, item.Item.ID))
	require.NoError(t, err)
	assert.Equal(t, item.Item.EncPayload, got.EncPayload)

	stream, err := f.shares.OpenStream(ctx, session)
	require.NoError(t, err)
	counters, _, err := f.vaults.ShareCounters(ctx, f.principalOf(t, f.owner), mustUUID(t, f.vault.ID))
	require.NoError(t, err)
	assert.Equal(t, int32(1), counters.Viewers)
	_, err = f.pool.Exec(ctx, "UPDATE viewer_streams SET seen_at = now() - interval '1 minute' WHERE id = $1", stream)
	require.NoError(t, err)
	counters, _, err = f.vaults.ShareCounters(ctx, f.principalOf(t, f.owner), mustUUID(t, f.vault.ID))
	require.NoError(t, err)
	assert.Equal(t, int32(0), counters.Viewers, "a stream no instance refreshes stops counting")
	require.NoError(t, f.shares.TouchStream(ctx, stream))
	require.NoError(t, f.shares.CloseStream(ctx, session, stream))
	counters, _, err = f.vaults.ShareCounters(ctx, f.principalOf(t, f.owner), mustUUID(t, f.vault.ID))
	require.NoError(t, err)
	assert.Equal(t, int32(0), counters.Viewers)
}

func TestShare_UnknownTagsAreLimitedPerAddress(t *testing.T) {
	f := newShareFixture(t)
	ctx := context.Background()
	address := newAddress()
	for range ShareMissRule.Limit {
		out, err := f.shares.Hello(ctx, HelloInputs{Tag: randomBytes(t, 16), ClientAddress: address})
		require.NoError(t, err)
		assert.False(t, out.Found)
	}
	_, err := f.shares.Hello(ctx, HelloInputs{Tag: f.tag, ClientAddress: address})
	assert.ErrorIs(t, err, ErrRateLimited, "past the limit, a known tag is refused like an unknown one")
}
