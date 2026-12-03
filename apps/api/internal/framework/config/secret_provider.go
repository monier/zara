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
	// S3AccessKeyID and S3SecretAccessKey are the credentials of the file chunk bucket.
	S3AccessKeyID     SecretKey = "S3_ACCESS_KEY_ID"
	S3SecretAccessKey SecretKey = "S3_SECRET_ACCESS_KEY"
)

// SecretProvider resolves secrets. Application code is identical across environments; only the
// provider chosen at the composition root changes.
type SecretProvider interface {
	// Get returns the secret's value, or ErrSecretMissing when it is absent or empty.
	Get(ctx context.Context, key SecretKey) (string, error)
}
