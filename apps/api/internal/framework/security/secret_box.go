package security

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
)

// Purposes of the server-side secrets sealed by SecretBox; each gets its own derived key.
const (
	PurposeOIDCClientSecret = "zara/oidc-client-secret"
	PurposeOIDCVerifier     = "zara/oidc-pkce-verifier"
	PurposeOIDCState        = "zara/oidc-state"
	PurposeOIDCNonce        = "zara/oidc-nonce"
	PurposeOIDCBrowser      = "zara/oidc-browser"
)

// ErrSealedValue is a sealed value that does not open: tampered, swapped between rows, or sealed
// under another APP_SECRET.
var ErrSealedValue = errors.New("sealed value does not open")

// SecretBox encrypts the server's own secrets at rest (e.g. an identity provider's client secret)
// with AES-256-GCM under a key derived from APP_SECRET by HKDF-SHA-256, one key per purpose. The
// key comes from the environment, so every instance opens what any other sealed. Never used for
// user content, which the server cannot read.
type SecretBox struct {
	secret []byte
}

// NewSecretBox returns a box keyed by secret (APP_SECRET).
func NewSecretBox(secret string) *SecretBox {
	return &SecretBox{secret: []byte(secret)}
}

func (b *SecretBox) aead(purpose string) (cipher.AEAD, error) {
	key, err := hkdf.Key(sha256.New, b.secret, nil, "zara/secret-box/"+purpose, 32)
	if err != nil {
		return nil, fmt.Errorf("derive key: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Seal encrypts plaintext for purpose, bound to context (e.g. the row's id) as associated data, so
// a sealed value copied into another row does not open. Output: nonce (12) ‖ ciphertext ‖ tag (16).
func (b *SecretBox) Seal(purpose string, context, plaintext []byte) ([]byte, error) {
	aead, err := b.aead(purpose)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("nonce: %w", err)
	}
	return aead.Seal(nonce, nonce, plaintext, context), nil
}

// Open decrypts what Seal produced for the same purpose and context.
func (b *SecretBox) Open(purpose string, context, sealed []byte) ([]byte, error) {
	aead, err := b.aead(purpose)
	if err != nil {
		return nil, err
	}
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrSealedValue
	}
	plain, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], context)
	if err != nil {
		return nil, ErrSealedValue
	}
	return plain, nil
}
