package controllers

// LoginRequest is the body of POST /api/v1/auth/login. It never carries the password.
type LoginRequest struct {
	// Email identifies the account (trimmed and lower-cased).
	Email string `json:"email" validate:"required,email,max=254"`
	// AuthKey is HKDF(MK, "zara/auth"), base64url (32 bytes).
	AuthKey string `json:"authKey" validate:"required,b64url=32"`
}
