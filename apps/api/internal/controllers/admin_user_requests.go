package controllers

import (
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// CreateUserRequest is the body of POST /api/v1/admin/users: an account created by an
// administrator. The key material was computed in the administrator's browser from a temporary
// password that never travels (plan section 3.1, assumption A-4).
type CreateUserRequest struct {
	// Email identifies the account (trimmed and lower-cased; unique).
	Email string `json:"email" validate:"required,email,max=254"`
	// Role is "SuperAdmin" or "Standard".
	Role string `json:"role" validate:"required,oneof=SuperAdmin Standard"`
	// AuthKey is HKDF(MK, "zara/auth"), base64url (32 bytes). Stored only as the server's Argon2id.
	AuthKey string `json:"authKey" validate:"required,b64url=32"`
	// KdfSalt is the account's random Argon2id salt, base64url (16 bytes).
	KdfSalt string `json:"kdfSalt" validate:"required,b64url=16"`
	// KdfParams are the Argon2id parameters the browser used.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// WrappedAccountKey is AES-GCM(KEK, UK), base64url (60 bytes).
	WrappedAccountKey string `json:"wrappedAccountKey" validate:"required,b64url=60"`
}

// UpdateUserRequest is the body of PUT /api/v1/admin/users/{id}: every mutable field (plan
// section 5's PATCH, mapped to PUT).
type UpdateUserRequest struct {
	// Email identifies the account (trimmed and lower-cased; unique).
	Email string `json:"email" validate:"required,email,max=254"`
	// Role is "SuperAdmin" or "Standard".
	Role string `json:"role" validate:"required,oneof=SuperAdmin Standard"`
	// Status is "active" or "disabled"; a pending registration is approved or rejected instead.
	Status string `json:"status" validate:"required,oneof=active disabled"`
}

// ResetPasswordRequest is the body of POST /api/v1/admin/users/{id}/reset-password: new key
// material from a temporary password generated in the administrator's browser.
type ResetPasswordRequest struct {
	// AuthKey is HKDF(MK, "zara/auth"), base64url (32 bytes).
	AuthKey string `json:"authKey" validate:"required,b64url=32"`
	// KdfSalt is the new random Argon2id salt, base64url (16 bytes).
	KdfSalt string `json:"kdfSalt" validate:"required,b64url=16"`
	// KdfParams are the Argon2id parameters the browser used.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// WrappedAccountKey is AES-GCM(KEK, UK) of a new account key, base64url (60 bytes).
	WrappedAccountKey string `json:"wrappedAccountKey" validate:"required,b64url=60"`
}

func newKeyMaterial(authKey, kdfSalt string, params KdfParamsPayload, wrappedAccountKey string) services.NewKeyMaterial {
	key, _ := validation.DecodeBase64URL(authKey)
	salt, _ := validation.DecodeBase64URL(kdfSalt)
	wrapped, _ := validation.DecodeBase64URL(wrappedAccountKey)
	return services.NewKeyMaterial{AuthKey: key, KdfSalt: salt, KdfParams: params.toService(), WrappedAccountKey: wrapped}
}
