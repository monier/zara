// Package jobs wires River, the PostgreSQL-backed job library.
package jobs

import (
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// Client is the River client type the services receive to enqueue jobs.
type Client = river.Client[pgx.Tx]

// NewClient returns an insert-only River client over pool: no worker is registered yet, so it
// enqueues but does not run jobs. Jobs are durable in PostgreSQL (schema), never in memory.
func NewClient(pool *pgxpool.Pool, schema string, logger *slog.Logger) (*Client, error) {
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Schema: schema,
		Logger: logger.With(slog.String("component", "jobs")),
	})
	if err != nil {
		return nil, fmt.Errorf("job client: %w", err)
	}
	return client, nil
}
