package httpx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func lastEntry(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	var entry map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &entry))
	return entry
}

func TestLogFailure_ARealFailureIsAnError(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	LogFailure(context.Background(), logger, slog.LevelError, "share request failed", errors.New("connection refused"))

	entry := lastEntry(t, &buf)
	assert.Equal(t, "ERROR", entry["level"])
	assert.Equal(t, "share request failed", entry["msg"])
	assert.Equal(t, "connection refused", entry["error"])
	assert.NotContains(t, entry, "cancelled")
}

func TestLogFailure_AClientThatWentAwayIsDebugOnly(t *testing.T) {
	cases := map[string]func() (context.Context, error){
		"request context cancelled": func() (context.Context, error) {
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			return ctx, errors.New("timeout: context already done: context canceled")
		},
		"wrapped context.Canceled": func() (context.Context, error) {
			return context.Background(), fmt.Errorf("read vault: %w", context.Canceled)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
			ctx, err := setup()

			LogFailure(ctx, logger, slog.LevelError, "share request failed", err, slog.String("step", "read"))

			entry := lastEntry(t, &buf)
			assert.Equal(t, "DEBUG", entry["level"])
			assert.Equal(t, true, entry["cancelled"])
			assert.Equal(t, "read", entry["step"])
		})
	}
}

func TestLogFailure_ACancellationIsAbsentAtTheDefaultLevel(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelInfo}))

	LogFailure(context.Background(), logger, slog.LevelError, "vault request failed", context.Canceled)

	assert.Empty(t, buf.String())
}
