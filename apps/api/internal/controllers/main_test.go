package controllers

import (
	"os"
	"testing"

	"zara/api/internal/framework/blobs/blobtest"
	"zara/api/internal/framework/database/dbtest"
)

// TestMain stops the PostgreSQL container the real-database job tests started (if any).
func TestMain(m *testing.M) {
	code := m.Run()
	dbtest.Terminate()
	blobtest.Terminate()
	os.Exit(code)
}
