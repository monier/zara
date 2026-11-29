package controllers

// RegisterRequest is the body of POST /api/v1/auth/register. It never carries the password: only
// values the browser derived from it (plan section 3.1).
type RegisterRequest struct {
	// Email identifies the account (trimmed and lower-cased; unique).
	Email string `json:"email" validate:"required,email,max=254"`
	// AuthKey is HKDF(MK, "zara/auth"), base64url (32 bytes). Stored only as the server's Argon2id.
	AuthKey string `json:"authKey" validate:"required,b64url=32"`
	// KdfSalt is the account's random Argon2id salt, base64url (16 bytes).
	KdfSalt string `json:"kdfSalt" validate:"required,b64url=16"`
	// KdfParams are the Argon2id parameters the browser used.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// WrappedAccountKey is AES-GCM(KEK, UK), base64url (60 bytes).
	WrappedAccountKey string `json:"wrappedAccountKey" validate:"required,b64url=60"`
}
