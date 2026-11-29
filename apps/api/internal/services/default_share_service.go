package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/security"
)

const viewerTokenBytes = 32

// DefaultShareService implements ShareService over PostgreSQL. Every counter, identifier, session
// and open stream is a row; attempt windows use the injected ShareClock.
type DefaultShareService struct {
	pool    *pgxpool.Pool
	limiter RateLimiter
	hasher  *security.KeyedHasher
	clock   ShareClock
	logger  *slog.Logger
}

// NewShareService returns the viewer side of sharing.
func NewShareService(pool *pgxpool.Pool, limiter RateLimiter, hasher *security.KeyedHasher, clock ShareClock, logger *slog.Logger) *DefaultShareService {
	return &DefaultShareService{pool: pool, limiter: limiter, hasher: hasher, clock: clock, logger: logger}
}

// attemptState applies plan section 6.2 to a viewer's failures inside the window (oldest first).
func attemptState(failures []time.Time, now time.Time) AttemptState {
	now = now.UTC()
	state := AttemptState{AttemptsLeft: max(0, MaxViewerFailures-len(failures)), Now: now}
	if len(failures) >= MaxViewerFailures {
		until := failures[len(failures)-MaxViewerFailures].Add(ViewerFailureWindow)
		state.LockedUntil = &until
		return state
	}
	if len(failures) > 0 {
		if retry := failures[len(failures)-1].Add(ViewerRetryWait); retry.After(now) {
			state.RetryAt = &retry
		}
	}
	return state
}

func (s *DefaultShareService) failures(ctx context.Context, q *db.Queries, vaultID, viewerID pgtype.UUID, now time.Time) ([]time.Time, error) {
	rows, err := q.ListViewerFailures(ctx, db.ListViewerFailuresParams{
		VaultID: vaultID, ViewerID: viewerID, Since: pgtype.Timestamptz{Time: now.Add(-ViewerFailureWindow), Valid: true},
	})
	if err != nil {
		return nil, fmt.Errorf("read attempts: %w", err)
	}
	out := make([]time.Time, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Time.UTC())
	}
	return out, nil
}

func (s *DefaultShareService) clientKey(address string) []byte {
	return s.hasher.Hash(security.PurposeClientAddress, []byte(address))
}

// admit applies the per-address limits shared by hello and unlock.
func (s *DefaultShareService) admit(ctx context.Context, rule RateRule, address string) error {
	key := s.clientKey(address)
	missed, err := s.limiter.Exceeded(ctx, ShareMissRule, key)
	if err != nil {
		return err
	}
	if missed {
		return ErrRateLimited
	}
	allowed, err := s.limiter.Take(ctx, rule, key)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrRateLimited
	}
	return nil
}

func (s *DefaultShareService) miss(ctx context.Context, address string) error {
	return s.limiter.Record(ctx, ShareMissRule, s.clientKey(address))
}

// Hello implements ShareService.
func (s *DefaultShareService) Hello(ctx context.Context, in HelloInputs) (HelloOutputs, error) {
	if err := s.admit(ctx, ShareHelloRule, in.ClientAddress); err != nil {
		return HelloOutputs{}, err
	}
	out := HelloOutputs{ViewerID: in.ViewerID}
	q := db.New(s.pool)
	known := false
	if in.ViewerID.Valid {
		present, err := q.ViewerExists(ctx, in.ViewerID)
		if err != nil {
			return HelloOutputs{}, fmt.Errorf("read viewer: %w", err)
		}
		known = present
	}
	if !known {
		allowed, err := s.limiter.Take(ctx, ViewerIssueRule, s.clientKey(in.ClientAddress))
		if err != nil {
			return HelloOutputs{}, err
		}
		if !allowed {
			return HelloOutputs{}, ErrRateLimited
		}
		id, err := newUUID()
		if err != nil {
			return HelloOutputs{}, err
		}
		if err := q.InsertViewer(ctx, id); err != nil {
			return HelloOutputs{}, fmt.Errorf("insert viewer: %w", err)
		}
		out.ViewerID, out.Issued = id, true
	}

	vault, err := q.GetShareVault(ctx, in.Tag)
	if errors.Is(err, pgx.ErrNoRows) {
		return out, s.miss(ctx, in.ClientAddress)
	}
	if err != nil {
		return HelloOutputs{}, fmt.Errorf("read vault: %w", err)
	}
	now, err := s.clock.Now(ctx, q)
	if err != nil {
		return HelloOutputs{}, err
	}
	failures, err := s.failures(ctx, q, vault.ID, out.ViewerID, now)
	if err != nil {
		return HelloOutputs{}, err
	}
	out.Found, out.ShareSalt, out.PwEpoch, out.Paused = true, vault.ShareSalt, vault.PwEpoch, vault.RotationPending
	out.State = attemptState(failures, now)
	return out, nil
}

