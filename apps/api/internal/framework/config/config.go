package config

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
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
	// Storage is the S3-compatible bucket holding file chunk ciphertext, shared by every
	// instance, so any instance can take or serve any chunk.
	Storage StorageConfig
	// TrustedProxyHeader names the request header carrying the client address set by a trusted
	// reverse proxy (e.g. X-Forwarded-For). Empty: the connection's peer address is the client.
	TrustedProxyHeader string
	// TrustedProxies lists the peer networks whose TrustedProxyHeader is believed. The header of
	// any other peer is ignored.
	TrustedProxies []netip.Prefix
	// TestClock (ZARA_E2E_TEST_CLOCK=enabled) lets the e2e suite move the share-password clock
	// forward through the database. e2e Compose only: the image and the dev stack never set it.
	TestClock bool
	// PublicURL is the instance's own origin as browsers reach it (PUBLIC_URL, e.g.
	// https://zara.example): single sign-on's redirect URI is built from it, never from a request
	// header. Empty: single sign-on is unavailable.
	PublicURL string
	// OIDCAllowHTTP (ZARA_DEV_OIDC_HTTP=enabled) accepts identity providers whose issuer is plain
	// http — the dev-only OIDC simulator. Set only by the infra/local Compose files; production
	// requires https issuers.
	OIDCAllowHTTP bool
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

	proxyHeader := get("TRUSTED_PROXY_HEADER", "")
	if proxyHeader != "" {
		proxyHeader = http.CanonicalHeaderKey(proxyHeader)
	}
	proxies, err := parsePrefixes(get("TRUSTED_PROXY_CIDRS", ""))
	if err != nil {
		return Config{}, fmt.Errorf("%w: TRUSTED_PROXY_CIDRS: %w", ErrInvalidConfig, err)
	}
	if proxyHeader != "" && len(proxies) == 0 {
		return Config{}, fmt.Errorf("%w: TRUSTED_PROXY_HEADER needs TRUSTED_PROXY_CIDRS (the proxies allowed to set it)", ErrInvalidConfig)
	}

	testClock := false
	switch get("ZARA_E2E_TEST_CLOCK", "") {
	case "":
	case "enabled":
		testClock = true
	default:
		return Config{}, fmt.Errorf("%w: ZARA_E2E_TEST_CLOCK must be empty or \"enabled\"", ErrInvalidConfig)
	}

	publicURL, err := parsePublicURL(get("PUBLIC_URL", ""))
	if err != nil {
		return Config{}, fmt.Errorf("%w: PUBLIC_URL: %w", ErrInvalidConfig, err)
	}

	oidcHTTP := false
	switch get("ZARA_DEV_OIDC_HTTP", "") {
	case "":
	case "enabled":
		oidcHTTP = true
	default:
		return Config{}, fmt.Errorf("%w: ZARA_DEV_OIDC_HTTP must be empty or \"enabled\"", ErrInvalidConfig)
	}

	storage, err := loadStorage(ctx, get, secrets)
	if err != nil {
		return Config{}, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}

	return Config{
		Storage:            storage,
		PublicURL:          publicURL,
		OIDCAllowHTTP:      oidcHTTP,
		TestClock:          testClock,
		Port:               port,
		AppSecret:          appSecret,
		DatabaseURL:        databaseURL,
		DBSchema:           schema,
		LogLevel:           level,
		WebDir:             get("WEB_DIR", "/app/web"),
		TrustedProxyHeader: proxyHeader,
		TrustedProxies:     proxies,
	}, nil
}

// parsePublicURL accepts an origin only: http(s), a host, no path, query, fragment or user info.
func parsePublicURL(value string) (string, error) {
	if value == "" {
		return "", nil
	}
	u, err := url.Parse(strings.TrimRight(value, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q must be an origin such as https://zara.example", value)
	}
	return u.Scheme + "://" + u.Host, nil
}

// parsePrefixes reads a comma-separated list of CIDR networks; a bare address is a single host.
func parsePrefixes(value string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, part := range strings.Split(value, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if !strings.Contains(part, "/") {
			addr, err := netip.ParseAddr(part)
			if err != nil {
				return nil, fmt.Errorf("%q is not an address or a network", part)
			}
			out = append(out, netip.PrefixFrom(addr.Unmap(), addr.Unmap().BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(part)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or a network", part)
		}
		out = append(out, prefix.Masked())
	}
	return out, nil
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
