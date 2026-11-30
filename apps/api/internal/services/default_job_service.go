package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"zara/api/internal/db"
)

// Hourly runs at the start of every hour (minute 0, UTC). Aligned schedules let any instance
// compute the next run the elected leader will insert.
type Hourly struct{}

// Next implements river.PeriodicSchedule.
func (Hourly) Next(t time.Time) time.Time { return t.UTC().Truncate(time.Hour).Add(time.Hour) }

// DailyAt runs once a day at Hour:00 UTC.
type DailyAt struct{ Hour int }

// Next implements river.PeriodicSchedule.
func (d DailyAt) Next(t time.Time) time.Time {
	t = t.UTC()
	next := time.Date(t.Year(), t.Month(), t.Day(), d.Hour, 0, 0, 0, time.UTC)
	if !next.After(t) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

// JobSchedule is a job's schedule and the code the web app shows it with.
type JobSchedule struct {
	Code     string
	Schedule river.PeriodicSchedule
}

// DefaultJobSchedules are plan section 9.2's schedules. The vault retention job is the hourly
// safety net: each vault is deleted at its expiry by its own job (JobVaultExpiry).
var DefaultJobSchedules = map[string]JobSchedule{
	JobVaultRetention:   {Code: ScheduleHourly, Schedule: Hourly{}},
	JobAccountRetention: {Code: ScheduleDaily0300UTC, Schedule: DailyAt{Hour: 3}},
}

// DefaultJobService implements JobService with River (runs) and job_schedules (pause switches).
type DefaultJobService struct {
	pool      *pgxpool.Pool
	client    *river.Client[pgx.Tx]
	settings  SettingsService
	schedules map[string]JobSchedule
	logger    *slog.Logger
}

// NewJobService returns the job service. The River client is given later (WithClient): it is built
// from PeriodicJobs.
func NewJobService(pool *pgxpool.Pool, settings SettingsService, schedules map[string]JobSchedule, logger *slog.Logger) *DefaultJobService {
	return &DefaultJobService{pool: pool, settings: settings, schedules: schedules, logger: logger}
}

// WithClient sets the River client runs are queued and read through.
func (s *DefaultJobService) WithClient(client *river.Client[pgx.Tx]) *DefaultJobService {
	s.client = client
	return s
}

// PeriodicJobs are the River periodic jobs. River runs them on the elected leader only, so each
// tick inserts at most one run whatever the number of instances, and the dedupe rule refuses it
// while a run of the job is still waiting or running. A paused job inserts nothing; the worker
// checks again (a run inserted just before the pause does nothing either).
func (s *DefaultJobService) PeriodicJobs() []*river.PeriodicJob {
	out := make([]*river.PeriodicJob, 0, len(JobKeys))
	for _, key := range JobKeys {
		schedule, ok := s.schedules[key]
		if !ok {
			continue
		}
		out = append(out, river.NewPeriodicJob(schedule.Schedule, func() (river.JobArgs, *river.InsertOpts) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			paused, err := jobPaused(ctx, db.New(s.pool), key)
			if err != nil {
				// Insert anyway: the worker reads the switch again before doing anything.
				s.logger.Warn("job schedule not read", slog.String("job", key), slog.String("error", err.Error()))
			} else if paused {
				return nil, nil
			}
			return argsFor(key, RetentionArgs{Trigger: TriggerSchedule}), nil
		}, &river.PeriodicJobOpts{ID: key}))
	}
	return out
}

func (s *DefaultJobService) known(job string) bool { return slices.Contains(JobKeys, job) }

// Definitions implements JobService.
func (s *DefaultJobService) Definitions(ctx context.Context) ([]JobDefinition, error) {
	rows, err := db.New(s.pool).ListJobSchedules(ctx)
	if err != nil {
		return nil, fmt.Errorf("read job schedules: %w", err)
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return nil, err
	}
	byKey := make(map[string]db.JobSchedule, len(rows))
	for _, r := range rows {
		byKey[r.JobKey] = r
	}
	out := make([]JobDefinition, 0, len(JobKeys))
	for _, key := range JobKeys {
		def, err := s.definition(ctx, key, byKey[key], settings)
		if err != nil {
			return nil, err
		}
		out = append(out, def)
	}
	return out, nil
}

