package config

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const validSecret = "0123456789abcdef0123456789abcdef0123456789ab"

func lookupFrom(values map[string]string) LookupFunc {
	return func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
}

func validEnv() map[string]string {
	return map[string]string{
		"APP_SECRET":   validSecret,
		"DATABASE_URL": "postgres://zara:pw@postgres:5432/zara?sslmode=disable",
	}
}

func TestLoad_AppliesDefaults(t *testing.T) {
	cfg, err := Load(context.Background(), lookupFrom(validEnv()))

	require.NoError(t, err)
	assert.Equal(t, 8080, cfg.Port)
	assert.Equal(t, "zara", cfg.DBSchema)
	assert.Equal(t, slog.LevelInfo, cfg.LogLevel)
	assert.Equal(t, "/app/web", cfg.WebDir)
	assert.Equal(t, validSecret, cfg.AppSecret)
}

func TestLoad_RefusesToStartWithoutAppSecret(t *testing.T) {
	for name, value := range map[string]*string{"absent": nil, "empty": ptr(""), "blank": ptr("   ")} {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			delete(env, "APP_SECRET")
			if value != nil {
				env["APP_SECRET"] = *value
			}

			_, err := Load(context.Background(), lookupFrom(env))

			require.ErrorIs(t, err, ErrInvalidConfig)
			require.ErrorIs(t, err, ErrSecretMissing)
			assert.Contains(t, err.Error(), "APP_SECRET")
		})
	}
}

func TestLoad_RefusesAShortAppSecret(t *testing.T) {
	env := validEnv()
	env["APP_SECRET"] = strings.Repeat("x", MinAppSecretLength-1)

	_, err := Load(context.Background(), lookupFrom(env))

	require.ErrorIs(t, err, ErrInvalidConfig)
	assert.Contains(t, err.Error(), "at least")
}

func TestLoad_RefusesToStartWithoutDatabaseURL(t *testing.T) {
	env := validEnv()
	delete(env, "DATABASE_URL")

	_, err := Load(context.Background(), lookupFrom(env))

	require.ErrorIs(t, err, ErrSecretMissing)
}

func TestLoad_RejectsMalformedValues(t *testing.T) {
	cases := map[string]map[string]string{
		"port not a number":    {"PORT": "web"},
		"port out of range":    {"PORT": "70000"},
		"schema with a quote":  {"DB_SCHEMA": `zara"; drop`},
		"schema upper case":    {"DB_SCHEMA": "Zara"},
		"unknown log level":    {"LOG_LEVEL": "loud"},
		"unknown secret store": {"CONFIG_SECRET_PROVIDER": "vault"},
	}
	for name, overrides := range cases {
		t.Run(name, func(t *testing.T) {
			env := validEnv()
			for key, value := range overrides {
				env[key] = value
			}

			_, err := Load(context.Background(), lookupFrom(env))

			require.ErrorIs(t, err, ErrInvalidConfig)
		})
	}
}

func TestParseLogLevel_KnowsTheFiveLevels(t *testing.T) {
	cases := map[string]slog.Level{
		"verbose": LevelVerbose,
		"debug":   slog.LevelDebug,
		"info":    slog.LevelInfo,
		"warning": slog.LevelWarn,
		"ERROR":   slog.LevelError,
	}
	for input, want := range cases {
		got, err := ParseLogLevel(input)
		require.NoError(t, err)
		assert.Equal(t, want, got, input)
	}
}

func ptr(s string) *string { return &s }
