package config

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strconv"
	"strings"
)

// MinAppSecretLength is the shortest APP_SECRET accepted (a base64 encoding of 32 random bytes is 44).
const MinAppSecretLength = 32

var schemaPattern = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,62}$`)

// Config is the API's whole configuration, read once at the composition root. Nothing here is
// generated at boot: every value comes from the environment, so any instance can serve any request.
type Config struct {
	// Port is the HTTP listen port inside the container.
	Port int
	// AppSecret signs cookies and encrypts server-side settings.
	AppSecret string
	// DatabaseURL is the PostgreSQL connection URL.
	DatabaseURL string
	// DBSchema is the repository-wide schema holding every table (DB_SCHEMA).
	DBSchema string
	// LogLevel is the minimum level written to the log.
	LogLevel slog.Level
	// WebDir is the folder holding the built web app (index.html and assets/).
	WebDir string
}

// ErrInvalidConfig wraps every configuration error.
var ErrInvalidConfig = errors.New("invalid configuration")

// Load reads the configuration. It fails when APP_SECRET or DATABASE_URL is missing, when
// APP_SECRET is shorter than MinAppSecretLength, or when a value is malformed.
func Load(ctx context.Context, lookup LookupFunc) (Config, error) {
	get := func(key, fallback string) string {
		if value, ok := lookup(key); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}

	secrets, err := NewSecretProvider(get("CONFIG_SECRET_PROVIDER", "env"), lookup)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}

	appSecret, err := secrets.Get(ctx, AppSecret)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w (generate one with `make init-env`)", ErrInvalidConfig, err)
	}
	if len(appSecret) < MinAppSecretLength {
		return Config{}, fmt.Errorf("%w: APP_SECRET must be at least %d characters", ErrInvalidConfig, MinAppSecretLength)
	}

	databaseURL, err := secrets.Get(ctx, DatabaseURL)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}

	port, err := strconv.Atoi(get("PORT", "8080"))
	if err != nil || port < 1 || port > 65535 {
		return Config{}, fmt.Errorf("%w: PORT must be a number between 1 and 65535", ErrInvalidConfig)
	}

	schema := get("DB_SCHEMA", "zara")
	if !schemaPattern.MatchString(schema) {
		return Config{}, fmt.Errorf("%w: DB_SCHEMA must match %s", ErrInvalidConfig, schemaPattern)
	}

	level, err := ParseLogLevel(get("LOG_LEVEL", "info"))
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}

	return Config{
		Port:        port,
		AppSecret:   appSecret,
		DatabaseURL: databaseURL,
		DBSchema:    schema,
		LogLevel:    level,
		WebDir:      get("WEB_DIR", "/app/web"),
	}, nil
}

// LevelVerbose sits below debug, matching the observability standard's five levels.
const LevelVerbose = slog.Level(-8)

// ParseLogLevel maps verbose, debug, info, warning and error to slog levels.
func ParseLogLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "verbose":
		return LevelVerbose, nil
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warning", "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("LOG_LEVEL %q is not one of verbose, debug, info, warning, error", value)
	}
}
