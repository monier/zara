package services

import "context"

// InstanceService answers the public facts a browser needs before anyone signs in.
type InstanceService interface {
	// Config returns the instance salt, the KDF parameters and the registration facts.
	Config(ctx context.Context) (InstanceOutputs, error)
}

// InstanceOutputs is the public instance configuration (plan section 5, GET /config).
type InstanceOutputs struct {
	// InstanceSalt is the public per-deployment salt of plan section 3.2, base64url (≥ 16 bytes).
	InstanceSalt string
	// KdfParams are the Argon2id parameters new accounts and vault links use.
	KdfParams KdfParams
	// HasAccounts is false on an empty instance: the next registration becomes SuperAdmin.
	HasAccounts bool
	// AutoApprove reports whether registrations are active at once.
	AutoApprove bool
	// SSOProviders are the enabled single sign-on providers (id and name only).
	SSOProviders []OIDCProviderSummary
}
