package controllers

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// The retention jobs' workers (plan section 9.2). A worker is an entry point like an HTTP handler:
// it restores the correlation id, logs start, completion and failure, and makes one call to the
// retention service, which decides everything. A failure is returned to River, which records it on
// the run and retries it (on any instance) up to services.RetentionJobMaxAttempts times.

// VaultRetentionWorker runs the vault retention job.
type VaultRetentionWorker struct {
	river.WorkerDefaults[services.VaultRetentionArgs]
	retention services.RetentionService
	logger    *slog.Logger
}

// Work implements river.Worker.
func (w *VaultRetentionWorker) Work(ctx context.Context, job *river.Job[services.VaultRetentionArgs]) error {
	return runRetention(ctx, w.retention, w.logger, job.JobRow, job.Args.RetentionArgs)
}

// Timeout implements river.Worker.
func (w *VaultRetentionWorker) Timeout(*river.Job[services.VaultRetentionArgs]) time.Duration {
	return services.RetentionJobTimeout
}

// AccountRetentionWorker runs the account retention job.
type AccountRetentionWorker struct {
	river.WorkerDefaults[services.AccountRetentionArgs]
	retention services.RetentionService
	logger    *slog.Logger
}

// Work implements river.Worker.
func (w *AccountRetentionWorker) Work(ctx context.Context, job *river.Job[services.AccountRetentionArgs]) error {
	return runRetention(ctx, w.retention, w.logger, job.JobRow, job.Args.RetentionArgs)
}

// Timeout implements river.Worker.
func (w *AccountRetentionWorker) Timeout(*river.Job[services.AccountRetentionArgs]) time.Duration {
	return services.RetentionJobTimeout
}

// VaultExpiryWorker runs one vault's expiry job, due at the vault's expiry (plan section 9.2). Its
// only argument is the vault's row id. A vault not yet due (its expiry moved later while the job
// was already running) makes it snooze until then: River puts the same run back, scheduled.
type VaultExpiryWorker struct {
	river.WorkerDefaults[services.VaultExpiryArgs]
	expiry services.VaultExpiryService
	logger *slog.Logger
}

// Work implements river.Worker.
func (w *VaultExpiryWorker) Work(ctx context.Context, job *river.Job[services.VaultExpiryArgs]) error {
	logger := w.logger.With(
		slog.Int64("jobId", job.ID), slog.String("job", job.Kind), slog.Int("attempt", job.Attempt),
		slog.String("trigger", services.TriggerSchedule), slog.String("vaultId", job.Args.VaultRowID),
	)
	var vaultID pgtype.UUID
	if err := vaultID.Scan(job.Args.VaultRowID); err != nil || !vaultID.Valid {
		logger.ErrorContext(ctx, "job failed", slog.String("error", "invalid vault row id"))
		return river.JobCancel(errors.New("invalid vault row id"))
	}
	logger.InfoContext(ctx, "job started")
	out, err := w.expiry.ExpireVault(ctx, services.VaultExpiryRun{VaultID: vaultID, Previous: services.JobResultFromMetadata(job.Metadata)})
	if recordErr := river.RecordOutput(ctx, out.Result); recordErr != nil {
		logger.WarnContext(ctx, "job result not recorded", slog.String("error", recordErr.Error()))
	}
	if err != nil {
		logger.ErrorContext(ctx, "job failed", slog.String("name", out.Result.Name), slog.String("error", err.Error()))
		return err
	}
	if out.NotDueFor > 0 {
		logger.InfoContext(ctx, "job snoozed until the vault's expiry", slog.String("name", out.Result.Name), slog.Duration("notDueFor", out.NotDueFor))
		return river.JobSnooze(out.NotDueFor)
	}
	logger.InfoContext(ctx, "job completed", slog.String("name", out.Result.Name), slog.String("outcome", out.Result.Outcome),
		slog.Any("removed", out.Result.Removed), slog.String("skipped", out.Result.Skipped))
	return nil
}

// Timeout implements river.Worker.
func (w *VaultExpiryWorker) Timeout(*river.Job[services.VaultExpiryArgs]) time.Duration {
	return services.RetentionJobTimeout
}

// NewRetentionWorkers registers the two retention workers and the per-vault expiry worker.
func NewRetentionWorkers(retention services.RetentionService, expiry services.VaultExpiryService, logger *slog.Logger) *river.Workers {
	workers := river.NewWorkers()
	river.AddWorker(workers, &VaultRetentionWorker{retention: retention, logger: logger})
	river.AddWorker(workers, &AccountRetentionWorker{retention: retention, logger: logger})
	river.AddWorker(workers, &VaultExpiryWorker{expiry: expiry, logger: logger})
	return workers
}

func runRetention(ctx context.Context, retention services.RetentionService, logger *slog.Logger, row *rivertype.JobRow, args services.RetentionArgs) error {
	ctx = httpx.WithCorrelationID(ctx, args.CorrelationID)
	logger = logger.With(
		slog.Int64("jobId", row.ID), slog.String("job", row.Kind), slog.Int("attempt", row.Attempt),
		slog.String("trigger", args.Trigger), slog.String("requestedBy", args.RequestedBy),
		slog.String("correlationId", httpx.CorrelationID(ctx)),
	)
	logger.InfoContext(ctx, "job started")

	// The result so far is written to the run after every committed step, so the administration
	// sees progress and a retry after a restart continues the count.
	flush := func(result services.JobResult) {
		if err := river.RecordOutput(ctx, result); err != nil {
			logger.WarnContext(ctx, "job result not recorded", slog.String("error", err.Error()))
			return
		}
		client, err := river.ClientFromContextSafely[pgx.Tx](ctx)
		if err != nil {
			return
		}
		if _, err := client.JobUpdate(ctx, row.ID, &river.JobUpdateParams{Output: result}); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "job progress not saved", slog.String("error", err.Error()))
		}
	}
	result, err := retention.Run(ctx, services.RetentionRun{
		Job: row.Kind, Trigger: args.Trigger, Previous: services.JobResultFromMetadata(row.Metadata), Flush: flush,
	})
	if recordErr := river.RecordOutput(ctx, result); recordErr != nil {
		logger.WarnContext(ctx, "job result not recorded", slog.String("error", recordErr.Error()))
	}
	if err != nil {
		logger.ErrorContext(ctx, "job failed", slog.String("name", result.Name), slog.Any("removed", result.Removed), slog.String("error", err.Error()))
		return err
	}
	logger.InfoContext(ctx, "job completed", slog.String("name", result.Name), slog.Any("removed", result.Removed), slog.String("skipped", result.Skipped))
	return nil
}
