package services

import (
	"errors"

	"zara/api/internal/framework/blobs"
)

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

// Administration guards (plan section 5).
var (
	// ErrLastAdministrator refuses demoting, disabling or deleting the last active Global-ReadWrite
	// account.
	ErrLastAdministrator = errors.New("last active administrator")
	// ErrSelfAction refuses deleting, disabling or resetting your own account from the
	// administration.
	ErrSelfAction = errors.New("cannot do this to your own account")
	// ErrNotPending is an approval of an account that is not waiting for one.
	ErrNotPending = errors.New("account not pending")
	// ErrAccountPending is a change to a registration that must be approved or rejected first.
	ErrAccountPending = errors.New("account pending")
	// ErrNotPasswordAccount is a password reset of an account that signs in another way.
	ErrNotPasswordAccount = errors.New("not a password account")
)

// Single sign-on (plan sections 5 and 6.1).
var (
	// ErrKeysAlreadySet is a first passphrase for an account that already has its key material.
	ErrKeysAlreadySet = errors.New("account keys already set")
	// ErrInvalidProvider is a provider whose fields are out of bounds (the message names the field).
	ErrInvalidProvider = errors.New("invalid provider")
	// ErrProviderInUse refuses removing a provider, or changing its issuer, while accounts sign in
	// through it: subjects are only unique within one issuer.
	ErrProviderInUse = errors.New("provider in use")
	// ErrSSORefused is any single sign-on that does not complete. The caller gets one answer; the
	// reason (SSORefusal) goes to the log only.
	ErrSSORefused = errors.New("single sign-on refused")
)

// SSORefusal is a refused single sign-on with the reason for the log. It matches ErrSSORefused.
type SSORefusal struct{ Reason string }

func (e *SSORefusal) Error() string { return "single sign-on refused: " + e.Reason }

// Is makes errors.Is(err, ErrSSORefused) true.
func (e *SSORefusal) Is(target error) bool { return target == ErrSSORefused }

func refuse(reason string) error { return &SSORefusal{Reason: reason} }

// ErrStorageUnavailable is a failure of the chunk storage service itself: the request may succeed
// later (503 STORAGE_UNAVAILABLE; the browser retries a chunk with backoff). It is the storage
// layer's own sentinel, so errors.Is matches whatever the store wrapped.
var ErrStorageUnavailable = blobs.ErrUnavailable
