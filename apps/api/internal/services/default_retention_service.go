package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"zara/api/internal/db"
	"zara/api/internal/framework/blobs"
)

// retentionActor stamps the rows the retention jobs change (updated_by).
const retentionActor = "system:retention"

// DefaultRetentionService implements RetentionService over PostgreSQL and the chunk store.
type DefaultRetentionService struct {
	pool     *pgxpool.Pool
	settings SettingsService
	blobs    blobs.Store
	// expiry removes the pending expiry jobs of the vaults the sweeps delete (nil: none).
	expiry    VaultExpiryPlanner
	logger    *slog.Logger
	batchSize int32
	// stagingAge is how old a staging object must be to be swept (StagingFileAge; tests shorten
	// it, since object times cannot be set back).
	stagingAge time.Duration
}

// NewRetentionService returns the retention service. store may be nil (no chunk sweep).
func NewRetentionService(pool *pgxpool.Pool, settings SettingsService, store blobs.Store, logger *slog.Logger) *DefaultRetentionService {
	return &DefaultRetentionService{pool: pool, settings: settings, blobs: store, logger: logger, batchSize: RetentionBatchSize, stagingAge: StagingFileAge}
}

// WithBatchSize changes how many rows one transaction handles (tests use small batches to cut a
// run between two of them).
func (s *DefaultRetentionService) WithBatchSize(n int32) *DefaultRetentionService {
	s.batchSize = n
	return s
}

// WithExpiry sets the planner whose pending per-vault expiry jobs the sweeps remove with their vaults.
func (s *DefaultRetentionService) WithExpiry(planner VaultExpiryPlanner) *DefaultRetentionService {
	s.expiry = planner
	return s
}

// Run implements RetentionService.
func (s *DefaultRetentionService) Run(ctx context.Context, in RetentionRun) (JobResult, error) {
	result := in.Previous.clone()
	flush := func() {
		if in.Flush != nil {
			in.Flush(result.clone())
		}
	}
	add := func(key string, n int64) {
		if n == 0 {
			return
		}
		result.Removed[key] += n
		flush()
	}

	settings, err := s.settings.Settings(ctx)
	if err != nil {
		return result, err
	}
	if in.Job == JobAccountRetention {
		// The period of the attempt that starts the run is the one its name announces; a retry
		// keeps it, so one run never applies two periods.
		if result.RetentionDays == 0 {
			result.RetentionDays = settings.AccountRetentionDays
		}
	}
	result.Name = RunName(in.Job, result.RetentionDays)

	if in.Trigger == TriggerSchedule {
		paused, err := jobPaused(ctx, db.New(s.pool), in.Job)
		if err != nil {
			return result, err
		}
		if paused {
			result.Skipped = SkippedPaused
			flush()
			return result, nil
		}
	}
	flush()

	switch in.Job {
	case JobVaultRetention:
		err = s.purgeVaults(ctx, add)
	case JobAccountRetention:
		err = s.purgeAccounts(ctx, int32(result.RetentionDays), add)
	default:
		err = fmt.Errorf("unknown retention job %q", in.Job)
	}
	return result, err
}

func jobPaused(ctx context.Context, q *db.Queries, job string) (bool, error) {
	row, err := q.GetJobSchedule(ctx, job)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read job schedule: %w", err)
	}
	return row.PausedAt.Valid, nil
}

func (s *DefaultRetentionService) purgeVaults(ctx context.Context, add func(string, int64)) error {
	if err := s.deleteExpiredVaults(ctx, add); err != nil {
		return err
	}
	if err := s.deleteStaleUploads(ctx, add); err != nil {
		return err
	}
	if err := s.sweepChunkFolders(ctx, add); err != nil {
		return err
	}
	return s.deleteShortLivedRows(ctx, add)
}

// deleteExpiredVaults removes expired vaults batch by batch: rows (items, viewer rows by cascade)
// and vault.gone in one transaction, chunks after it commits.
func (s *DefaultRetentionService) deleteExpiredVaults(ctx context.Context, add func(string, int64)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var ids []pgtype.UUID
		err := inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
			rows, err := q.DeleteExpiredVaults(ctx, s.batchSize)
			if err != nil {
				return fmt.Errorf("delete expired vaults: %w", err)
			}
			for _, row := range rows {
				if err := notifyVault(ctx, q, row.ID, row.Seq+1, EventVaultGone, pgtype.UUID{}); err != nil {
					return err
				}
				ids = append(ids, row.ID)
			}
			return cancelExpiry(ctx, s.expiry, tx, ids)
		})
		if err != nil {
			return err
		}
		removeBlobs(ctx, s.blobs, s.logger, ids, pgtype.UUID{}, pgtype.UUID{})
		for _, id := range ids {
			s.logger.DebugContext(ctx, "expired vault deleted", slog.String("vaultId", uuidString(id)))
		}
		add(RemovedVaults, int64(len(ids)))
		if len(ids) < int(s.batchSize) {
			return nil
		}
	}
}

