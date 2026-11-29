package services

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
)

// PostgresRateLimiter counts events in rate_events.
type PostgresRateLimiter struct {
	pool *pgxpool.Pool
}

// NewPostgresRateLimiter returns a RateLimiter over pool.
func NewPostgresRateLimiter(pool *pgxpool.Pool) *PostgresRateLimiter {
	return &PostgresRateLimiter{pool: pool}
}

// Take implements RateLimiter: lock the key, count, insert when under the limit — one transaction.
func (l *PostgresRateLimiter) Take(ctx context.Context, rule RateRule, key []byte) (bool, error) {
	tx, err := l.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("rate limit: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)

	if err := q.LockRateKey(ctx, db.LockRateKeyParams{Kind: rule.Kind, KeyHash: key}); err != nil {
		return false, fmt.Errorf("rate limit lock: %w", err)
	}
	count, err := q.CountRateEvents(ctx, db.CountRateEventsParams{Kind: rule.Kind, KeyHash: key, WindowSeconds: rule.Window.Seconds()})
	if err != nil {
		return false, fmt.Errorf("rate limit count: %w", err)
	}
	if count >= int64(rule.Limit) {
		return false, nil
	}
	if err := q.InsertRateEvent(ctx, db.InsertRateEventParams{Kind: rule.Kind, KeyHash: key}); err != nil {
		return false, fmt.Errorf("rate limit insert: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("rate limit commit: %w", err)
	}
	return true, nil
}

// Exceeded implements RateLimiter.
func (l *PostgresRateLimiter) Exceeded(ctx context.Context, rule RateRule, key []byte) (bool, error) {
	count, err := db.New(l.pool).CountRateEvents(ctx, db.CountRateEventsParams{Kind: rule.Kind, KeyHash: key, WindowSeconds: rule.Window.Seconds()})
	if err != nil {
		return false, fmt.Errorf("rate limit count: %w", err)
	}
	return count >= int64(rule.Limit), nil
}

// Record implements RateLimiter.
func (l *PostgresRateLimiter) Record(ctx context.Context, rule RateRule, key []byte) error {
	if err := db.New(l.pool).InsertRateEvent(ctx, db.InsertRateEventParams{Kind: rule.Kind, KeyHash: key}); err != nil {
		return fmt.Errorf("rate limit insert: %w", err)
	}
	return nil
}
