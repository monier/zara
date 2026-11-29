package config

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrSecretMissing is returned when a required secret is absent or empty.
var ErrSecretMissing = errors.New("secret missing")

// LookupFunc reads one environment variable (os.LookupEnv in production, a map in tests).
type LookupFunc func(key string) (string, bool)

// EnvSecretProvider reads secrets from the process environment.
type EnvSecretProvider struct {
	lookup LookupFunc
}

// NewEnvSecretProvider returns a provider reading through lookup.
func NewEnvSecretProvider(lookup LookupFunc) *EnvSecretProvider {
	return &EnvSecretProvider{lookup: lookup}
}

// Get implements SecretProvider.
func (p *EnvSecretProvider) Get(_ context.Context, key SecretKey) (string, error) {
	value, ok := p.lookup(string(key))
	if !ok || strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s: %w", key, ErrSecretMissing)
	}
	return value, nil
}

// NewSecretProvider selects the provider named by CONFIG_SECRET_PROVIDER. Only "env" exists; an
// unknown name fails at startup.
func NewSecretProvider(name string, lookup LookupFunc) (SecretProvider, error) {
	switch strings.TrimSpace(name) {
	case "", "env":
		return NewEnvSecretProvider(lookup), nil
	default:
		return nil, fmt.Errorf("unknown CONFIG_SECRET_PROVIDER %q (supported: env)", name)
	}
}