// deleteStaleUploads removes uploads left unfinished for StaleUploadAge as an owner's delete does:
// under the vault's lock, with the stored total lowered, seq bumped and item.deleted announced.
func (s *DefaultRetentionService) deleteStaleUploads(ctx context.Context, add func(string, int64)) error {
	idle := StaleUploadAge.Seconds()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidates, err := db.New(s.pool).ListStaleUploads(ctx, db.ListStaleUploadsParams{IdleSeconds: idle, BatchSize: s.batchSize})
		if err != nil {
			return fmt.Errorf("list stale uploads: %w", err)
		}
		removed := 0
		for _, c := range candidates {
			deleted := false
			err := inTx(ctx, s.pool, func(q *db.Queries) error {
				if _, err := q.LockLiveVault(ctx, c.VaultID); errors.Is(err, pgx.ErrNoRows) {
					return nil // expired or deleted meanwhile: the vault goes as a whole
				} else if err != nil {
					return fmt.Errorf("lock vault: %w", err)
				}
				size, err := q.DeleteStaleUpload(ctx, db.DeleteStaleUploadParams{ID: c.ID, VaultID: c.VaultID, IdleSeconds: idle})
				if errors.Is(err, pgx.ErrNoRows) {
					return nil // completed, deleted or resumed meanwhile
				}
				if err != nil {
					return fmt.Errorf("delete upload: %w", err)
				}
				bumped, err := q.BumpVault(ctx, db.BumpVaultParams{ID: c.VaultID, BytesDelta: -size, Actor: retentionActor})
				if err != nil {
					return fmt.Errorf("bump vault: %w", err)
				}
				deleted = true
				return notifyVault(ctx, q, c.VaultID, bumped.Seq, EventItemDeleted, c.ID)
			})
			if err != nil {
				return err
			}
			if deleted {
				removeBlobs(ctx, s.blobs, s.logger, nil, c.VaultID, c.ID)
				s.logger.DebugContext(ctx, "stale upload deleted", slog.String("vaultId", uuidString(c.VaultID)), slog.String("itemId", uuidString(c.ID)))
				removed++
				add(RemovedUploads, 1)
			}
		}
		if len(candidates) < int(s.batchSize) || removed == 0 {
			return nil
		}
	}
}

// sweepChunkFolders removes stored chunks nothing can reach any more: those whose vault row is
// gone (a post-commit removal that failed, or a chunk staged while its vault was being deleted),
// those whose item row is gone inside a live vault (a failed item removal), and stale staging
// objects.
func (s *DefaultRetentionService) sweepChunkFolders(ctx context.Context, add func(string, int64)) error {
	if s.blobs == nil {
		return nil
	}
	folders, err := s.blobs.Vaults(ctx)
	if err != nil {
		return fmt.Errorf("list chunk prefixes: %w", err)
	}
	const page = 1000
	var liveVaults []pgtype.UUID
	for start := 0; start < len(folders); start += page {
		if err := ctx.Err(); err != nil {
			return err
		}
		names := folders[start:min(start+page, len(folders))]
		ids := make([]pgtype.UUID, 0, len(names))
		for _, name := range names {
			var id pgtype.UUID
			if id.Scan(name) == nil {
				ids = append(ids, id)
			}
		}
		existing, err := db.New(s.pool).ExistingVaultIDs(ctx, ids)
		if err != nil {
			return fmt.Errorf("match chunk prefixes: %w", err)
		}
		live := make(map[[16]byte]bool, len(existing))
		for _, id := range existing {
			live[id.Bytes] = true
		}
		var orphans int64
		for _, id := range ids {
			if live[id.Bytes] {
				liveVaults = append(liveVaults, id)
				continue
			}
			if err := s.blobs.DeleteVault(ctx, uuidString(id)); err != nil {
				s.logger.WarnContext(ctx, "orphan vault chunks not removed", slog.String("vaultId", uuidString(id)), slog.String("error", err.Error()))
				continue
			}
			orphans++
		}
		add(RemovedOrphanFolders, orphans)
	}
	if err := s.sweepOrphanItems(ctx, liveVaults, add); err != nil {
		return err
	}
	staging, err := s.blobs.SweepStaging(ctx, s.stagingAge)
	if err != nil {
		return fmt.Errorf("sweep staging objects: %w", err)
	}
	add(RemovedStagingFiles, int64(staging))
	return nil
}

