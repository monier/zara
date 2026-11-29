// Package security holds the server's own cryptography: keyed hashes (HMAC-SHA-256 under
// APP_SECRET) and the Argon2id hash of browser-derived auth keys. The server never derives or
// holds a user's encryption keys.
package security

import (
	"crypto/hmac"
	"crypto/sha256"
)

// Purposes separate the keyed hashes so a value hashed for one use can never match another.
const (
	PurposeSessionToken  = "zara/session-token"
	PurposeClientAddress = "zara/client-address"
	PurposePreloginSalt  = "zara/prelogin-salt"
	PurposeViewerID      = "zara/viewer-id"
	PurposeViewerSession = "zara/viewer-session"
)

// KeyedHasher computes HMAC-SHA-256(APP_SECRET, purpose ‖ 0x00 ‖ value). Deterministic across
// instances and restarts because the key comes from the environment, never from boot.
type KeyedHasher struct {
	secret []byte
}

// NewKeyedHasher returns a hasher keyed by secret (APP_SECRET).
func NewKeyedHasher(secret string) *KeyedHasher {
	return &KeyedHasher{secret: []byte(secret)}
}

// Hash returns the 32-byte keyed hash of value for purpose.
func (h *KeyedHasher) Hash(purpose string, value []byte) []byte {
	mac := hmac.New(sha256.New, h.secret)
	mac.Write([]byte(purpose))
	mac.Write([]byte{0})
	mac.Write(value)
	return mac.Sum(nil)
}