// Unlock implements ShareService.
func (s *DefaultShareService) Unlock(ctx context.Context, in UnlockInputs) (UnlockOutputs, error) {
	if err := s.admit(ctx, ShareUnlockRule, in.ClientAddress); err != nil {
		return UnlockOutputs{}, err
	}
	if !in.ViewerID.Valid {
		return UnlockOutputs{}, ErrViewerRequired
	}
	if present, err := db.New(s.pool).ViewerExists(ctx, in.ViewerID); err != nil {
		return UnlockOutputs{}, fmt.Errorf("read viewer: %w", err)
	} else if !present {
		return UnlockOutputs{}, ErrViewerRequired
	}

	var out UnlockOutputs
	var failure *AttemptError
	missed := false
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		vault, err := q.LockShareVault(ctx, in.Tag)
		if errors.Is(err, pgx.ErrNoRows) {
			missed = true
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("lock vault: %w", err)
		}
		if vault.RotationPending {
			return ErrSharePaused
		}
		now, err := s.clock.Now(ctx, q)
		if err != nil {
			return err
		}
		failures, err := s.failures(ctx, q, vault.ID, in.ViewerID, now)
		if err != nil {
			return err
		}
		state := attemptState(failures, now)
		if state.LockedUntil != nil {
			return &AttemptError{Kind: AttemptLocked, State: state}
		}
		if state.RetryAt != nil {
			return &AttemptError{Kind: AttemptWait, State: state}
		}

		// Wrong password, wrong epoch and malformed verifier are one answer; constant-time compare.
		digest := sha256.Sum256(in.Verifier)
		match := subtle.ConstantTimeCompare(digest[:], vault.VerifierHash) &
			subtle.ConstantTimeEq(in.PwEpoch, vault.PwEpoch) &
			subtle.ConstantTimeEq(int32(len(in.Verifier)), 32)
		attemptID, err := newUUID()
		if err != nil {
			return err
		}
		if err := q.InsertViewerAttempt(ctx, db.InsertViewerAttemptParams{
			ID: attemptID, VaultID: vault.ID, ViewerID: in.ViewerID, PwEpoch: vault.PwEpoch,
			Succeeded: match == 1, AttemptedAt: pgtype.Timestamptz{Time: now, Valid: true},
		}); err != nil {
			return fmt.Errorf("record attempt: %w", err)
		}
		if match != 1 {
			counted, err := q.RecordShareFailure(ctx, db.RecordShareFailureParams{ID: vault.ID, RotateAt: AutoRotateFailures})
			if err != nil {
				return fmt.Errorf("count failure: %w", err)
			}
			if err := notifyVault(ctx, q, vault.ID, counted.Seq, EventAttemptsChanged, pgtype.UUID{}); err != nil {
				return err
			}
			if counted.RotationPending {
				// Plan 6.2: stop accepting attempts, revoke viewer sessions, tell the owner stream.
				if err := q.DeleteVaultViewerSessions(ctx, vault.ID); err != nil {
					return fmt.Errorf("revoke viewer sessions: %w", err)
				}
				if err := notifyVault(ctx, q, vault.ID, counted.Seq, EventRotationRequired, pgtype.UUID{}); err != nil {
					return err
				}
				s.logger.InfoContext(ctx, "share rotation required", slog.String("vaultId", uuidString(vault.ID)))
			}
			failure = &AttemptError{Kind: AttemptWrong, State: attemptState(append(failures, now), now)}
			return nil
		}

		raw := make([]byte, viewerTokenBytes)
		if _, err := rand.Read(raw); err != nil {
			return fmt.Errorf("viewer token: %w", err)
		}
		token := base64.RawURLEncoding.EncodeToString(raw)
		sessionID, err := newUUID()
		if err != nil {
			return err
		}
		if err := q.InsertViewerSession(ctx, db.InsertViewerSessionParams{
			ID: sessionID, VaultID: vault.ID, ViewerID: in.ViewerID, PwEpoch: vault.PwEpoch,
			TokenHash: s.tokenHash(token), ExpiresAt: vault.MaxExpiresAt,
		}); err != nil {
			return fmt.Errorf("insert viewer session: %w", err)
		}
		out = UnlockOutputs{
			Token: token, ExpiresAt: vault.MaxExpiresAt.Time, WrappedVKShare: vault.WrappedVkShare,
			ShareSalt: vault.ShareSalt, PwEpoch: vault.PwEpoch,
		}
		return nil
	})
	if missed {
		if merr := s.miss(ctx, in.ClientAddress); merr != nil {
			return UnlockOutputs{}, merr
		}
	}
	if err != nil {
		return UnlockOutputs{}, err
	}
	if failure != nil {
		return UnlockOutputs{}, failure
	}
	return out, nil
}

func (s *DefaultShareService) tokenHash(token string) []byte {
	return s.hasher.Hash(security.PurposeViewerSession, []byte(token))
}

