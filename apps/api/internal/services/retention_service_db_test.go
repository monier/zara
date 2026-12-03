package services

// Real-database tests of the retention work (plan section 9.2): expired vaults go with their rows,
// chunks and a vault.gone; an owner extending the expiry at that moment wins; stale uploads,
// orphan chunk folders, staging files and expired short-lived rows go; accounts past the retention
// period go with their vaults — never one whose role grants Global-ReadWrite, even promoted while
// the run is under way; a run cut between two batches finishes on retry without removing anything
// twice; a scheduled run of a paused job does nothing.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/blobs/blobtest"
)

type retentionFixture struct {
	fileFixture
	retention *DefaultRetentionService
}

func newRetentionFixture(t *testing.T) retentionFixture {
	t.Helper()
	f := newFileFixture(t)
	return retentionFixture{fileFixture: f, retention: NewRetentionService(f.pool, f.settings, f.store, slog.New(slog.NewJSONHandler(io.Discard, nil)))}
}

func (f retentionFixture) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	_, err := f.pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func (f retentionFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// expire moves a vault's life into the past, as time passing would (its ceiling included).
func (f retentionFixture) expire(t *testing.T, vault string) {
	t.Helper()
	f.exec(t, `UPDATE vaults SET created_at = now() - interval '7 days 1 second', max_expires_at = now() - interval '1 second',
	           expires_at = now() - interval '1 second' WHERE id = $1`, vault)
}

func (f retentionFixture) run(t *testing.T, job string) JobResult {
	t.Helper()
	out, err := f.retention.Run(context.Background(), RetentionRun{Job: job, Trigger: TriggerManual})
	require.NoError(t, err)
	return out
}

// fileWithChunk creates a file item with its first chunk stored.
func (f retentionFixture) fileWithChunk(t *testing.T, vault string) pgtype.UUID {
	t.Helper()
	size := 2 * FileChunkSize
	item, _ := f.createFile(t, vault, size)
	f.put(t, f.files, vault, item, size, 0)
	return item
}

func TestRetention_ExpiredVaultsGoWithTheirRowsChunksAndAVaultGone(t *testing.T) {
	f := newRetentionFixture(t)
	hub := startHub(t, f.vaultFixture)
	expired, live := f.createVault(t, f.owner), f.createVault(t, f.owner)
	item := f.fileWithChunk(t, expired.ID)
	f.fileWithChunk(t, live.ID)
	f.addItem(t, f.owner, expired.ID, 40)
	sub := hub.Subscribe(expired.ID)
	defer sub.Close()
	f.expire(t, expired.ID)

	out := f.run(t, JobVaultRetention)
	assert.Equal(t, "Vault retention — delete expired vaults", out.Name)
	assert.Equal(t, int64(1), out.Removed[RemovedVaults])
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", expired.ID))
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vault_items WHERE vault_id = $1", expired.ID))
	assert.Empty(t, f.chunkKeys(t, expired.ID))
	assert.Empty(t, f.chunkKeys(t, expired.ID, uuidString(item)))
	assert.NotEmpty(t, f.chunkKeys(t, live.ID))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", live.ID))
	receiveType(t, sub, EventVaultGone)

	again := f.run(t, JobVaultRetention)
	assert.Zero(t, again.Removed[RemovedVaults], "nothing is removed twice")
}

func TestRetention_AnOwnerExtendingTheExpiryAtThatMomentKeepsTheVault(t *testing.T) {
	f := newRetentionFixture(t)
	vault := f.createVault(t, f.owner)
	f.exec(t, "UPDATE vaults SET expires_at = now() + interval '400 milliseconds' WHERE id = $1", vault.ID)
	ctx := context.Background()
	// The owner's change: the vault row locked while it is still live, expiry pushed back, and the
	// commit landing after the old expiry has passed.
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "SELECT id FROM vaults WHERE id = $1 AND expires_at > now() FOR UPDATE", vault.ID)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, "UPDATE vaults SET expires_at = now() + interval '1 hour' WHERE id = $1", vault.ID)
	require.NoError(t, err)
	time.Sleep(600 * time.Millisecond)

	during := f.run(t, JobVaultRetention)
	assert.Zero(t, during.Removed[RemovedVaults], "a vault an owner is changing is skipped, not waited for")
	require.NoError(t, tx.Commit(ctx))
	after := f.run(t, JobVaultRetention)
	assert.Zero(t, after.Removed[RemovedVaults])
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", vault.ID))
}

