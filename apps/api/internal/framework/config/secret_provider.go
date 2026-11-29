package config

import "context"

// SecretKey names one secret. Its value is the environment variable that carries it.
type SecretKey string

const (
	// AppSecret signs cookies and encrypts server-side settings. Required: the API refuses to
	// start without it and never generates one at boot (plan constraint 11).
	AppSecret SecretKey = "APP_SECRET"
	// DatabaseURL is the PostgreSQL connection URL.
	DatabaseURL SecretKey = "DATABASE_URL"
)

// SecretProvider resolves secrets. Application code is identical across environments; only the
// provider chosen at the composition root changes.
type SecretProvider interface {
	// Get returns the secret's value, or ErrSecretMissing when it is absent or empty.
	Get(ctx context.Context, key SecretKey) (string, error)
}
