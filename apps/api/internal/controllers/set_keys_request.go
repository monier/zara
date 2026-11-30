package controllers

// SetKeysRequest is the body of PUT /api/v1/auth/keys: the account key re-wrapped in the browser
// under a key derived from a new password or passphrase — or, for a single sign-on account's
// first passphrase, a new account key wrapped in the browser (no current key to prove). Nothing
// here lets the server open anything.
type SetKeysRequest struct {
	// CurrentAuthKey proves the current password or passphrase: HKDF of the current master key,
	// base64url (32 bytes). Omitted only for a single sign-on account's first passphrase.
	CurrentAuthKey string `json:"currentAuthKey,omitempty" validate:"omitempty,b64url=32"`
	// AuthKey is the new auth key, base64url (32 bytes).
	AuthKey string `json:"authKey" validate:"required,b64url=32"`
	// KdfSalt is the new Argon2id salt, base64url (16 bytes).
	KdfSalt string `json:"kdfSalt" validate:"required,b64url=16"`
	// KdfParams are the Argon2id parameters used for the new keys.
	KdfParams KdfParamsPayload `json:"kdfParams"`
	// WrappedAccountKey is the same account key wrapped under the new KEK, base64url (60 bytes).
	WrappedAccountKey string `json:"wrappedAccountKey" validate:"required,b64url=60"`
}