func TestRetention_UploadsUnfinishedFor24HoursGoAndActiveOnesStay(t *testing.T) {
	f := newRetentionFixture(t)
	hub := startHub(t, f.vaultFixture)
	vault := f.createVault(t, f.owner)
	stale := f.fileWithChunk(t, vault.ID)
	resumed := f.fileWithChunk(t, vault.ID)
	small := int64(100)
	ready, _ := f.createFile(t, vault.ID, small)
	f.put(t, f.files, vault.ID, ready, small, 0)
	_, err := f.files.Complete(context.Background(), f.owner, mustUUID(t, vault.ID), ready)
	require.NoError(t, err)
	before := f.vaultBytes(t, vault.ID)
	var staleBytes int64
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT bytes FROM vault_items WHERE id = $1", stale).Scan(&staleBytes))
	// Started 25 hours ago; the stale one has received nothing since, the other one a chunk just now.
	f.exec(t, "UPDATE vault_items SET created_at = now() - interval '25 hours', updated_at = now() - interval '25 hours' WHERE id = ANY($1)", []pgtype.UUID{stale, ready})
	f.exec(t, "UPDATE vault_items SET created_at = now() - interval '25 hours' WHERE id = $1", resumed)
	sub := hub.Subscribe(vault.ID)
	defer sub.Close()

	out := f.run(t, JobVaultRetention)
	assert.Equal(t, int64(1), out.Removed[RemovedUploads])
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vault_items WHERE id = $1", stale))
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM vault_items WHERE id = ANY($1)", []pgtype.UUID{resumed, ready}))
	assert.Empty(t, f.chunkKeys(t, vault.ID, uuidString(stale)))
	assert.NotEmpty(t, f.chunkKeys(t, vault.ID, uuidString(resumed)))
	assert.Equal(t, before-staleBytes, f.vaultBytes(t, vault.ID), "the vault's stored total follows")
	event := receiveType(t, sub, EventItemDeleted)
	assert.Equal(t, uuidString(stale), event.ItemID)
}

func TestRetention_ChunksWithoutAVaultOrAnItemAndOldStagingObjectsGo(t *testing.T) {
	f := newRetentionFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	kept := f.fileWithChunk(t, vault.ID)
	orphan, err := newUUID()
	require.NoError(t, err)
	item, err := newUUID()
	require.NoError(t, err)
	gone, err := newUUID()
	require.NoError(t, err)
	// Chunks of a vault with no row, of an item with no row inside a live vault, an object that is
	// not under a canonical id, and a staging object left behind.
	staged, err := f.store.Stage(ctx, uuidString(orphan), uuidString(item), 0, readerOf(16), 16)
	require.NoError(t, err)
	require.NoError(t, staged.Commit(ctx))
	f.store.Put(t, blobtest.ChunkKey(vault.ID, uuidString(gone), 0), make([]byte, 16))
	f.store.Put(t, "chunks/not-a-vault/x/0", []byte{1})
	leftover, err := f.store.Stage(ctx, vault.ID, uuidString(kept), 1, readerOf(16), 16)
	require.NoError(t, err)
	defer leftover.Discard()
	// Object times have a one-second resolution: age the leftover past a shortened threshold.
	time.Sleep(3 * time.Second)
	f.retention.stagingAge = 2 * time.Second
	fresh, err := f.store.Stage(ctx, vault.ID, uuidString(kept), 1, readerOf(16), 16)
	require.NoError(t, err)
	defer fresh.Discard()

	out := f.run(t, JobVaultRetention)
	assert.Equal(t, int64(1), out.Removed[RemovedOrphanFolders])
	assert.Equal(t, int64(1), out.Removed[RemovedOrphanItems])
	assert.Equal(t, int64(1), out.Removed[RemovedStagingFiles])
	assert.Empty(t, f.chunkKeys(t, uuidString(orphan)))
	assert.Empty(t, f.chunkKeys(t, vault.ID, uuidString(gone)))
	assert.Equal(t, []string{blobtest.ChunkKey(vault.ID, uuidString(kept), 0)}, f.chunkKeys(t, vault.ID), "a live item's chunks stay")
	assert.Len(t, f.store.Keys(t, "staging/"), 1, "a fresh staging object stays")
	assert.Equal(t, []string{"chunks/not-a-vault/x/0"}, f.chunkKeys(t, "not-a-vault", "x"), "only canonical ids are considered")

	again := f.run(t, JobVaultRetention)
	assert.Zero(t, again.Removed[RemovedOrphanFolders])
	assert.Zero(t, again.Removed[RemovedOrphanItems])
}

