package services

import "errors"

// Business failures the entry layer maps to its envelope and status.
var (
	// ErrInvalidCredentials covers a wrong auth key, an unknown email and a disabled account alike:
	// the caller can never tell them apart (plan section 6.1).
	ErrInvalidCredentials = errors.New("invalid credentials")
	// ErrCurrentKeyIncorrect is a key change whose proof of the current password is wrong.
	ErrCurrentKeyIncorrect = errors.New("current password incorrect")
	// ErrEmailTaken is a registration for an email that already has an account.
	ErrEmailTaken = errors.New("email already registered")
	// ErrRateLimited is a request over a database-counted limit.
	ErrRateLimited = errors.New("rate limited")
	// ErrUnauthenticated is a missing, unknown, expired or revoked session.
	ErrUnauthenticated = errors.New("unauthenticated")
	// ErrNotFound is a resource that does not exist.
	ErrNotFound = errors.New("not found")
)
