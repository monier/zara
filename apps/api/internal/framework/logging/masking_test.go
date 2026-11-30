package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApplyMask_The40_60RuleAndFullRedaction(t *testing.T) {
	cases := []struct {
		value string
		kind  maskKind
		want  string
	}{
		{"jane.doe@example.com", maskEmailKind, "jane***@***"},
		{"john@example.com", maskEmailKind, "jo***@***"},
		{"longlocalpart@example.com", maskEmailKind, "longlo***@***"},
		{"a@example.test", maskEmailKind, "a***@***"},
		{"not-an-email", maskEmailKind, "not-a*******"}, // malformed: the conservative name rule
		{"Firstname", maskNameKind, "Firs*****"},
		{"", maskEmailKind, ""},
		{"correct horse battery", maskSecretKind, "***"},
		{"", maskSecretKind, "***"}, // never reveals whether a secret was present
	}
	for _, c := range cases {
		assert.Equal(t, c.want, applyMask(c.value, c.kind), "%q", c.value)
	}
}

func capture(level slog.Level) (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return New(&buf, level, "test"), &buf
}

func entries(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var entry map[string]any
		require.NoError(t, json.Unmarshal([]byte(line), &entry))
		out = append(out, entry)
	}
	return out
}

// Every zero-knowledge value and credential is redacted whatever the case of its name, and the
// email keeps 40% of its local part — whether logged on the entry, bound ahead with With, or
// nested in a group.
func TestLogger_MasksCanonicalNamesEverywhere(t *testing.T) {
	logger, buf := capture(slog.LevelDebug)
	// nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret -- a fixed test value, not a credential of any system
	secret := "c2VjcmV0LXZhbHVlLW5ldmVyLWluLWxvZ3M"
	bound := logger.With(slog.String("authKey", secret), slog.Group("context", slog.String("clientSecret", secret)))

	bound.Info("step",
		slog.String("tag", secret),
		slog.String("Verifier", secret),
		slog.String("PASSWORD", secret),
		slog.String("passphrase", secret),
		slog.String("currentAuthKey", secret),
		slog.String("wrappedAccountKey", secret),
		slog.String("email", "jane.doe@example.com"),
		slog.Group("request", slog.String("state", secret), slog.String("code", secret)),
		slog.String("vaultId", "8f3c2a5e-0000-4000-8000-000000000001"),
	)

	out := buf.String()
	assert.NotContains(t, out, secret)
	assert.NotContains(t, out, "jane.doe@example.com")
	entry := entries(t, buf)[0]
	assert.Equal(t, "***", entry["authKey"])
	assert.Equal(t, "***", entry["tag"])
	assert.Equal(t, "***", entry["Verifier"])
	assert.Equal(t, "***", entry["PASSWORD"])
	assert.Equal(t, "jane***@***", entry["email"])
	assert.Equal(t, map[string]any{"clientSecret": "***"}, entry["context"])
	assert.Equal(t, map[string]any{"state": "***", "code": "***"}, entry["request"])
	// The server's vault row id is not a secret and stays readable for investigation.
	assert.Equal(t, "8f3c2a5e-0000-4000-8000-000000000001", entry["vaultId"])
}

// Masking is name-keyed, not content-based: a value logged under a name that is not in the
// configuration is emitted as it is. This test pins that failure mode so nobody assumes otherwise;
// call sites must use the canonical names.
func TestLogger_ANonCanonicalNameIsNotMasked(t *testing.T) {
	logger, buf := capture(slog.LevelInfo)

	logger.Info("step", slog.String("userEmail", "jane.doe@example.com"), slog.String("shareSecretValue", "abc"))

	entry := entries(t, buf)[0]
	assert.Equal(t, "jane.doe@example.com", entry["userEmail"])
	assert.Equal(t, "abc", entry["shareSecretValue"])
}

// A lazily computed value is resolved before masking, so it cannot bypass it.
type lazySecret struct{}

func (lazySecret) LogValue() slog.Value { return slog.StringValue("lazy-secret-value") }

func TestLogger_ResolvesLogValuersBeforeMasking(t *testing.T) {
	logger, buf := capture(slog.LevelInfo)

	logger.Info("step", slog.Any("verifier", lazySecret{}))

	assert.NotContains(t, buf.String(), "lazy-secret-value")
}

func TestLogger_HonoursTheLevel(t *testing.T) {
	logger, buf := capture(slog.LevelWarn)

	logger.Info("hidden")
	logger.Warn("shown")

	got := entries(t, buf)
	require.Len(t, got, 1)
	assert.Equal(t, "shown", got[0]["msg"])
	assert.Equal(t, "zara-api", got[0]["app"])
}