// receiveType waits for the next event of kind (earlier progress notices may still be in flight).
func receiveType(t *testing.T, sub *Subscription, kind string) VaultEvent {
	t.Helper()
	for {
		if e := receive(t, sub); e.Type == kind {
			return e
		}
	}
}

type zeroReader struct{ left int }

func (z *zeroReader) Read(p []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	n := min(len(p), z.left)
	clear(p[:n])
	z.left -= n
	return n, nil
}

func readerOf(n int) io.Reader { return &zeroReader{left: n} }

func TestRetention_ExpiredShortLivedRowsGo(t *testing.T) {
	f := newRetentionFixture(t)
	vault := f.createVault(t, f.owner)
	// A second session of the administrator, expired; the fixture's own session stays.
	f.exec(t, `INSERT INTO sessions (user_id, token_hash, expires_at, created_by, updated_by)
	           SELECT user_id, '\x00'::bytea || token_hash, now() - interval '1 minute', 'test', 'test' FROM sessions LIMIT 1`)
	viewer, idle, err := func() (pgtype.UUID, pgtype.UUID, error) {
		a, err := newUUID()
		if err != nil {
			return a, a, err
		}
		b, err := newUUID()
		return a, b, err
	}()
	require.NoError(t, err)
	f.exec(t, "INSERT INTO viewers (id, first_seen_at, created_by, updated_by) VALUES ($1, now() - interval '3 days', 't', 't'), ($2, now() - interval '3 days', 't', 't')", viewer, idle)
	ids := make([]pgtype.UUID, 4)
	for i := range ids {
		ids[i], err = newUUID()
		require.NoError(t, err)
	}
	f.exec(t, `INSERT INTO viewer_attempts (id, vault_id, viewer_id, pw_epoch, succeeded, attempted_at, created_by, updated_by) VALUES
	           ($1, $3, $4, 1, false, now() - interval '3 days', 't', 't'), ($2, $3, $4, 1, false, now(), 't', 't')`, ids[0], ids[1], vault.ID, viewer)
	f.exec(t, `INSERT INTO viewer_sessions (id, vault_id, viewer_id, pw_epoch, token_hash, expires_at, created_by, updated_by)
	           VALUES ($1, $2, $3, 1, $4, now() - interval '1 second', 't', 't')`, ids[2], vault.ID, viewer, randomBytes(t, 32))
	f.exec(t, "INSERT INTO rate_events (kind, key_hash, occurred_at, created_by, updated_by) VALUES ('register', '\\x01', now() - interval '3 hours', 't', 't'), ('register', '\\x01', now(), 't', 't')")

	out := f.run(t, JobVaultRetention)
	assert.Equal(t, int64(1), out.Removed[RemovedSessions])
	assert.Equal(t, int64(1), out.Removed[RemovedViewerSessions])
	assert.Equal(t, int64(1), out.Removed[RemovedViewerAttempts])
	assert.Equal(t, int64(1), out.Removed[RemovedViewers], "the viewer without attempt or session")
	assert.GreaterOrEqual(t, out.Removed[RemovedRateEvents], int64(1))
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM viewers WHERE id = $1", viewer), "a viewer with a recent attempt stays")
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM rate_events WHERE key_hash = '\\x01'"))
	_, err = f.sessions.Resolve(context.Background(), f.admin.Session.Token)
	require.NoError(t, err, "a live session stays")
}

