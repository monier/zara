package controllers

// ConfigResponse is the data of GET /api/v1/config.
type ConfigResponse struct {
	// InstanceSalt is the public per-deployment salt for vault-link derivation, base64url, ≥ 16 bytes.
	InstanceSalt string `json:"instanceSalt"`
	// KdfParams are the Argon2id parameters a new account derives its keys with.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// SSOProviders lists the enabled single sign-on providers (empty until single sign-on exists).
	SSOProviders []SSOProviderPayload `json:"ssoProviders"`
	// HasAccounts is false on an empty instance: the next registration becomes the administrator.
	HasAccounts bool `json:"hasAccounts"`
	// AutoApprove is true when new registrations are active at once.
	AutoApprove bool `json:"autoApprove"`
}

// SSOProviderPayload is one enabled single sign-on provider: its id and display name only.
type SSOProviderPayload struct {
	// ID identifies the provider in the sign-on start address.
	ID string `json:"id"`
	// Name is the button label.
	Name string `json:"name"`
}
