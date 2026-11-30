package controllers

// Real-database tests of the retention jobs as River runs them (plan sections 9.2 and 10): the real
// workers, periodic jobs and dedupe rule on two "instances" (two River clients on one schema).
// Run now pressed on both at once yields one run; a run is worked and records its name and counts;
// two instances insert at most one run per tick; a paused schedule inserts nothing while Run now
// still runs; a run cut by an instance stopping is finished by the other, counted once.

import (
	"context"
	"crypto/rand"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/blobs"
	"zara/api/internal/framework/database/dbtest"
	"zara/api/internal/framework/jobs"
	"zara/api/internal/services"
)

type everySecond struct{}

func (everySecond) Next(t time.Time) time.Time { return t.UTC().Truncate(time.Second).Add(time.Second) }

var fastSchedules = map[string]services.JobSchedule{
	services.JobVaultRetention:   {Code: services.ScheduleHourly, Schedule: everySecond{}},
	services.JobAccountRetention: {Code: services.ScheduleDaily0300UTC, Schedule: services.DailyAt{Hour: 3}},
}

type jobsFixture struct {
	pool     *pgxpool.Pool
	schema   string
	settings *services.DefaultSettingsService
	store    *blobs.DiskStore
	vaults   *services.DefaultVaultService
	owner    pgtype.UUID
	logger   *slog.Logger
}

func newJobsFixture(t *testing.T) jobsFixture {
	t.Helper()
	schema := dbtest.NewSchema(t)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	store, err := blobs.NewDiskStore(filepath.Join(t.TempDir(), "blobs"))
	require.NoError(t, err)
	settings := services.NewSettingsService(schema.Pool)
	f := jobsFixture{pool: schema.Pool, schema: schema.Name, settings: settings, store: store, logger: logger,
		vaults: services.NewVaultService(schema.Pool, settings, logger).WithBlobs(store)}
	f.owner = randomID(t)
	_, err = f.pool.Exec(context.Background(), `INSERT INTO users (id, email, role_code, status, auth_method, created_by, updated_by)
		VALUES ($1, 'jane.doe@example.com', 'Standard', 'active', 'password', 'test', 'test')`, f.owner)
	require.NoError(t, err)
	return f
}

func randomID(t *testing.T) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	_, err := rand.Read(id.Bytes[:])
	require.NoError(t, err)
	id.Bytes[6] = (id.Bytes[6] & 0x0f) | 0x40
	id.Bytes[8] = (id.Bytes[8] & 0x3f) | 0x80
	id.Valid = true
	return id
}

func randomBytes(t *testing.T, n int) []byte {
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

// expiredVault creates a vault and moves its life into the past.
func (f jobsFixture) expiredVault(t *testing.T) string {
	t.Helper()
	v, err := f.vaults.Create(context.Background(), services.CreateVaultInputs{
		Owner: f.owner, Tag: randomBytes(t, 16), EncVaultID: randomBytes(t, 36), EncName: randomBytes(t, 44),
		WrappedVKOwner: randomBytes(t, 60), ShareSalt: randomBytes(t, 16), Verifier: randomBytes(t, 32),
		WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34),
	})
	require.NoError(t, err)
	_, err = f.pool.Exec(context.Background(), `UPDATE vaults SET created_at = now() - interval '7 days 1 second',
		max_expires_at = now() - interval '1 second', expires_at = now() - interval '1 second' WHERE id = $1`, v.ID)
	require.NoError(t, err)
	return v.ID
}

func (f jobsFixture) count(t *testing.T, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), sql, args...).Scan(&n))
	return n
}

// instance is one API instance's job side: its River client and job service.
type instance struct {
	client *jobs.Client
	jobs   *services.DefaultJobService
}

func (f jobsFixture) instance(t *testing.T, schedules map[string]services.JobSchedule, retention services.RetentionService) instance {
	t.Helper()
	js := services.NewJobService(f.pool, f.settings, schedules, f.logger)
	client, err := jobs.NewClient(f.pool, f.schema, f.logger, jobs.Options{
		Workers:           NewRetentionWorkers(retention, f.expiryService(), f.logger),
		PeriodicJobs:      js.PeriodicJobs(),
		Queues:            map[string]int{services.JobQueue: 2},
		JobTimeout:        time.Minute,
		RescueAfter:       2 * time.Minute,
		FetchPollInterval: 100 * time.Millisecond,
	})
	require.NoError(t, err)
	js.WithClient(client)
	return instance{client: client, jobs: js}
}