func (s *DefaultJobService) definition(ctx context.Context, key string, row db.JobSchedule, settings Settings) (JobDefinition, error) {
	def := JobDefinition{Key: key, Schedule: s.schedules[key].Code, Enabled: !row.PausedAt.Valid}
	if key == JobAccountRetention {
		def.RetentionDays = settings.AccountRetentionDays
	}
	if row.PausedAt.Valid {
		t := row.PausedAt.Time.UTC()
		def.PausedAt = &t
	} else if schedule := s.schedules[key].Schedule; schedule != nil {
		next := schedule.Next(timeNow())
		def.NextRunAt = &next
	}
	finished := []rivertype.JobState{rivertype.JobStateCompleted, rivertype.JobStateDiscarded, rivertype.JobStateCancelled}
	last, err := s.latest(ctx, key, finished, settings)
	if err != nil {
		return JobDefinition{}, err
	}
	active, err := s.latest(ctx, key, nonTerminalStates, settings)
	if err != nil {
		return JobDefinition{}, err
	}
	def.LastRun, def.ActiveRun = last, active
	return def, nil
}

func (s *DefaultJobService) latest(ctx context.Context, key string, states []rivertype.JobState, settings Settings) (*JobRun, error) {
	result, err := s.client.JobList(ctx, river.NewJobListParams().Kinds(key).States(states...).
		OrderBy(river.JobListOrderByID, river.SortOrderDesc).First(1))
	if err != nil {
		return nil, fmt.Errorf("read runs: %w", err)
	}
	if len(result.Jobs) == 0 {
		return nil, nil
	}
	run := toJobRun(result.Jobs[0], settings)
	return &run, nil
}

// SetEnabled implements JobService.
func (s *DefaultJobService) SetEnabled(ctx context.Context, actor pgtype.UUID, job string, enabled bool) (JobDefinition, error) {
	if !s.known(job) {
		return JobDefinition{}, ErrNotFound
	}
	row, err := db.New(s.pool).SetJobPaused(ctx, db.SetJobPausedParams{Paused: !enabled, Actor: uuidString(actor), JobKey: job})
	if errors.Is(err, pgx.ErrNoRows) {
		return JobDefinition{}, ErrNotFound
	}
	if err != nil {
		return JobDefinition{}, fmt.Errorf("set job schedule: %w", err)
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return JobDefinition{}, err
	}
	return s.definition(ctx, job, row, settings)
}

// RunNow implements JobService. The insertion carries the same dedupe rule as a scheduled one, so
// two presses — on any instances, at the same moment — yield one run.
func (s *DefaultJobService) RunNow(ctx context.Context, actor pgtype.UUID, job, correlationID string) (RunNowOutputs, error) {
	if !s.known(job) {
		return RunNowOutputs{}, ErrNotFound
	}
	inserted, err := s.client.Insert(ctx, argsFor(job, RetentionArgs{Trigger: TriggerManual, RequestedBy: uuidString(actor), CorrelationID: correlationID}), nil)
	if err != nil {
		return RunNowOutputs{}, fmt.Errorf("queue run: %w", err)
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return RunNowOutputs{}, err
	}
	return RunNowOutputs{Run: toJobRun(inserted.Job, settings), AlreadyRunning: inserted.UniqueSkippedAsDuplicate}, nil
}

// historyFilter selects the runs of the history: the given kinds, without vault expiry jobs still
// waiting for their vault's time (one per live vault — not history yet).
const historyFilter = "kind = ANY($1) AND NOT (kind = '" + JobVaultExpiry + "' AND state = 'scheduled')"

