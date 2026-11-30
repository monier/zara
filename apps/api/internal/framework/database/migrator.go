package database

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	goosedb "github.com/pressly/goose/v3/database"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
)

// Migrator creates the schema, applies the committed goose migrations, then the River job tables.
// Every step is idempotent, and the whole sequence runs under a session-level PostgreSQL advisory
// lock keyed on the schema, so several instances starting together migrate one after the other
// instead of racing (two concurrent `CREATE SCHEMA IF NOT EXISTS` can still collide on the
// catalog's unique index; the lock makes the first step race-free too).
type Migrator struct {
	pool   *pgxpool.Pool
	schema string
	fsys   fs.FS
	logger *slog.Logger
	done   atomic.Bool
	once   sync.Once
	ready  chan struct{}
}

// NewMigrator returns a migrator applying the migrations in fsys to schema.
func NewMigrator(pool *pgxpool.Pool, schema string, fsys fs.FS, logger *slog.Logger) *Migrator {
	return &Migrator{pool: pool, schema: schema, fsys: fsys, logger: logger, ready: make(chan struct{})}
}

// Done is closed once this instance has applied every migration.
func (m *Migrator) Done() <-chan struct{} { return m.ready }

// Ready reports whether this instance has applied every migration (services.ReadinessGate).
func (m *Migrator) Ready() bool { return m.done.Load() }

// migrationLockSQL takes the advisory lock of a schema's migrations: hashtextextended over a fixed
// prefix and the schema name, so instances of one schema exclude each other and instances of
// different schemas (the e2e stack runs several on one database) do not wait for one another.
const migrationLockSQL = "SELECT pg_advisory_lock(hashtextextended('zara/migrate/' || $1, 0))"
const migrationUnlockSQL = "SELECT pg_advisory_unlock(hashtextextended('zara/migrate/' || $1, 0))"

// Up applies every pending migration, holding the schema's migration lock throughout.
func (m *Migrator) Up(ctx context.Context) error {
	unlock, err := m.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if err := m.up(ctx); err != nil {
		return err
	}
	m.done.Store(true)
	m.once.Do(func() { close(m.ready) })
	return nil
}

// lock takes the schema's migration lock on a connection held until unlock. The lock is
// session-level: if this process dies while holding it, PostgreSQL releases it with the session.
func (m *Migrator) lock(ctx context.Context) (func(), error) {
	conn, err := m.pool.Acquire(ctx)
	if err != nil {
		return nil, fmt.Errorf("acquire migration connection: %w", err)
	}
	if _, err := conn.Exec(ctx, migrationLockSQL, m.schema); err != nil {
		conn.Release()
		return nil, fmt.Errorf("take migration lock: %w", err)
	}
	return func() {
		// A fresh context: the caller's may be cancelled (shutdown), and the lock must still go.
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := conn.Exec(unlockCtx, migrationUnlockSQL, m.schema); err != nil {
			// The session ends with the connection, which releases the lock anyway.
			_ = conn.Conn().Close(unlockCtx)
		}
		conn.Release()
	}, nil
}

func (m *Migrator) up(ctx context.Context) error {
	quoted := pgx.Identifier{m.schema}.Sanitize()
	if _, err := m.pool.Exec(ctx, "CREATE SCHEMA IF NOT EXISTS "+quoted); err != nil {
		return fmt.Errorf("create schema: %w", err)
	}

	db := stdlib.OpenDBFromPool(m.pool)
	defer func() { _ = db.Close() }()
	provider, err := m.provider(db)
	if err != nil {
		return err
	}
	results, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	for _, result := range results {
		m.logger.InfoContext(ctx, "migration applied", slog.String("source", result.Source.Path))
	}

	migrator, err := rivermigrate.New(riverpgxv5.New(m.pool), &rivermigrate.Config{Schema: m.schema})
	if err != nil {
		return fmt.Errorf("job migrator: %w", err)
	}
	if _, err := migrator.Migrate(ctx, rivermigrate.DirectionUp, nil); err != nil {
		return fmt.Errorf("apply job migrations: %w", err)
	}
	return nil
}

// Reset drops the schema and everything in it, then applies the committed migrations again, under
// the same lock as Up. Development only: it is reachable through `make db-reset`, never through the
// HTTP surface.
func (m *Migrator) Reset(ctx context.Context) error {
	unlock, err := m.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	quoted := pgx.Identifier{m.schema}.Sanitize()
	if _, err := m.pool.Exec(ctx, "DROP SCHEMA IF EXISTS "+quoted+" CASCADE"); err != nil {
		return fmt.Errorf("drop schema: %w", err)
	}
	if err := m.up(ctx); err != nil {
		return err
	}
	m.done.Store(true)
	m.once.Do(func() { close(m.ready) })
	return nil
}

// UpUntilDone retries Up until it succeeds or ctx ends, so the host stays up while PostgreSQL is
// not yet reachable (readiness reports not-ready meanwhile).
func (m *Migrator) UpUntilDone(ctx context.Context) {
	delay := time.Second
	for {
		err := m.Up(ctx)
		if err == nil {
			m.logger.InfoContext(ctx, "database ready", slog.String("schema", m.schema))
			return
		}
		m.logger.WarnContext(ctx, "database not ready, retrying", slog.String("error", err.Error()), slog.Duration("retryIn", delay))
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
		delay = min(delay*2, 15*time.Second)
	}
}

func (m *Migrator) provider(db *sql.DB) (*goose.Provider, error) {
	// The version table is schema-qualified so goose tracks versions in one place whatever the
	// connection's search_path (see apps/api/AGENTS.md).
	store, err := goosedb.NewStore(goosedb.DialectPostgres, m.schema+".goose_db_version")
	if err != nil {
		return nil, fmt.Errorf("migration store: %w", err)
	}
	provider, err := goose.NewProvider(goose.DialectCustom, db, m.fsys,
		goose.WithStore(store),
		goose.WithDisableGlobalRegistry(true),
	)
	if err != nil {
		return nil, fmt.Errorf("migration provider: %w", err)
	}
	return provider, nil
}