func (i instance) start(t *testing.T) {
	t.Helper()
	require.NoError(t, i.client.Start(context.Background()))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = i.client.StopAndCancel(ctx)
	})
}

func (f jobsFixture) retention() *services.DefaultRetentionService {
	return services.NewRetentionService(f.pool, f.settings, f.store, f.logger)
}

func waitRun(t *testing.T, js services.JobService, id int64, status string, within time.Duration) services.JobRun {
	t.Helper()
	deadline := time.Now().Add(within)
	for {
		run, err := js.Run(context.Background(), id)
		require.NoError(t, err)
		if run.Status == status {
			return run
		}
		if time.Now().After(deadline) {
			t.Fatalf("run %d is %s (error %q), not %s, after %s", id, run.Status, run.Error, status, within)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestJobs_RunNowOnTwoInstancesAtOnceYieldsOneRun(t *testing.T) {
	f := newJobsFixture(t)
	a, b := f.instance(t, services.DefaultJobSchedules, f.retention()), f.instance(t, services.DefaultJobSchedules, f.retention())
	ids := make([]int64, 10)
	already := make([]bool, 10)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() {
			js := a.jobs
			if i%2 == 1 {
				js = b.jobs
			}
			out, err := js.RunNow(context.Background(), f.owner, services.JobVaultRetention, "")
			assert.NoError(t, err)
			ids[i], already[i] = out.Run.ID, out.AlreadyRunning
		})
	}
	wg.Wait()
	for _, id := range ids {
		assert.Equal(t, ids[0], id, "every press returns the same run")
	}
	fresh := 0
	for _, a := range already {
		if !a {
			fresh++
		}
	}
	assert.Equal(t, 1, fresh, "exactly one press queued it")
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1", services.JobVaultRetention))
}

func TestJobs_ARunIsWorkedAndRecordsItsNameAndCounts(t *testing.T) {
	f := newJobsFixture(t)
	vault := f.expiredVault(t)
	a := f.instance(t, services.DefaultJobSchedules, f.retention())
	a.start(t)
	out, err := a.jobs.RunNow(context.Background(), f.owner, services.JobVaultRetention, "corr-1")
	require.NoError(t, err)
	assert.False(t, out.AlreadyRunning)
	assert.Equal(t, services.TriggerManual, out.Run.Trigger)

	run := waitRun(t, a.jobs, out.Run.ID, "succeeded", 10*time.Second)
	assert.Equal(t, "Vault retention — delete expired vaults", run.Name)
	assert.Equal(t, int64(1), run.Removed[services.RemovedVaults])
	assert.NotNil(t, run.StartedAt)
	assert.NotNil(t, run.FinishedAt)
	assert.Equal(t, 0, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", vault))

	defs, err := a.jobs.Definitions(context.Background())
	require.NoError(t, err)
	require.Len(t, defs, 2)
	assert.Equal(t, services.JobVaultRetention, defs[0].Key)
	require.NotNil(t, defs[0].LastRun)
	assert.Equal(t, out.Run.ID, defs[0].LastRun.ID)
	assert.Nil(t, defs[0].ActiveRun)
	assert.NotNil(t, defs[0].NextRunAt)
	assert.Equal(t, int64(90), defs[1].RetentionDays)
	runs, total, err := a.jobs.Runs(context.Background(), "", 0, 50)
	require.NoError(t, err)
	assert.Equal(t, 1, total)
	assert.Equal(t, out.Run.ID, runs[0].ID)
	_, err = a.jobs.Run(context.Background(), out.Run.ID+1000)
	assert.ErrorIs(t, err, services.ErrNotFound)
}

func TestJobs_TwoInstancesInsertAtMostOneRunPerTick(t *testing.T) {
	f := newJobsFixture(t)
	a, b := f.instance(t, fastSchedules, f.retention()), f.instance(t, fastSchedules, f.retention())
	a.start(t)
	b.start(t)
	time.Sleep(7 * time.Second)
	rows, err := f.pool.Query(context.Background(),
		`SELECT date_trunc('second', created_at) AS tick, count(*) FROM river_job WHERE kind = $1 GROUP BY 1`, services.JobVaultRetention)
	require.NoError(t, err)
	defer rows.Close()
	ticks := 0
	for rows.Next() {
		var tick time.Time
		var n int
		require.NoError(t, rows.Scan(&tick, &n))
		assert.Equal(t, 1, n, "tick %s inserted %d runs", tick, n)
		ticks++
	}
	assert.GreaterOrEqual(t, ticks, 2, "the elected leader inserted runs on schedule")
	assert.Zero(t, f.count(t, "SELECT count(*) FROM river_job WHERE kind = $1 AND state NOT IN ('completed', 'available', 'running')", services.JobVaultRetention))
}

func TestJobs_APausedScheduleInsertsNothingWhileRunNowStillRuns(t *testing.T) {
	f := newJobsFixture(t)
	a := f.instance(t, fastSchedules, f.retention())
	def, err := a.jobs.SetEnabled(context.Background(), f.owner, services.JobVaultRetention, false)
	require.NoError(t, err)
	assert.False(t, def.Enabled)
	assert.Nil(t, def.NextRunAt)
	vault := f.expiredVault(t)
	a.start(t)
	time.Sleep(3 * time.Second)
	assert.Zero(t, f.count(t, "SELECT count(*) FROM river_job"), "no scheduled run while paused")
	assert.Equal(t, 1, f.count(t, "SELECT count(*) FROM vaults WHERE id = $1", vault))

	out, err := a.jobs.RunNow(context.Background(), f.owner, services.JobVaultRetention, "")
	require.NoError(t, err)
	run := waitRun(t, a.jobs, out.Run.ID, "succeeded", 10*time.Second)
	assert.Equal(t, int64(1), run.Removed[services.RemovedVaults])

	_, err = a.jobs.SetEnabled(context.Background(), f.owner, services.JobVaultRetention, true)
	require.NoError(t, err)
	deadline := time.Now().Add(8 * time.Second)
	for f.count(t, "SELECT count(*) FROM river_job WHERE args->>'trigger' = 'schedule'") == 0 {
		require.True(t, time.Now().Before(deadline), "resumed: scheduled runs come back")
		time.Sleep(100 * time.Millisecond)
	}
}

// cutAfterFirstVault stops a run after its first committed vault until the instance stops.
type cutAfterFirstVault struct {
	inner   services.RetentionService
	reached chan struct{}
	once    sync.Once
}

func (c *cutAfterFirstVault) Run(ctx context.Context, in services.RetentionRun) (services.JobResult, error) {
	flush := in.Flush
	in.Flush = func(r services.JobResult) {
		flush(r)
		if r.Removed[services.RemovedVaults] >= 1 {
			c.once.Do(func() { close(c.reached) })
			<-ctx.Done()
		}
	}
	return c.inner.Run(ctx, in)
}

func TestJobs_ARunCutByAStoppingInstanceIsFinishedByAnotherCountedOnce(t *testing.T) {
	f := newJobsFixture(t)
	for range 3 {
		f.expiredVault(t)
	}
	cut := &cutAfterFirstVault{inner: f.retention().WithBatchSize(1), reached: make(chan struct{})}
	a := f.instance(t, services.DefaultJobSchedules, cut)
	require.NoError(t, a.client.Start(context.Background()))
	out, err := a.jobs.RunNow(context.Background(), f.owner, services.JobVaultRetention, "")
	require.NoError(t, err)
	select {
	case <-cut.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the run did not start")
	}
	stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	require.NoError(t, a.client.StopAndCancel(stopCtx))
	assert.Equal(t, 2, f.count(t, "SELECT count(*) FROM vaults"), "one batch was committed before the stop")

	b := f.instance(t, services.DefaultJobSchedules, f.retention().WithBatchSize(1))
	b.start(t)
	run := waitRun(t, b.jobs, out.Run.ID, "succeeded", 20*time.Second)
	assert.Equal(t, 2, f.count(t, "SELECT count(DISTINCT c) FROM river_job, unnest(attempted_by) AS c WHERE id = $1", out.Run.ID),
		"worked by both instances")
	assert.Equal(t, int64(3), run.Removed[services.RemovedVaults], "both attempts counted, nothing twice")
	assert.Zero(t, f.count(t, "SELECT count(*) FROM vaults"))
}

// expiryService is the service the per-vault expiry worker calls.
func (f jobsFixture) expiryService() services.VaultExpiryService { return f.retention() }
