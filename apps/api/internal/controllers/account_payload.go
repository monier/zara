package controllers

import (
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// AccountPayload is the shared value type describing the caller's own account, nested in the
// register, login, me and key-change responses. Key material is the caller's own, wrapped: the
// server cannot open it.
type AccountPayload struct {
	// ID is the account's identifier.
	ID string `json:"id"`
	// Email is the account's only identifier for a person, lower-cased.
	Email string `json:"email"`
	// Role is "SuperAdmin" or "Standard".
	Role string `json:"role"`
	// Status is "pending" (waiting for approval), "active" or "disabled".
	Status string `json:"status"`
	// AuthMethod is "password" (or "oidc" once single sign-on exists).
	AuthMethod string `json:"authMethod"`
	// MustChangePassword asks the browser to force a password change before anything else.
	MustChangePassword bool `json:"mustChangePassword"`
	// Permissions is the effective permission set; empty unless the account is active.
	Permissions []string `json:"permissions"`
	// KdfSalt is the account's Argon2id salt, base64url.
	KdfSalt string `json:"kdfSalt"`
	// KdfParams are the account's Argon2id parameters.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// WrappedAccountKey is AES-GCM(KEK, UK), base64url (60 bytes): only the browser can open it.
	WrappedAccountKey string `json:"wrappedAccountKey"`
}

func toAccountPayload(a services.AccountOutputs) AccountPayload {
	return AccountPayload{
		ID:                 a.ID,
		Email:              a.Email,
		Role:               a.Role,
		Status:             a.Status,
		AuthMethod:         a.AuthMethod,
		MustChangePassword: a.MustChangePassword,
		Permissions:        a.Permissions,
		KdfSalt:            validation.EncodeBase64URL(a.KdfSalt),
		KdfParams:          toKdfParamsPayload(a.KdfParams),
		WrappedAccountKey:  validation.EncodeBase64URL(a.WrappedAccountKey),
	}
}