func TestRetention_AccountsPastTheRetentionPeriodGoWithTheirVaultsButNeverAGlobalReadWriteOne(t *testing.T) {
	f := newRetentionFixture(t)
	ctx := context.Background()
	hub := startHub(t, f.vaultFixture)
	idle := f.createStandard(t, "idle@example.test")
	neverSignedIn := f.createStandard(t, "never@example.test")
	recent := f.createStandard(t, "recent@example.test")
	disabledIdle := f.createStandard(t, "disabled@example.test")
	super, err := f.users.Create(ctx, CreateUserInputs{Actor: f.adminID(t), Email: "super@example.test", Role: RoleSuperAdmin, Keys: keyMaterial(t)})
	require.NoError(t, err)
	promoted := f.createStandard(t, "promoted@example.test")
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: promoted, Email: "promoted@example.test", Role: RoleSuperAdmin, Status: StatusActive})
	require.NoError(t, err)
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: disabledIdle, Email: "disabled@example.test", Role: RoleStandard, Status: StatusDisabled})
	require.NoError(t, err)
	pendingOld, err := f.accounts.Register(ctx, registration(t, "pending-old@example.test", "198.51.100.7"))
	require.NoError(t, err)
	pendingNew, err := f.accounts.Register(ctx, registration(t, "pending-new@example.test", "198.51.100.8"))
	require.NoError(t, err)

	vault := f.createVault(t, idle)
	f.fileWithChunkOf(t, idle, vault.ID)
	sub := hub.Subscribe(vault.ID)
	defer sub.Close()

	old := "now() - interval '91 days'"
	f.exec(t, "UPDATE users SET last_sign_in_at = "+old+" WHERE id = ANY($1)", []pgtype.UUID{idle, recent, disabledIdle, mustUUID(t, super.ID), promoted, f.adminID(t)})
	f.exec(t, "UPDATE users SET last_sign_in_at = now() - interval '89 days' WHERE id = $1", recent)
	f.exec(t, "UPDATE users SET created_at = "+old+", last_sign_in_at = NULL WHERE id = $1", neverSignedIn)
	f.exec(t, "UPDATE users SET created_at = "+old+" WHERE id = $1", pendingOld.Account.ID)
	f.exec(t, "UPDATE users SET created_at = now() - interval '89 days' WHERE id = $1", pendingNew.Account.ID)
	// A disabled SuperAdmin still holds the role: kept as well.
	f.exec(t, "UPDATE users SET status = 'disabled' WHERE id = $1", super.ID)

	out := f.run(t, JobAccountRetention)
	assert.Equal(t, "Account retention — delete accounts inactive for 90 days", out.Name)
	assert.Equal(t, int64(90), out.RetentionDays)
	assert.Equal(t, int64(3), out.Removed[RemovedAccounts], "idle, never signed in, disabled idle")
	assert.Equal(t, int64(1), out.Removed[RemovedRegistrations])
	assert.Equal(t, int64(1), out.Removed[RemovedVaults])
	for _, gone := range []pgtype.UUID{idle, neverSignedIn, disabledIdle, mustUUID(t, pendingOld.Account.ID)} {
		assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM users WHERE id = $1", gone))
	}
	for _, kept := range []pgtype.UUID{recent, mustUUID(t, super.ID), promoted, f.adminID(t), mustUUID(t, pendingNew.Account.ID)} {
		assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM users WHERE id = $1", kept))
	}
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", vault.ID))
	assert.Empty(t, f.chunkKeys(t, vault.ID))
	assert.Equal(t, EventVaultGone, receiveType(t, sub, EventVaultGone).Type)

	// A shorter period applies to the next run, and names it.
	f.setLimits(t, func(s *Settings) { s.AccountRetentionDays = 30 })
	f.exec(t, "UPDATE users SET last_sign_in_at = now() - interval '45 days' WHERE id = $1", recent)
	shorter := f.run(t, JobAccountRetention)
	assert.Equal(t, "Account retention — delete accounts inactive for 30 days", shorter.Name)
	assert.Equal(t, int64(1), shorter.Removed[RemovedAccounts])
	assert.Equal(t, int64(1), shorter.Removed[RemovedRegistrations], "the registration pending for 89 days is past 30")
}

