package services

import (
	"os"
	"testing"

	"zara/api/internal/framework/database/dbtest"
)

func TestMain(m *testing.M) {
	code := m.Run()
	dbtest.Terminate()
	os.Exit(code)
}
