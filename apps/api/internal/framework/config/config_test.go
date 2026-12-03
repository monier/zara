package config

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret -- a fixed test value, not a credential of any system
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
		"S3_ENDPOINT":  "https://s3.example.com",
		"S3_REGION":    "us-east-1",
		"S3_BUCKET":    "zara-chunks",
		// nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret -- fixed test values, not credentials of any system
		"S3_ACCESS_KEY_ID":     "test-access",
		"S3_SECRET_ACCESS_KEY": storageSecret,
	}
}

// nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret -- a fixed test value, not a credential of any system
const storageSecret = "storage-secret-never-printed"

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

func TestLoad_TrustsNoProxyByDefault(t *testing.T) {
	cfg, err := Load(context.Background(), lookupFrom(validEnv()))

	require.NoError(t, err)
	assert.Empty(t, cfg.TrustedProxyHeader)
	assert.Empty(t, cfg.TrustedProxies)
}

func TestLoad_ReadsTheTrustedProxySetting(t *testing.T) {
	env := validEnv()
	env["TRUSTED_PROXY_HEADER"] = "x-forwarded-for"
	env["TRUSTED_PROXY_CIDRS"] = "10.0.0.0/8, 192.168.1.7 ,fd00::/8"

	cfg, err := Load(context.Background(), lookupFrom(env))

	require.NoError(t, err)
	assert.Equal(t, "X-Forwarded-For", cfg.TrustedProxyHeader)
	require.Len(t, cfg.TrustedProxies, 3)
	assert.Equal(t, "10.0.0.0/8", cfg.TrustedProxies[0].String())
	assert.Equal(t, "192.168.1.7/32", cfg.TrustedProxies[1].String())
	assert.Equal(t, "fd00::/8", cfg.TrustedProxies[2].String())
}

func TestLoad_RefusesAProxyHeaderWithoutTrustedProxies(t *testing.T) {
	env := validEnv()
	env["TRUSTED_PROXY_HEADER"] = "X-Forwarded-For"

	_, err := Load(context.Background(), lookupFrom(env))

	require.ErrorIs(t, err, ErrInvalidConfig)
	assert.Contains(t, err.Error(), "TRUSTED_PROXY_CIDRS")
}

func TestLoad_RefusesAMalformedProxyNetwork(t *testing.T) {
	env := validEnv()
	env["TRUSTED_PROXY_HEADER"] = "X-Forwarded-For"
	env["TRUSTED_PROXY_CIDRS"] = "10.0.0.0/33"

	_, err := Load(context.Background(), lookupFrom(env))

	require.ErrorIs(t, err, ErrInvalidConfig)
}

func TestLoad_TheE2ETestClockIsOffUnlessExplicitlyEnabled(t *testing.T) {
	cfg, err := Load(context.Background(), lookupFrom(validEnv()))
	require.NoError(t, err)
	assert.False(t, cfg.TestClock, "off by default")

	env := validEnv()
	env["ZARA_E2E_TEST_CLOCK"] = "enabled"
	cfg, err = Load(context.Background(), lookupFrom(env))
	require.NoError(t, err)
	assert.True(t, cfg.TestClock)

	for _, value := range []string{"1", "true", "yes"} {
		env["ZARA_E2E_TEST_CLOCK"] = value
		_, err = Load(context.Background(), lookupFrom(env))
		assert.ErrorIs(t, err, ErrInvalidConfig, "only the explicit value turns it on: %q", value)
	}
}

func TestLoad_ReadsThePublicURLAsAnOrigin(t *testing.T) {
	env := validEnv()
	cfg, err := Load(context.Background(), lookupFrom(env))
	require.NoError(t, err)
	assert.Empty(t, cfg.PublicURL, "single sign-on is off without PUBLIC_URL")
	assert.False(t, cfg.OIDCAllowHTTP)

	env["PUBLIC_URL"] = "https://zara.example/"
	env["ZARA_DEV_OIDC_HTTP"] = "enabled"
	cfg, err = Load(context.Background(), lookupFrom(env))
	require.NoError(t, err)
	assert.Equal(t, "https://zara.example", cfg.PublicURL)
	assert.True(t, cfg.OIDCAllowHTTP)

	for _, bad := range []string{"zara.example", "https://zara.example/app", "https://zara.example?x=1", "ftp://zara.example", "https://u:p@zara.example"} {
		env["PUBLIC_URL"] = bad
		_, err := Load(context.Background(), lookupFrom(env))
		assert.ErrorIs(t, err, ErrInvalidConfig, bad)
	}
	env["PUBLIC_URL"] = "https://zara.example"
	env["ZARA_DEV_OIDC_HTTP"] = "yes"
	_, err = Load(context.Background(), lookupFrom(env))
	assert.ErrorIs(t, err, ErrInvalidConfig)
}