func (f retentionFixture) fileWithChunkOf(t *testing.T, owner pgtype.UUID, vault string) {
	t.Helper()
	size := int64(100)
	id, err := newUUID()
	require.NoError(t, err)
	_, err = f.files.CreateFile(context.Background(), CreateFileInputs{Owner: owner, VaultID: mustUUID(t, vault), ItemID: id, EncPayload: randomBytes(t, 120), Size: size, ChunkCount: ChunkCountFor(size)})
	require.NoError(t, err)
	slot, err := f.files.PrepareChunk(context.Background(), owner, mustUUID(t, vault), id, 0)
	require.NoError(t, err)
	_, err = f.files.StoreChunk(context.Background(), slot, readerOf(int(slot.Size)))
	require.NoError(t, err)
}

func TestRetention_AnAccountPromotedWhileTheRunIsUnderWayIsKept(t *testing.T) {
	f := newRetentionFixture(t)
	ctx := context.Background()
	user := f.createStandard(t, "soon-admin@example.test")
	f.exec(t, "UPDATE users SET last_sign_in_at = now() - interval '91 days' WHERE id = $1", user)
	// The promotion holds the account's row while the run reaches it.
	tx, err := f.pool.Begin(ctx)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback(ctx) }()
	_, err = tx.Exec(ctx, "UPDATE users SET role_code = 'SuperAdmin' WHERE id = $1", user)
	require.NoError(t, err)

	var out JobResult
	var runErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		out, runErr = f.retention.Run(ctx, RetentionRun{Job: JobAccountRetention, Trigger: TriggerManual})
	}()
	time.Sleep(500 * time.Millisecond)
	require.NoError(t, tx.Commit(ctx))
	<-done
	require.NoError(t, runErr)
	assert.Zero(t, out.Removed[RemovedAccounts])
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM users WHERE id = $1", user))
}

func TestRetention_ARunCutBetweenBatchesFinishesOnRetryWithoutRemovingAnythingTwice(t *testing.T) {
	f := newRetentionFixture(t)
	f.retention.WithBatchSize(1)
	hub := startHub(t, f.vaultFixture)
	var subs []*Subscription
	for range 3 {
		v := f.createVault(t, f.owner)
		f.fileWithChunk(t, v.ID)
		f.expire(t, v.ID)
		sub := hub.Subscribe(v.ID)
		defer sub.Close()
		subs = append(subs, sub)
	}

	// The first attempt stops after its first committed batch (an instance stopping).
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var recorded JobResult
	first, err := f.retention.Run(ctx, RetentionRun{Job: JobVaultRetention, Trigger: TriggerManual, Flush: func(r JobResult) {
		mu.Lock()
		defer mu.Unlock()
		recorded = r
		if r.Removed[RemovedVaults] >= 1 {
			cancel()
		}
	}})
	require.Error(t, err)
	assert.True(t, errors.Is(err, context.Canceled))
	assert.Equal(t, int64(1), first.Removed[RemovedVaults])
	assert.Equal(t, int64(1), recorded.Removed[RemovedVaults])

	// The retry (another instance) starts from what was recorded.
	second, err := f.retention.Run(context.Background(), RetentionRun{Job: JobVaultRetention, Trigger: TriggerManual, Previous: recorded})
	require.NoError(t, err)
	assert.Equal(t, int64(3), second.Removed[RemovedVaults], "the total of both attempts")
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vaults"))
	for _, sub := range subs {
		receiveType(t, sub, EventVaultGone)
		select {
		case e := <-sub.Events():
			t.Fatalf("an event after vault.gone %v: a vault was announced twice", e)
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func TestRetention_AScheduledRunOfAPausedJobDoesNothing(t *testing.T) {
	f := newRetentionFixture(t)
	vault := f.createVault(t, f.owner)
	f.expire(t, vault.ID)
	f.exec(t, "UPDATE job_schedules SET paused_at = now() WHERE job_key = $1", JobVaultRetention)

	out, err := f.retention.Run(context.Background(), RetentionRun{Job: JobVaultRetention, Trigger: TriggerSchedule})
	require.NoError(t, err)
	assert.Equal(t, SkippedPaused, out.Skipped)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", vault.ID), "still stored, already unreachable")
	_, err = f.vaults.Get(context.Background(), f.owner, mustUUID(t, vault.ID))
	assert.ErrorIs(t, err, ErrNotFound)

	manual := f.run(t, JobVaultRetention)
	assert.Equal(t, int64(1), manual.Removed[RemovedVaults], "Run now still runs a paused job")
}
