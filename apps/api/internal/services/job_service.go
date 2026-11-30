package services

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// The retention jobs of plan section 9.2. The key is also the River job kind.
const (
	JobVaultRetention   = "vault-retention"
	JobAccountRetention = "account-retention"
	// JobQueue is the River queue the retention jobs and the per-vault expiry jobs run on.
	JobQueue = "retention"
)

// JobKeys lists the jobs in the order the administration shows them (each with its schedule,
// pause switch and Run now). The per-vault expiry job (JobVaultExpiry) is not one of them: it has
// no schedule of its own, but its runs appear in the history (runKinds).
var JobKeys = []string{JobVaultRetention, JobAccountRetention}

// runKinds are the River kinds whose runs the administration lists and reads.
var runKinds = []string{JobVaultRetention, JobAccountRetention, JobVaultExpiry}

// What started a run.
const (
	TriggerSchedule = "schedule"
	TriggerManual   = "manual"
)

// Schedule codes, mapped to words by the web app.
const (
	ScheduleHourly       = "hourly"
	ScheduleDaily0300UTC = "daily-03:00-utc"
)

// Run limits: a run is stopped after RetentionJobTimeout; one left running by an instance that
// died is handed to another after RetentionJobRescueAfter; it is tried RetentionJobMaxAttempts times.
const (
	RetentionJobTimeout     = 10 * time.Minute
	RetentionJobRescueAfter = 15 * time.Minute
	RetentionJobMaxAttempts = 5
)

// RetentionArgs are a retention run's River arguments. None of them is part of the dedupe key,
// which is the job kind alone: whoever asks and whenever, at most one run of a job is waiting or
// running at a time.
type RetentionArgs struct {
	Trigger string `json:"trigger"`
	// RequestedBy is the administrator who pressed "Run now" (empty for scheduled runs).
	RequestedBy string `json:"requestedBy,omitempty"`
	// CorrelationID is the request's correlation id, restored in the run's log entries.
	CorrelationID string `json:"correlationId,omitempty"`
}

// VaultRetentionArgs are the arguments of a vault retention run.
type VaultRetentionArgs struct {
	RetentionArgs
}

// Kind implements river.JobArgs.
func (VaultRetentionArgs) Kind() string { return JobVaultRetention }

// InsertOpts implements river.JobArgsWithInsertOpts: every insertion, scheduled or manual.
func (VaultRetentionArgs) InsertOpts() river.InsertOpts { return retentionInsertOpts() }

// AccountRetentionArgs are the arguments of an account retention run.
type AccountRetentionArgs struct {
	RetentionArgs
}

// Kind implements river.JobArgs.
func (AccountRetentionArgs) Kind() string { return JobAccountRetention }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (AccountRetentionArgs) InsertOpts() river.InsertOpts { return retentionInsertOpts() }

// nonTerminalStates are the states in which a run blocks another of the same job (the dedupe
// rule of runner standards/jobs.md): waiting, running, or waiting for a retry.
var nonTerminalStates = []rivertype.JobState{
	rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
	rivertype.JobStateRetryable, rivertype.JobStateScheduled,
}

func retentionInsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       JobQueue,
		MaxAttempts: RetentionJobMaxAttempts,
		UniqueOpts:  river.UniqueOpts{ByState: nonTerminalStates},
	}
}

// argsFor returns the River arguments of a run of job.
func argsFor(job string, args RetentionArgs) river.JobArgs {
	if job == JobAccountRetention {
		return AccountRetentionArgs{RetentionArgs: args}
	}
	return VaultRetentionArgs{RetentionArgs: args}
}

// JobRun is one run as the administration shows it.
type JobRun struct {
	// ID is the run's unique id (the River job id).
	ID  int64
	Job string
	// Name is the descriptive name: recorded by the run, or the one it will carry if not started.
	Name    string
	Trigger string
	// RequestedBy is the administrator's account id for a manual run.
	RequestedBy string
	// Status is queued, running, retrying, succeeded, skipped, failed or cancelled.
	Status    string
	Attempt   int
	CreatedAt time.Time
	// ScheduledAt is when the run is or was due (a vault expiry run: the vault's expiry).
	ScheduledAt   time.Time
	StartedAt     *time.Time
	FinishedAt    *time.Time
	RetentionDays int64
	Removed       map[string]int64
	// Error is the last attempt's error, if any.
	Error string
}

// JobDefinition is one job with its schedule and state.
type JobDefinition struct {
	Key      string
	Schedule string
	Enabled  bool
	PausedAt *time.Time
	// NextRunAt is the next scheduled run; nil while paused.
	NextRunAt *time.Time
	// LastRun is the most recent finished run; ActiveRun the run waiting or running, if any.
	LastRun   *JobRun
	ActiveRun *JobRun
	// RetentionDays is the period the account job applies (0 for the vault job).
	RetentionDays int64
}

// RunNowOutputs is the run "Run now" started, or the one already waiting or running.
type RunNowOutputs struct {
	Run            JobRun
	AlreadyRunning bool
}

// JobService is the administration of the retention jobs (plan sections 5 and 9.2): definitions,
// pause and resume, run now, and the run history. Everything is read from PostgreSQL (River's
// tables and job_schedules), so every instance answers the same.
type JobService interface {
	Definitions(ctx context.Context) ([]JobDefinition, error)
	// SetEnabled pauses (false) or resumes (true) the job's schedule; ErrNotFound for another key.
	SetEnabled(ctx context.Context, actor pgtype.UUID, job string, enabled bool) (JobDefinition, error)
	// RunNow queues a run, or returns the one already waiting or running.
	RunNow(ctx context.Context, actor pgtype.UUID, job, correlationID string) (RunNowOutputs, error)
	// Runs lists runs, most recently due first, of one job ("" = all, vault expiry runs included
	// once due — a vault's expiry job waiting for its time is not history yet).
	Runs(ctx context.Context, job string, skip, take int) ([]JobRun, int, error)
	// Run reads one run (a vault expiry run too, even still waiting); ErrNotFound for another kind.
	Run(ctx context.Context, id int64) (JobRun, error)
}