// ResolveSession implements ShareService.
func (s *DefaultShareService) ResolveSession(ctx context.Context, tag []byte, token string) (ViewerSession, error) {
	q := db.New(s.pool)
	if token != "" && len(token) <= 128 {
		row, err := q.GetViewerSession(ctx, db.GetViewerSessionParams{TokenHash: s.tokenHash(token), Tag: tag})
		if err == nil {
			return ViewerSession{SessionID: row.SessionID, ViewerID: row.ViewerID, VaultID: row.VaultID}, nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return ViewerSession{}, fmt.Errorf("read viewer session: %w", err)
		}
	}
	if _, err := q.GetShareVault(ctx, tag); errors.Is(err, pgx.ErrNoRows) {
		return ViewerSession{}, ErrNotFound
	} else if err != nil {
		return ViewerSession{}, fmt.Errorf("read vault: %w", err)
	}
	return ViewerSession{}, ErrUnauthenticated
}

// Read implements ShareService.
func (s *DefaultShareService) Read(ctx context.Context, session ViewerSession) (SharedVault, error) {
	var out SharedVault
	err := inTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.ShareStreamState(ctx, session.SessionID); errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthenticated
		} else if err != nil {
			return fmt.Errorf("check session: %w", err)
		}
		vault, err := q.GetVaultByID(ctx, session.VaultID)
		if err != nil {
			return fmt.Errorf("read vault: %w", err)
		}
		items, err := q.ListVaultItems(ctx, session.VaultID)
		if err != nil {
			return fmt.Errorf("read items: %w", err)
		}
		out = SharedVault{EncName: vault.EncName, ExpiresAt: vault.ExpiresAt.Time, Seq: vault.Seq, PwEpoch: vault.PwEpoch, Items: make([]VaultItem, 0, len(items))}
		for _, item := range items {
			out.Items = append(out.Items, toItem(item))
		}
		return nil
	})
	return out, err
}

// ReadItem implements ShareService.
func (s *DefaultShareService) ReadItem(ctx context.Context, session ViewerSession, itemID pgtype.UUID) (VaultItem, error) {
	q := db.New(s.pool)
	if _, err := q.ShareStreamState(ctx, session.SessionID); errors.Is(err, pgx.ErrNoRows) {
		return VaultItem{}, ErrUnauthenticated
	} else if err != nil {
		return VaultItem{}, fmt.Errorf("check session: %w", err)
	}
	item, err := q.GetVaultItem(ctx, db.GetVaultItemParams{ID: itemID, VaultID: session.VaultID})
	if errors.Is(err, pgx.ErrNoRows) {
		return VaultItem{}, ErrNotFound
	}
	if err != nil {
		return VaultItem{}, fmt.Errorf("read item: %w", err)
	}
	return toItem(item), nil
}

// StreamState implements ShareService.
func (s *DefaultShareService) StreamState(ctx context.Context, session ViewerSession) (int64, error) {
	seq, err := db.New(s.pool).ShareStreamState(ctx, session.SessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("stream state: %w", err)
	}
	return seq, nil
}

// VaultLive implements ShareService.
func (s *DefaultShareService) VaultLive(ctx context.Context, vaultID pgtype.UUID) (bool, error) {
	_, err := db.New(s.pool).GetVaultByID(ctx, vaultID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read vault: %w", err)
	}
	return true, nil
}

// OpenStream implements ShareService.
func (s *DefaultShareService) OpenStream(ctx context.Context, session ViewerSession) (pgtype.UUID, error) {
	id, err := newUUID()
	if err != nil {
		return pgtype.UUID{}, err
	}
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		if err := q.InsertViewerStream(ctx, db.InsertViewerStreamParams{ID: id, VaultID: session.VaultID, SessionID: session.SessionID}); err != nil {
			return fmt.Errorf("open viewer stream: %w", err)
		}
		return s.notifyViewers(ctx, q, session.VaultID)
	})
	return id, err
}

// TouchStream implements ShareService.
func (s *DefaultShareService) TouchStream(ctx context.Context, streamID pgtype.UUID) error {
	if err := db.New(s.pool).TouchViewerStream(ctx, streamID); err != nil {
		return fmt.Errorf("touch viewer stream: %w", err)
	}
	return nil
}

// CloseStream implements ShareService.
func (s *DefaultShareService) CloseStream(ctx context.Context, session ViewerSession, streamID pgtype.UUID) error {
	return inTx(ctx, s.pool, func(q *db.Queries) error {
		if err := q.DeleteViewerStream(ctx, streamID); err != nil {
			return fmt.Errorf("close viewer stream: %w", err)
		}
		return s.notifyViewers(ctx, q, session.VaultID)
	})
}

func (s *DefaultShareService) notifyViewers(ctx context.Context, q *db.Queries, vaultID pgtype.UUID) error {
	seq, err := q.VaultSeq(ctx, vaultID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read seq: %w", err)
	}
	return notifyVault(ctx, q, vaultID, seq, EventViewersChanged, pgtype.UUID{})
}
