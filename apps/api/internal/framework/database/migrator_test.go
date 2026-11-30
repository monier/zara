package database_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"log/slog"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/database"
	"zara/api/internal/framework/database/dbtest"
	"zara/api/migrations"
)

func TestMain(m *testing.M) {
	code := m.Run()
	dbtest.Terminate()
	os.Exit(code)
}

func freshSchemaName() string {
	suffix := make([]byte, 6)
	_, _ = rand.Read(suffix)
	return "m_" + hex.EncodeToString(suffix)
}

func quietLogger() *slog.Logger { return slog.New(slog.NewJSONHandler(io.Discard, nil)) }

// Several instances starting at once on an empty database: every one of them migrates on its first
// attempt — the schema creation included — and the migrations are applied exactly once.
func TestMigrator_InstancesStartingTogetherNeverRace(t *testing.T) {
	url := dbtest.URL(t)
	schema := freshSchemaName()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	const instances = 6
	errs := make([]error, instances)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range instances {
		pool, err := database.NewPool(ctx, url, schema)
		require.NoError(t, err)
		t.Cleanup(pool.Close)
		migrator := database.NewMigrator(pool, schema, migrations.FS, quietLogger())
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = migrator.Up(ctx)
			if errs[i] == nil {
				assert.True(t, migrator.Ready())
			}
		}()
	}
	close(start)
	wg.Wait()
	for i, err := range errs {
		assert.NoError(t, err, "instance %d", i)
	}

	pool, err := database.NewPool(ctx, url, schema)
	require.NoError(t, err)
	defer pool.Close()
	var applied, distinct int
	require.NoError(t, pool.QueryRow(ctx,
		"SELECT count(*), count(DISTINCT version_id) FROM goose_db_version WHERE version_id > 0").Scan(&applied, &distinct))
	assert.Positive(t, applied)
	assert.Equal(t, distinct, applied, "every migration is recorded once")
}

// While another session holds the schema's migration lock, an instance waits instead of migrating
// alongside it, and proceeds as soon as the lock is released. Another schema is not held up.
func TestMigrator_WaitsForTheSchemasLockOnly(t *testing.T) {
	url := dbtest.URL(t)
	schema := freshSchemaName()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	holderPool, err := database.NewPool(ctx, url, "public")
	require.NoError(t, err)
	defer holderPool.Close()
	holder, err := holderPool.Acquire(ctx)
	require.NoError(t, err)
	defer holder.Release()
	_, err = holder.Exec(ctx, "SELECT pg_advisory_lock(hashtextextended('zara/migrate/' || $1, 0))", schema)
	require.NoError(t, err)

	pool, err := database.NewPool(ctx, url, schema)
	require.NoError(t, err)
	defer pool.Close()
	migrator := database.NewMigrator(pool, schema, migrations.FS, quietLogger())
	done := make(chan error, 1)
	go func() { done <- migrator.Up(ctx) }()

	other := dbtest.NewSchema(t) // another schema migrates while this one is held
	assert.NotEmpty(t, other.Name)

	select {
	case err := <-done:
		t.Fatalf("migrated while the lock was held (err=%v)", err)
	case <-time.After(500 * time.Millisecond):
	}
	assert.False(t, migrator.Ready())

	_, err = holder.Exec(ctx, "SELECT pg_advisory_unlock(hashtextextended('zara/migrate/' || $1, 0))", schema)
	require.NoError(t, err)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(time.Minute):
		t.Fatal("did not migrate after the lock was released")
	}
	assert.True(t, migrator.Ready())
}