// Runs implements JobService. The page of ids and the total come from river_job; the rows are read
// through the River client, which owns their format. Runs are ordered by when they were due, so a
// vault expiry job planned days ago shows where it ran, not where it was planned.
func (s *DefaultJobService) Runs(ctx context.Context, job string, skip, take int) ([]JobRun, int, error) {
	kinds := runKinds
	if job != "" {
		if !slices.Contains(runKinds, job) {
			return nil, 0, ErrNotFound
		}
		kinds = []string{job}
	}
	var total int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM river_job WHERE "+historyFilter, kinds).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count runs: %w", err)
	}
	rows, err := s.pool.Query(ctx, "SELECT id FROM river_job WHERE "+historyFilter+" ORDER BY scheduled_at DESC, id DESC OFFSET $2 LIMIT $3", kinds, skip, take)
	if err != nil {
		return nil, 0, fmt.Errorf("list runs: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		return nil, 0, fmt.Errorf("list runs: %w", err)
	}
	if len(ids) == 0 {
		return []JobRun{}, total, nil
	}
	result, err := s.client.JobList(ctx, river.NewJobListParams().IDs(ids...).
		OrderBy(river.JobListOrderByID, river.SortOrderDesc).First(len(ids)))
	if err != nil {
		return nil, 0, fmt.Errorf("read runs: %w", err)
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return nil, 0, err
	}
	byID := make(map[int64]*rivertype.JobRow, len(result.Jobs))
	for _, row := range result.Jobs {
		byID[row.ID] = row
	}
	out := make([]JobRun, 0, len(ids))
	for _, id := range ids {
		if row, ok := byID[id]; ok {
			out = append(out, toJobRun(row, settings))
		}
	}
	return out, total, nil
}

// Run implements JobService.
func (s *DefaultJobService) Run(ctx context.Context, id int64) (JobRun, error) {
	row, err := s.client.JobGet(ctx, id)
	if errors.Is(err, rivertype.ErrNotFound) {
		return JobRun{}, ErrNotFound
	}
	if err != nil {
		return JobRun{}, fmt.Errorf("read run: %w", err)
	}
	if !slices.Contains(runKinds, row.Kind) {
		return JobRun{}, ErrNotFound
	}
	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return JobRun{}, err
	}
	return toJobRun(row, settings), nil
}

func toJobRun(row *rivertype.JobRow, settings Settings) JobRun {
	var args RetentionArgs
	_ = json.Unmarshal(row.EncodedArgs, &args)
	result := JobResultFromMetadata(row.Metadata)
	run := JobRun{
		ID: row.ID, Job: row.Kind, Name: result.Name, Trigger: args.Trigger, RequestedBy: args.RequestedBy,
		Attempt: row.Attempt, CreatedAt: row.CreatedAt.UTC(), ScheduledAt: row.ScheduledAt.UTC(),
		RetentionDays: result.RetentionDays, Removed: result.Removed,
	}
	if row.Kind == JobVaultExpiry {
		// Always started by its schedule: the vault's expiry.
		var expiry VaultExpiryArgs
		_ = json.Unmarshal(row.EncodedArgs, &expiry)
		run.Trigger = TriggerSchedule
		if run.Name == "" {
			run.Name = VaultExpiryRunName(expiry.VaultRowID)
		}
	}
	if run.Name == "" {
		days := result.RetentionDays
		if days == 0 && row.Kind == JobAccountRetention {
			days = settings.AccountRetentionDays
			run.RetentionDays = days
		}
		run.Name = RunName(row.Kind, days)
	}
	if row.AttemptedAt != nil {
		t := row.AttemptedAt.UTC()
		run.StartedAt = &t
	}
	if row.FinalizedAt != nil {
		t := row.FinalizedAt.UTC()
		run.FinishedAt = &t
	}
	switch row.State {
	case rivertype.JobStateRunning:
		run.Status = "running"
	case rivertype.JobStateRetryable:
		run.Status = "retrying"
	case rivertype.JobStateCompleted:
		run.Status = "succeeded"
		if result.Skipped != "" {
			run.Status = "skipped"
		}
	case rivertype.JobStateDiscarded:
		run.Status = "failed"
	case rivertype.JobStateCancelled:
		run.Status = "cancelled"
	default:
		run.Status = "queued"
	}
	if n := len(row.Errors); n > 0 && run.Status != "succeeded" && run.Status != "skipped" {
		run.Error = row.Errors[n-1].Error
	}
	return run
}
