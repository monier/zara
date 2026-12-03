package controllers

// Real-database tests of the per-vault expiry job (plan section 9.2) as River runs it: creating a
// vault plans exactly one job at its expiry, in the same transaction; changing the expiry (earlier
// or later) leaves exactly one pending job at the new time; a job that runs before the vault is
// due deletes nothing and re-plans itself; a due job deletes rows and chunks and announces
// vault.gone; deleting a vault (or its account) leaves no pending job; two instances run a due job
// once; the vault retention job's pause switch pauses it; the startup backfill is idempotent; the
// vault retention job runs hourly.

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/blobs/blobtest"
	"zara/api/internal/services"
)

// expiryJob is one row of river_job for a vault's expiry job.
type expiryJob struct {
	ID          int64
	State       string
	ScheduledAt time.Time
	Attempts    int
	Workers     int
}

func (f jobsFixture) expiryJobs(t *testing.T, vault string) []expiryJob {
	t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT id, state::text, scheduled_at, attempt, coalesce(cardinality(attempted_by), 0)
		FROM river_job WHERE kind = $1 AND args->>'vaultRowId' = $2 ORDER BY id`, services.JobVaultExpiry, vault)
	require.NoError(t, err)
	defer rows.Close()
	var out []expiryJob
	for rows.Next() {
		var j expiryJob
		require.NoError(t, rows.Scan(&j.ID, &j.State, &j.ScheduledAt, &j.Attempts, &j.Workers))
		out = append(out, j)
	}
	require.NoError(t, rows.Err())
	return out
}

func (f jobsFixture) pendingExpiryJobs(t *testing.T, vault string) []expiryJob {
	t.Helper()
	var out []expiryJob
	for _, j := range f.expiryJobs(t, vault) {
		if j.State != "completed" && j.State != "cancelled" && j.State != "discarded" {
			out = append(out, j)
		}
	}
	return out
}

func (f jobsFixture) expiresAt(t *testing.T, vault string) time.Time {
	t.Helper()
	var at time.Time
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT expires_at FROM vaults WHERE id = $1", vault).Scan(&at))
	return at
}

// plannedVaults is the vault service as production wires it: each vault's expiry job planned
// through the River client of instance i.
func (f jobsFixture) plannedVaults(i instance) (*services.DefaultVaultService, *services.RiverVaultExpiryPlanner) {
	planner := services.NewVaultExpiryPlanner().WithClient(i.client)
	return services.NewVaultService(f.pool, f.settings, f.logger).WithBlobs(f.store).WithExpiry(planner), planner
}

func (f jobsFixture) newVault(t *testing.T, vaults *services.DefaultVaultService) services.VaultDetail {
	t.Helper()
	v, err := vaults.Create(context.Background(), services.CreateVaultInputs{
		Owner: f.owner, Tag: randomBytes(t, 16), EncVaultID: randomBytes(t, 36), EncName: randomBytes(t, 44),
		WrappedVKOwner: randomBytes(t, 60), ShareSalt: randomBytes(t, 16), Verifier: randomBytes(t, 32),
		WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34),
	})
	require.NoError(t, err)
	return v
}

func (f jobsFixture) changeExpiry(t *testing.T, vaults *services.DefaultVaultService, v services.VaultDetail, at time.Time) {
	t.Helper()
	_, err := vaults.Update(context.Background(), services.UpdateVaultInputs{Owner: f.owner, ID: mustUUID(t, v.ID), EncName: v.EncName, ExpiresAt: at})
	require.NoError(t, err)
}

// makeDue moves a vault's expiry and its job's time a second into the past, as time passing would.
func (f jobsFixture) makeDue(t *testing.T, vault string) {
	t.Helper()
	_, err := f.pool.Exec(context.Background(), `UPDATE vaults SET created_at = LEAST(created_at, now() - interval '1 hour'),
		max_expires_at = now() - interval '1 second', expires_at = now() - interval '1 second' WHERE id = $1`, vault)
	require.NoError(t, err)
	_, err = f.pool.Exec(context.Background(), `UPDATE river_job SET scheduled_at = now() - interval '1 second'
		WHERE kind = $1 AND args->>'vaultRowId' = $2 AND state = 'scheduled'`, services.JobVaultExpiry, vault)
	require.NoError(t, err)
}

// chunkFolder stores a chunk-like object under the vault's prefix of the chunk store and returns
// that prefix (relative to the store's own).
func (f jobsFixture) chunkFolder(t *testing.T, vault string) string {
	t.Helper()
	f.store.Put(t, blobtest.ChunkKey(vault, vault, 0), randomBytes(t, 64))
	return "chunks/" + vault + "/"
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	require.NoError(t, id.Scan(s))
	return id
}

func waitFor(t *testing.T, within time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("%s: not within %s", what, within)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestVaultExpiry_CreatingAVaultPlansExactlyOneJobAtItsExpiry(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	v := f.newVault(t, vaults)

	jobs := f.expiryJobs(t, v.ID)
	require.Len(t, jobs, 1)
	assert.Equal(t, "scheduled", jobs[0].State)
	assert.WithinDuration(t, f.expiresAt(t, v.ID), jobs[0].ScheduledAt, time.Millisecond)

	var args string
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT args::text FROM river_job WHERE id = $1", jobs[0].ID).Scan(&args))
	assert.JSONEq(t, `{"vaultRowId": "`+v.ID+`"}`, args, "the arguments carry the row id and nothing else")

	run, err := a.jobs.Run(context.Background(), jobs[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "Vault expiry — delete vault "+v.ID[:8], run.Name)
	assert.Equal(t, services.TriggerSchedule, run.Trigger)
	assert.Equal(t, "queued", run.Status)
	assert.WithinDuration(t, jobs[0].ScheduledAt, run.ScheduledAt, time.Millisecond)
	_, total, err := a.jobs.Runs(context.Background(), "", 0, 50)
	require.NoError(t, err)
	assert.Zero(t, total, "a job waiting for its vault's time is not history yet")
}

func TestVaultExpiry_ATagClashCreatesNeitherTheVaultNorItsJob(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	first := f.newVault(t, vaults)
	var tag []byte
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT tag FROM vaults WHERE id = $1", first.ID).Scan(&tag))
	_, err := vaults.Create(context.Background(), services.CreateVaultInputs{
		Owner: f.owner, Tag: tag, EncVaultID: randomBytes(t, 36), EncName: randomBytes(t, 44),
		WrappedVKOwner: randomBytes(t, 60), ShareSalt: randomBytes(t, 16), Verifier: randomBytes(t, 32),
		WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34),
	})
	require.ErrorIs(t, err, services.ErrTagTaken)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1", services.JobVaultExpiry))
}

func TestVaultExpiry_ChangingTheExpiryLeavesExactlyOnePendingJobAtTheNewTime(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	v := f.newVault(t, vaults)

	for _, step := range []struct {
		name string
		at   time.Time
	}{
		{"earlier", time.Now().Add(time.Hour).Truncate(time.Microsecond)},
		{"later", time.Now().Add(30 * time.Hour).Truncate(time.Microsecond)},
		{"earlier again", time.Now().Add(2 * time.Hour).Truncate(time.Microsecond)},
	} {
		f.changeExpiry(t, vaults, v, step.at)
		pending := f.pendingExpiryJobs(t, v.ID)
		require.Len(t, pending, 1, step.name)
		assert.Equal(t, "scheduled", pending[0].State, step.name)
		assert.WithinDuration(t, step.at, pending[0].ScheduledAt, time.Millisecond, step.name)
		assert.Len(t, f.expiryJobs(t, v.ID), 1, "%s: the earlier job was replaced, not kept", step.name)
	}

	// A rename leaves the job as it is.
	before := f.pendingExpiryJobs(t, v.ID)[0]
	_, err := vaults.Update(context.Background(), services.UpdateVaultInputs{Owner: f.owner, ID: mustUUID(t, v.ID), EncName: randomBytes(t, 44), ExpiresAt: f.expiresAt(t, v.ID)})
	require.NoError(t, err)
	assert.Equal(t, before.ID, f.pendingExpiryJobs(t, v.ID)[0].ID)
}

func TestVaultExpiry_AJobRunningBeforeTheVaultIsDueDeletesNothingAndWaitsForTheExpiry(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	v := f.newVault(t, vaults)
	expiry := f.expiresAt(t, v.ID)
	// A stale job: due now, while the vault lives for hours.
	_, err := f.pool.Exec(context.Background(), `UPDATE river_job SET scheduled_at = now() - interval '1 second'
		WHERE kind = $1 AND args->>'vaultRowId' = $2`, services.JobVaultExpiry, v.ID)
	require.NoError(t, err)
	a.start(t)

	waitFor(t, 20*time.Second, "the early job ran", func() bool {
		return f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1 AND metadata ? 'snoozes'", services.JobVaultExpiry) == 1
	})
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", v.ID), "the vault is not due: kept")
	jobs := f.expiryJobs(t, v.ID)
	require.Len(t, jobs, 1)
	assert.Equal(t, "scheduled", jobs[0].State, "back to waiting")
	assert.WithinDuration(t, expiry, jobs[0].ScheduledAt, 5*time.Second, "planned again at the vault's expiry")
	run, err := a.jobs.Run(context.Background(), jobs[0].ID)
	require.NoError(t, err)
	assert.Zero(t, run.Removed[services.RemovedVaults])
}

func TestVaultExpiry_ADueJobDeletesTheRowsAndChunksAndAnnouncesVaultGone(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	v := f.newVault(t, vaults)
	dir := f.chunkFolder(t, v.ID)
	hub := services.NewEventHub(f.pool, f.schema, f.logger)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go hub.Run(ctx)
	select {
	case <-hub.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the hub did not start listening")
	}
	sub := hub.Subscribe(v.ID)
	defer sub.Close()

	f.makeDue(t, v.ID)
	a.start(t)
	id := f.expiryJobs(t, v.ID)[0].ID
	run := waitRun(t, a.jobs, id, "succeeded", 30*time.Second)
	assert.Equal(t, int64(1), run.Removed[services.RemovedVaults])
	assert.Equal(t, "Vault expiry — delete vault "+v.ID[:8], run.Name)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", v.ID))
	assert.Zero(t, f.count(t, "SELECT count(*) FROM vault_items WHERE vault_id = $1", v.ID))
	assert.Empty(t, f.store.Keys(t, dir), "the vault's chunks are gone")
	select {
	case e := <-sub.Events():
		assert.Equal(t, services.EventVaultGone, e.Type)
	case <-time.After(10 * time.Second):
		t.Fatal("no vault.gone")
	}
	runs, _, err := a.jobs.Runs(context.Background(), services.JobVaultExpiry, 0, 10)
	require.NoError(t, err)
	require.Len(t, runs, 1, "a run that happened is history")
	assert.Equal(t, id, runs[0].ID)
}

func TestVaultExpiry_DeletingAVaultOrItsAccountLeavesNoPendingJob(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, planner := f.plannedVaults(a)

	v := f.newVault(t, vaults)
	require.Len(t, f.pendingExpiryJobs(t, v.ID), 1)
	require.NoError(t, vaults.Delete(context.Background(), f.owner, mustUUID(t, v.ID)))
	assert.Empty(t, f.expiryJobs(t, v.ID), "the UI delete removed the job with the vault")

	held := []services.VaultDetail{f.newVault(t, vaults), f.newVault(t, vaults)}
	admin := randomID(t)
	users := services.NewUserAdminService(f.pool, f.logger).WithBlobs(f.store).WithExpiry(planner)
	require.NoError(t, users.Delete(context.Background(), admin, f.owner))
	for _, h := range held {
		assert.Empty(t, f.expiryJobs(t, h.ID), "the account's vaults took their jobs with them")
	}
	assert.Zero(t, f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1", services.JobVaultExpiry))
}

func TestVaultExpiry_TheSweepRemovesTheJobsOfTheVaultsItDeletes(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, planner := f.plannedVaults(a)
	v := f.newVault(t, vaults)
	_, err := f.pool.Exec(context.Background(), `UPDATE vaults SET created_at = now() - interval '2 hours',
		max_expires_at = now() - interval '1 second', expires_at = now() - interval '1 second' WHERE id = $1`, v.ID)
	require.NoError(t, err)
	out, err := f.retention().WithExpiry(planner).Run(context.Background(), services.RetentionRun{Job: services.JobVaultRetention, Trigger: services.TriggerManual})
	require.NoError(t, err)
	assert.Equal(t, int64(1), out.Removed[services.RemovedVaults])
	assert.Empty(t, f.expiryJobs(t, v.ID))
}

func TestVaultExpiry_TwoInstancesRunADueJobOnce(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	b := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	created := []services.VaultDetail{f.newVault(t, vaults), f.newVault(t, vaults), f.newVault(t, vaults)}
	for _, v := range created {
		f.makeDue(t, v.ID)
	}
	a.start(t)
	b.start(t)
	for _, v := range created {
		id := f.expiryJobs(t, v.ID)[0].ID
		run := waitRun(t, b.jobs, id, "succeeded", 30*time.Second)
		assert.Equal(t, int64(1), run.Removed[services.RemovedVaults])
		jobs := f.expiryJobs(t, v.ID)
		require.Len(t, jobs, 1, "one job per vault")
		assert.Equal(t, 1, jobs[0].Attempts, "worked once")
		assert.Equal(t, 1, jobs[0].Workers, "by one instance")
		assert.Zero(t, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", v.ID))
	}
}

func TestVaultExpiry_ThePauseSwitchOfVaultRetentionPausesIt(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	vaults, _ := f.plannedVaults(a)
	v := f.newVault(t, vaults)
	_, err := a.jobs.SetEnabled(context.Background(), f.owner, services.JobVaultRetention, false)
	require.NoError(t, err)
	f.makeDue(t, v.ID)
	a.start(t)

	id := f.expiryJobs(t, v.ID)[0].ID
	run := waitRun(t, a.jobs, id, "skipped", 30*time.Second)
	assert.Equal(t, services.TriggerSchedule, run.Trigger)
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", v.ID), "paused: kept (unreachable by request-time checks)")

	_, err = a.jobs.SetEnabled(context.Background(), f.owner, services.JobVaultRetention, true)
	require.NoError(t, err)
	out, err := a.jobs.RunNow(context.Background(), f.owner, services.JobVaultRetention, "")
	require.NoError(t, err)
	swept := waitRun(t, a.jobs, out.Run.ID, "succeeded", 10*time.Second)
	assert.Equal(t, int64(1), swept.Removed[services.RemovedVaults], "the sweep catches it once resumed")
}

func TestVaultExpiry_TheBackfillPlansAJobForEveryVaultOnceAndIsIdempotent(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	planned, _ := f.plannedVaults(a)
	// Vaults created before per-vault jobs existed (no planner), and one created after.
	legacy := []services.VaultDetail{f.newVault(t, f.vaults), f.newVault(t, f.vaults), f.newVault(t, f.vaults)}
	recent := f.newVault(t, planned)
	recentJob := f.expiryJobs(t, recent.ID)[0]
	for _, v := range legacy {
		require.Empty(t, f.expiryJobs(t, v.ID))
	}

	n, err := services.BackfillVaultExpiry(context.Background(), f.pool, a.client)
	require.NoError(t, err)
	assert.Equal(t, len(legacy), n)
	for _, v := range legacy {
		jobs := f.expiryJobs(t, v.ID)
		require.Len(t, jobs, 1)
		assert.WithinDuration(t, f.expiresAt(t, v.ID), jobs[0].ScheduledAt, time.Millisecond)
	}
	assert.Equal(t, []expiryJob{recentJob}, f.expiryJobs(t, recent.ID), "a vault with its job is left alone")

	for range 2 {
		n, err = services.BackfillVaultExpiry(context.Background(), f.pool, a.client)
		require.NoError(t, err)
		assert.Zero(t, n, "nothing planned twice")
	}
	assert.Equal(t, len(legacy)+1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1", services.JobVaultExpiry))
}

func TestVaultExpiry_TheVaultRetentionSweepRunsHourly(t *testing.T) {
	schedule := services.DefaultJobSchedules[services.JobVaultRetention]
	assert.Equal(t, services.ScheduleHourly, schedule.Code)
	at := time.Date(2026, 11, 30, 10, 17, 33, 0, time.UTC)
	assert.Equal(t, time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC), schedule.Schedule.Next(at))
	assert.Equal(t, time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC), schedule.Schedule.Next(time.Date(2026, 11, 30, 11, 0, 0, 0, time.UTC)))
	assert.Equal(t, time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), schedule.Schedule.Next(time.Date(2026, 12, 1, 0, 59, 59, 0, time.FixedZone("CET", 3600))),
		"at minute 0 UTC whatever the zone it is asked in")
}