// sweepOrphanItems removes, in each live vault, the chunks of items whose row is gone. It lists
// the vault's chunk prefixes and matches them against the vault's items in one query per vault.
func (s *DefaultRetentionService) sweepOrphanItems(ctx context.Context, vaults []pgtype.UUID, add func(string, int64)) error {
	var orphans int64
	for _, vaultID := range vaults {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := s.blobs.Items(ctx, uuidString(vaultID))
		if err != nil {
			return fmt.Errorf("list item chunk prefixes: %w", err)
		}
		if len(names) == 0 {
			continue
		}
		ids := make([]pgtype.UUID, 0, len(names))
		for _, name := range names {
			var id pgtype.UUID
			if id.Scan(name) == nil {
				ids = append(ids, id)
			}
		}
		existing, err := db.New(s.pool).ExistingItemIDs(ctx, db.ExistingItemIDsParams{VaultID: vaultID, Ids: ids})
		if err != nil {
			return fmt.Errorf("match item chunk prefixes: %w", err)
		}
		live := make(map[[16]byte]bool, len(existing))
		for _, id := range existing {
			live[id.Bytes] = true
		}
		for _, id := range ids {
			if live[id.Bytes] {
				continue
			}
			if err := s.blobs.DeleteItem(ctx, uuidString(vaultID), uuidString(id)); err != nil {
				s.logger.WarnContext(ctx, "orphan item chunks not removed", slog.String("itemId", uuidString(id)), slog.String("error", err.Error()))
				continue
			}
			orphans++
		}
	}
	add(RemovedOrphanItems, orphans)
	return nil
}

// deleteShortLivedRows removes expired sessions and viewer sessions, old viewer attempts, stale
// "viewing now" rows, idle viewer identifiers, old rate events and expired single sign-on
// handshakes.
func (s *DefaultRetentionService) deleteShortLivedRows(ctx context.Context, add func(string, int64)) error {
	q := db.New(s.pool)
	steps := []struct {
		key string
		run func() (int64, error)
	}{
		{RemovedSessions, func() (int64, error) { return q.DeleteExpiredSessions(ctx) }},
		{RemovedViewerSessions, func() (int64, error) { return q.DeleteExpiredViewerSessions(ctx) }},
		{RemovedViewerAttempts, func() (int64, error) { return q.DeleteOldViewerAttempts(ctx, ViewerAttemptRetention.Seconds()) }},
		{RemovedViewerStreams, func() (int64, error) { return q.DeleteStaleViewerStreams(ctx, ViewerStreamRetention.Seconds()) }},
		{RemovedViewers, func() (int64, error) { return q.DeleteIdleViewers(ctx, IdleViewerAge.Seconds()) }},
		{RemovedRateEvents, func() (int64, error) { return q.DeleteOldRateEvents(ctx, RateEventRetention.Seconds()) }},
		{RemovedOIDCStates, func() (int64, error) { return q.DeleteExpiredOidcStates(ctx) }},
	}
	for _, step := range steps {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := step.run()
		if err != nil {
			return fmt.Errorf("delete %s: %w", step.key, err)
		}
		add(step.key, n)
	}
	return nil
}

// purgeAccounts removes the accounts past the retention period one transaction each, through the
// path an administrator's delete takes: their vaults first (vault.gone), then the account (its
// sessions by cascade); chunks once it commits.
func (s *DefaultRetentionService) purgeAccounts(ctx context.Context, days int32, add func(string, int64)) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		candidates, err := db.New(s.pool).ListRetainedAccountCandidates(ctx, db.ListRetainedAccountCandidatesParams{RetentionDays: days, BatchSize: s.batchSize})
		if err != nil {
			return fmt.Errorf("list inactive accounts: %w", err)
		}
		removed := 0
		for _, id := range candidates {
			if err := ctx.Err(); err != nil {
				return err
			}
			var vaults []pgtype.UUID
			status := ""
			err := inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
				if _, err := q.GetUserByIDForUpdate(ctx, id); errors.Is(err, pgx.ErrNoRows) {
					return nil // deleted meanwhile
				} else if err != nil {
					return fmt.Errorf("lock account: %w", err)
				}
				current, err := q.RetainedAccountStatus(ctx, db.RetainedAccountStatusParams{ID: id, RetentionDays: days})
				if errors.Is(err, pgx.ErrNoRows) {
					return nil // signed in or promoted meanwhile
				}
				if err != nil {
					return fmt.Errorf("check account: %w", err)
				}
				if vaults, err = deleteVaultsOfOwner(ctx, tx, q, s.expiry, id); err != nil {
					return err
				}
				if err := q.DeleteUser(ctx, id); err != nil {
					return fmt.Errorf("delete account: %w", err)
				}
				status = current
				return nil
			})
			if err != nil {
				return err
			}
			if status == "" {
				continue
			}
			removeBlobs(ctx, s.blobs, s.logger, vaults, pgtype.UUID{}, pgtype.UUID{})
			s.logger.DebugContext(ctx, "account deleted by retention", slog.String("userId", uuidString(id)), slog.String("status", status), slog.Int("vaults", len(vaults)))
			removed++
			if status == StatusPending {
				add(RemovedRegistrations, 1)
			} else {
				add(RemovedAccounts, 1)
			}
			add(RemovedVaults, int64(len(vaults)))
		}
		if len(candidates) < int(s.batchSize) || removed == 0 {
			return nil
		}
	}
}

