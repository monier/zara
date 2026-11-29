package services

import (
	"context"
	"fmt"
	"sync"
	"time"

	"zara/api/internal/db"
)

// ShareClock is the clock of the share-password rules (plan section 6.2): the 30-second wait and
// the rolling 24-hour window. It is read inside the attempt's transaction, so every instance uses
// the same time. Production uses the database clock; tests inject a clock they move by hand.
type ShareClock interface {
	Now(ctx context.Context, q *db.Queries) (time.Time, error)
}

// DatabaseClock is the production share clock: PostgreSQL's now().
type DatabaseClock struct{}

// Now implements ShareClock.
func (DatabaseClock) Now(ctx context.Context, q *db.Queries) (time.Time, error) {
	now, err := q.DatabaseNow(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("clock: %w", err)
	}
	return now.Time, nil
}

// TestOffsetClock is the e2e-only share clock: the database clock moved forward by the offset the
// e2e suite stores (settings key test.clockOffsetSeconds), so the suite can skip the 30-second
// wait and the 24-hour lock without sleeping. It is wired only when ZARA_E2E_TEST_CLOCK is set
// (config.Config.TestClock); the production image never sets it.
type TestOffsetClock struct{}

// Now implements ShareClock.
func (TestOffsetClock) Now(ctx context.Context, q *db.Queries) (time.Time, error) {
	now, err := q.TestClockNow(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("test clock: %w", err)
	}
	return now.Time, nil
}

// ManualClock is a ShareClock for Go tests: it stands still until Set or Advance moves it.
type ManualClock struct {
	mu  sync.Mutex
	now time.Time
}

// NewManualClock returns a clock showing start.
func NewManualClock(start time.Time) *ManualClock { return &ManualClock{now: start} }

// Now implements ShareClock.
func (c *ManualClock) Now(context.Context, *db.Queries) (time.Time, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now, nil
}

// Set shows t from now on.
func (c *ManualClock) Set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = t
}

// Advance moves the clock forward by d.
func (c *ManualClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
