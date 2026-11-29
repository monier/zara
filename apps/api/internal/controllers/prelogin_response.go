package controllers

// PreloginResponse is the data of POST /api/v1/auth/prelogin: what the browser needs to derive
// its keys. For an unknown email the values are a stable fake, indistinguishable from real ones.
type PreloginResponse struct {
	// KdfSalt is the account's Argon2id salt, base64url (16 bytes).
	KdfSalt string `json:"kdfSalt"`
	// KdfParams are the account's Argon2id parameters.
	KdfParams KdfParamsPayload `json:"kdfParams"`
}