// ExpireVault implements VaultExpiryService: the vault retention job's delete for one vault, the
// moment it expires. The decision is taken on the locked row with the database clock, so a job
// that runs early, late or after the expiry moved never deletes a vault that is not due.
func (s *DefaultRetentionService) ExpireVault(ctx context.Context, in VaultExpiryRun) (VaultExpiryOutputs, error) {
	result := in.Previous.clone()
	result.Name = VaultExpiryRunName(uuidString(in.VaultID))
	result.Skipped, result.Outcome = "", ""
	out := VaultExpiryOutputs{Result: result}

	// One switch for vault deletion: a paused vault retention job pauses per-vault expiry too.
	// Request-time checks keep an expired vault unreachable meanwhile; the hourly sweep removes it
	// once the job is resumed.
	paused, err := jobPaused(ctx, db.New(s.pool), JobVaultRetention)
	if err != nil {
		return out, err
	}
	if paused {
		out.Result.Skipped = SkippedPaused
		return out, nil
	}

	deleted := false
	err = inTxWith(ctx, s.pool, func(tx pgx.Tx, q *db.Queries) error {
		locked, err := q.LockVaultForExpiry(ctx, in.VaultID)
		if errors.Is(err, pgx.ErrNoRows) {
			out.Result.Outcome = ExpiryGone // deleted from the UI, with its account, or by the sweep
			return nil
		}
		if err != nil {
			return fmt.Errorf("lock vault: %w", err)
		}
		if locked.ExpiresAt.Time.After(locked.DbNow.Time) {
			out.Result.Outcome = ExpiryNotDue
			out.NotDueFor = locked.ExpiresAt.Time.Sub(locked.DbNow.Time)
			return nil
		}
		row, err := q.DeleteExpiredVault(ctx, in.VaultID)
		if err != nil {
			return fmt.Errorf("delete expired vault: %w", err)
		}
		deleted = true
		out.Result.Outcome = ExpiryDeleted
		return notifyVault(ctx, q, row.ID, row.Seq+1, EventVaultGone, pgtype.UUID{})
	})
	if err != nil {
		return out, err
	}
	if deleted {
		removeBlobs(ctx, s.blobs, s.logger, []pgtype.UUID{in.VaultID}, pgtype.UUID{}, pgtype.UUID{})
		s.logger.DebugContext(ctx, "expired vault deleted by its expiry job", slog.String("vaultId", uuidString(in.VaultID)))
		out.Result.Removed[RemovedVaults]++
	}
	return out, nil
}

// BackfillVaultExpiry gives every vault that has no expiry job one, due at its expiry (vaults
// created before per-vault jobs existed). It is idempotent and safe on several instances at once:
// River's unique key (the vault's row id) skips a vault that already has a waiting, scheduled or
// running job. A vault already past its expiry gets a job due at once.
func BackfillVaultExpiry(ctx context.Context, pool *pgxpool.Pool, client *river.Client[pgx.Tx]) (int, error) {
	const batch = 500
	after := pgtype.UUID{Valid: true}
	inserted := 0
	for {
		rows, err := db.New(pool).ListVaultExpiries(ctx, db.ListVaultExpiriesParams{After: after, BatchSize: batch})
		if err != nil {
			return inserted, fmt.Errorf("list vaults: %w", err)
		}
		if len(rows) == 0 {
			return inserted, nil
		}
		params := make([]river.InsertManyParams, 0, len(rows))
		for _, r := range rows {
			opts := vaultExpiryInsertOpts(r.ExpiresAt.Time)
			params = append(params, river.InsertManyParams{Args: VaultExpiryArgs{VaultRowID: uuidString(r.ID)}, InsertOpts: &opts})
		}
		results, err := client.InsertMany(ctx, params)
		if err != nil {
			return inserted, fmt.Errorf("plan vault expiry: %w", err)
		}
		for _, r := range results {
			if !r.UniqueSkippedAsDuplicate {
				inserted++
			}
		}
		if len(rows) < batch {
			return inserted, nil
		}
		after = rows[len(rows)-1].ID
	}
}
