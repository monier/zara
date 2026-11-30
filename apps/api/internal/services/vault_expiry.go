package services

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// JobVaultExpiry is the per-vault expiry job of plan section 9.2: one River job per vault, due at
// the vault's expires_at. It is also the River job kind. It has no schedule and no pause switch of
// its own: the vault retention job's switch pauses it too (one control for "vault deletion").
const JobVaultExpiry = "vault-expiry"

// VaultExpiryArgs are a vault expiry run's River arguments: the vault's row id and nothing else —
// never the vault ID, its tag or its name (zero knowledge). The row id is also the dedupe key:
// River keeps at most one waiting, scheduled or running expiry job per vault.
type VaultExpiryArgs struct {
	VaultRowID string `json:"vaultRowId" river:"unique"`
}

// Kind implements river.JobArgs.
func (VaultExpiryArgs) Kind() string { return JobVaultExpiry }

// InsertOpts implements river.JobArgsWithInsertOpts. The time is given at insertion.
func (VaultExpiryArgs) InsertOpts() river.InsertOpts { return vaultExpiryInsertOpts(time.Time{}) }

// pendingExpiryStates are the states in which an expiry job has not started: the ones replaced
// when the expiry changes and removed when the vault is deleted. A running job cannot be deleted
// (River never deletes one); it re-reads the vault under its lock instead.
var pendingExpiryStates = []rivertype.JobState{
	rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateScheduled, rivertype.JobStateRetryable,
}

func vaultExpiryInsertOpts(at time.Time) river.InsertOpts {
	return river.InsertOpts{
		Queue:       JobQueue,
		MaxAttempts: RetentionJobMaxAttempts,
		ScheduledAt: at,
		UniqueOpts:  river.UniqueOpts{ByArgs: true, ByState: nonTerminalStates},
	}
}

// VaultExpiryRunName is the descriptive name of a vault expiry run: the job and the first eight
// characters of the vault's row id (the server's own uuid, which the logs also carry).
func VaultExpiryRunName(vaultRowID string) string {
	short := vaultRowID
	if len(short) > 8 {
		short = short[:8]
	}
	return fmt.Sprintf("Vault expiry — delete vault %s", short)
}

// VaultExpiryPlanner keeps each vault's expiry job in step with the vault, inside the caller's
// transaction — the same one that creates, changes or deletes the vault, so the job and the vault
// commit or roll back together.
type VaultExpiryPlanner interface {
	// Plan replaces the vault's pending expiry job with one due at `at`.
	Plan(ctx context.Context, tx pgx.Tx, vaultID pgtype.UUID, at time.Time) error
	// Cancel removes the pending expiry jobs of deleted vaults.
	Cancel(ctx context.Context, tx pgx.Tx, vaultIDs []pgtype.UUID) error
}

// RiverVaultExpiryPlanner implements VaultExpiryPlanner with River's transactional API.
//
// Replace-on-change: the vault's pending job is deleted (JobDeleteManyTx, filtered by kind, the
// pending states and the row id in the arguments), then a new one is inserted (InsertTx) with the
// vault's row id as a unique argument. River's unique insertion has no "replace" mode, so the
// delete comes first; the unique key guarantees there is never a second job for the vault. If a
// job of the vault is running at that moment (River never deletes a running job), the insertion
// is skipped as a duplicate: that job waits for the vault's row lock this transaction holds, reads
// the new expiry, and — the vault not being due — snoozes itself until then.
type RiverVaultExpiryPlanner struct {
	client *river.Client[pgx.Tx]
}

// NewVaultExpiryPlanner returns the planner. The River client is given later (WithClient), as it
// is built after the workers that need the services.
func NewVaultExpiryPlanner() *RiverVaultExpiryPlanner { return &RiverVaultExpiryPlanner{} }

// WithClient sets the River client jobs are inserted and deleted through.
func (p *RiverVaultExpiryPlanner) WithClient(client *river.Client[pgx.Tx]) *RiverVaultExpiryPlanner {
	p.client = client
	return p
}

// Plan implements VaultExpiryPlanner.
func (p *RiverVaultExpiryPlanner) Plan(ctx context.Context, tx pgx.Tx, vaultID pgtype.UUID, at time.Time) error {
	if err := p.Cancel(ctx, tx, []pgtype.UUID{vaultID}); err != nil {
		return err
	}
	opts := vaultExpiryInsertOpts(at)
	if _, err := p.client.InsertTx(ctx, tx, VaultExpiryArgs{VaultRowID: uuidString(vaultID)}, &opts); err != nil {
		return fmt.Errorf("plan vault expiry: %w", err)
	}
	return nil
}

// Cancel implements VaultExpiryPlanner.
func (p *RiverVaultExpiryPlanner) Cancel(ctx context.Context, tx pgx.Tx, vaultIDs []pgtype.UUID) error {
	if len(vaultIDs) == 0 {
		return nil
	}
	ids := make([]string, 0, len(vaultIDs))
	for _, id := range vaultIDs {
		ids = append(ids, uuidString(id))
	}
	const batch = 1000
	for {
		result, err := p.client.JobDeleteManyTx(ctx, tx, river.NewJobDeleteManyParams().
			Kinds(JobVaultExpiry).States(pendingExpiryStates...).
			Where("args->>'vaultRowId' = any(@vault_row_ids::text[])", river.NamedArgs{"vault_row_ids": ids}).
			First(batch))
		if err != nil {
			return fmt.Errorf("cancel vault expiry: %w", err)
		}
		if len(result.Jobs) < batch {
			return nil
		}
	}
}

// planExpiry and cancelExpiry do nothing without a planner (services built for tests that do not
// involve jobs).
func planExpiry(ctx context.Context, p VaultExpiryPlanner, tx pgx.Tx, vaultID pgtype.UUID, at time.Time) error {
	if p == nil {
		return nil
	}
	return p.Plan(ctx, tx, vaultID, at)
}

func cancelExpiry(ctx context.Context, p VaultExpiryPlanner, tx pgx.Tx, vaultIDs []pgtype.UUID) error {
	if p == nil || len(vaultIDs) == 0 {
		return nil
	}
	return p.Cancel(ctx, tx, vaultIDs)
}

// VaultExpiryRun is one attempt of a vault's expiry job.
type VaultExpiryRun struct {
	VaultID pgtype.UUID
	// Previous is what earlier attempts recorded (from the River row).
	Previous JobResult
}

// Outcomes of a vault expiry run (JobResult.Outcome).
const (
	ExpiryDeleted = "deleted"
	ExpiryGone    = "gone"
	ExpiryNotDue  = "notDue"
)

// VaultExpiryService performs the per-vault expiry job's work. It is called by its worker only.
type VaultExpiryService interface {
	// ExpireVault locks the vault and deletes it — rows, chunks, vault.gone, as the vault retention
	// job does — only if its expiry has passed (database clock). A vault already gone is a no-op.
	// A vault not yet due is left alone and NotDueFor says how long until it is (the worker snoozes
	// the job that long). A paused vault retention job makes it record "skipped".
	ExpireVault(ctx context.Context, in VaultExpiryRun) (VaultExpiryOutputs, error)
}

// VaultExpiryOutputs is the run's result and, for a vault not yet due, the time left.
type VaultExpiryOutputs struct {
	Result    JobResult
	NotDueFor time.Duration
}
