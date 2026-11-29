// Package dbtest gives tests a real PostgreSQL (testcontainers-go, Docker or Podman): one container
// per test binary, one freshly migrated schema per test, so tests stay independent and parallel.
// Test support only — never imported by production code.
package dbtest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"zara/api/internal/framework/database"
	"zara/api/migrations"
)

// Image is the PostgreSQL image of the Compose stacks (infra/local/docker-compose.yaml).
const Image = "docker.io/library/postgres:18-alpine"

var (
	once      sync.Once
	container *postgres.PostgresContainer
	url       string
	startErr  error
)

func start() {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	container, startErr = postgres.Run(ctx, Image,
		postgres.WithDatabase("zara_test"),
		postgres.WithUsername("zara"),
		postgres.WithPassword("test-only"),
		postgres.BasicWaitStrategies(),
	)
	if startErr != nil {
		return
	}
	url, startErr = container.ConnectionString(ctx, "sslmode=disable")
}

// URL returns the connection URL of the shared test database, starting it on first use.
func URL(t testing.TB) string {
	t.Helper()
	once.Do(start)
	require.NoError(t, startErr, "start PostgreSQL with testcontainers (is Docker or a Podman machine running?)")
	return url
}

// Schema is a migrated schema of the shared test database.
type Schema struct {
	Name string
	Pool *pgxpool.Pool
	URL  string
}

// NewSchema creates a schema with a random name, applies every migration to it and returns a pool
// whose search_path points at it. The pool is closed when the test ends.
func NewSchema(t testing.TB) Schema {
	t.Helper()
	dbURL := URL(t)
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	name := "t_" + hex.EncodeToString(suffix)

	ctx := context.Background()
	pool, err := database.NewPool(ctx, dbURL, name)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	migrator := database.NewMigrator(pool, name, migrations.FS, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	require.NoError(t, migrator.Up(ctx))
	return Schema{Name: name, Pool: pool, URL: dbURL}
}

// Terminate stops the shared container; call it from TestMain after the tests ran.
func Terminate() {
	if container != nil {
		_ = container.Terminate(context.Background())
	}
}

// Reapply runs the migrations again on schema (to prove they are idempotent).
func Reapply(schema Schema) error {
	migrator := database.NewMigrator(schema.Pool, schema.Name, migrations.FS, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	return migrator.Up(context.Background())
}
