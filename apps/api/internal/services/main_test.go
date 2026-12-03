package services

import (
	"os"
	"testing"

	"zara/api/internal/framework/blobs/blobtest"
	"zara/api/internal/framework/database/dbtest"
)

func TestMain(m *testing.M) {
	code := m.Run()
	dbtest.Terminate()
	blobtest.Terminate()
	os.Exit(code)
}
