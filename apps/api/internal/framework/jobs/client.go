// Package jobs wires River, the PostgreSQL-backed job library.
package jobs

import (
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
)

// Client is the River client type the services receive to enqueue and read jobs.
type Client = river.Client[pgx.Tx]

// Options are the jobs a client works. With no workers the client only inserts and reads.
type Options struct {
	Workers      *river.Workers
	PeriodicJobs []*river.PeriodicJob
	// Queues maps each queue to its number of concurrent workers.
	Queues map[string]int
	// JobTimeout stops a run that takes longer; RescueAfter (> JobTimeout) hands a run left
	// running by an instance that died to another instance.
	JobTimeout  time.Duration
	RescueAfter time.Duration
	// FetchPollInterval is how often idle workers look for runs (River's default when zero).
	FetchPollInterval time.Duration
}

// History retention: finished runs stay readable in the administration this long.
const (
	CompletedRunRetention = 7 * 24 * time.Hour
	FailedRunRetention    = 30 * 24 * time.Hour
)

// NewClient returns a River client over pool. Jobs, schedules' runs, leadership and history are
// rows in schema — never process memory — so any instance can stop and another carries on. When
// several instances run, River elects one leader that alone inserts periodic runs.
func NewClient(pool *pgxpool.Pool, schema string, logger *slog.Logger, opts Options) (*Client, error) {
	config := &river.Config{
		Schema:                      schema,
		Logger:                      logger.With(slog.String("component", "jobs")),
		CompletedJobRetentionPeriod: CompletedRunRetention,
		CancelledJobRetentionPeriod: FailedRunRetention,
		DiscardedJobRetentionPeriod: FailedRunRetention,
	}
	if opts.Workers != nil {
		config.Workers = opts.Workers
		config.PeriodicJobs = opts.PeriodicJobs
		config.Queues = make(map[string]river.QueueConfig, len(opts.Queues))
		for name, workers := range opts.Queues {
			config.Queues[name] = river.QueueConfig{MaxWorkers: workers}
		}
		config.JobTimeout = opts.JobTimeout
		config.RescueStuckJobsAfter = opts.RescueAfter
		config.FetchPollInterval = opts.FetchPollInterval
	}
	client, err := river.NewClient(riverpgxv5.New(pool), config)
	if err != nil {
		return nil, fmt.Errorf("job client: %w", err)
	}
	return client, nil
}
