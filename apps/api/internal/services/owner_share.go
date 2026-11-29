package services

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/db"
)

// The owner side of sharing (plan sections 5 and 6.2): rotate, ack and the counters of the owner
// stream. The server never knows a password: a rotation's material comes from the owner's browser.

// Rotate implements VaultService.
func (s *DefaultVaultService) Rotate(ctx context.Context, in RotateInputs) (VaultDetail, error) {
	var out VaultDetail
	auto := false
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		locked, err := lockVault(ctx, q, in.Owner, in.ID)
		if err != nil {
			return err
		}
		if locked.PwEpoch != in.BasePwEpoch {
			return ErrRotationConflict
		}
		auto = locked.RotationPending
		verifierHash := sha256.Sum256(in.Verifier)
		row, err := q.RotateShare(ctx, db.RotateShareParams{
			ID: in.ID, ShareSalt: in.ShareSalt, VerifierHash: verifierHash[:], WrappedVkShare: in.WrappedVKShare,
			EncPassword: in.EncPassword, Actor: uuidString(in.Owner),
		})
		if err != nil {
			return fmt.Errorf("rotate: %w", err)
		}
		// Every viewer session of the old generation ends (plan section 3.2); their open streams
		// see share.rotated and go back to the gate.
		if err := q.DeleteVaultViewerSessions(ctx, in.ID); err != nil {
			return fmt.Errorf("revoke viewer sessions: %w", err)
		}
		items, err := q.ListVaultItems(ctx, in.ID)
		if err != nil {
			return fmt.Errorf("read items: %w", err)
		}
		out = detail(row, items)
		return notifyVault(ctx, q, in.ID, row.Seq, EventShareRotated, pgtype.UUID{})
	})
	if err == nil {
		s.logger.InfoContext(ctx, "share password rotated", slog.String("vaultId", uuidString(in.ID)), slog.Bool("automatic", auto))
	}
	return out, err
}

// Ack implements VaultService.
func (s *DefaultVaultService) Ack(ctx context.Context, owner, id pgtype.UUID, kind string) (VaultDetail, error) {
	var out VaultDetail
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := lockVault(ctx, q, owner, id); err != nil {
			return err
		}
		var row db.Vault
		var err error
		if kind == AckAutoRotation {
			row, err = q.AckAutoRotation(ctx, db.AckAutoRotationParams{ID: id, Actor: uuidString(owner)})
		} else {
			row, err = q.AckFailures(ctx, db.AckFailuresParams{ID: id, Actor: uuidString(owner)})
		}
		if err != nil {
			return fmt.Errorf("ack: %w", err)
		}
		items, err := q.ListVaultItems(ctx, id)
		if err != nil {
			return fmt.Errorf("read items: %w", err)
		}
		out = detail(row, items)
		if out.Viewers, err = countViewers(ctx, q, id); err != nil {
			return err
		}
		// The owner's other tabs follow (owner-only event, seq unchanged).
		return notifyVault(ctx, q, id, row.Seq, EventAttemptsChanged, pgtype.UUID{})
	})
	return out, err
}

// ShareCounters implements VaultService.
func (s *DefaultVaultService) ShareCounters(ctx context.Context, principal Principal, vaultID pgtype.UUID) (ShareCounters, int64, error) {
	q := db.New(s.pool)
	row, err := q.GetOwnerVault(ctx, db.GetOwnerVaultParams{ID: vaultID, OwnerID: principal.UserID})
	if errors.Is(err, pgx.ErrNoRows) {
		return ShareCounters{}, 0, ErrNotFound
	}
	if err != nil {
		return ShareCounters{}, 0, fmt.Errorf("read vault: %w", err)
	}
	viewers, err := countViewers(ctx, q, vaultID)
	if err != nil {
		return ShareCounters{}, 0, err
	}
	out := ShareCounters{
		Viewers: viewers, FailedTotal: row.FailedTotal, FailedAck: row.FailedAck, FailedOnEpoch: row.FailedOnEpoch,
		PwEpoch: row.PwEpoch, RotationPending: row.RotationPending,
	}
	if row.AutoRotatedAt.Valid {
		out.AutoRotatedAt = row.AutoRotatedAt.Time.UTC().Format(time.RFC3339Nano)
	}
	return out, row.Seq, nil
}

func countViewers(ctx context.Context, q *db.Queries, vaultID pgtype.UUID) (int32, error) {
	n, err := q.CountViewerStreams(ctx, db.CountViewerStreamsParams{VaultID: vaultID, FreshSeconds: ViewerStreamFreshness.Seconds()})
	if err != nil {
		return 0, fmt.Errorf("count viewers: %w", err)
	}
	return n, nil
}

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
