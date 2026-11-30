package security

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecretBox_OpensOnlyForTheSamePurposeContextAndSecret(t *testing.T) {
	box := NewSecretBox("0123456789abcdef0123456789abcdef")
	sealed, err := box.Seal(PurposeOIDCClientSecret, []byte("row-1"), []byte("client-secret-value"))
	require.NoError(t, err)
	assert.NotContains(t, string(sealed), "client-secret-value")

	plain, err := NewSecretBox("0123456789abcdef0123456789abcdef").Open(PurposeOIDCClientSecret, []byte("row-1"), sealed)
	require.NoError(t, err)
	assert.Equal(t, "client-secret-value", string(plain))

	_, err = box.Open(PurposeOIDCClientSecret, []byte("row-2"), sealed)
	assert.ErrorIs(t, err, ErrSealedValue, "copied into another row")
	_, err = box.Open(PurposeOIDCVerifier, []byte("row-1"), sealed)
	assert.ErrorIs(t, err, ErrSealedValue, "another purpose")
	_, err = NewSecretBox("fedcba9876543210fedcba9876543210").Open(PurposeOIDCClientSecret, []byte("row-1"), sealed)
	assert.ErrorIs(t, err, ErrSealedValue, "another APP_SECRET")
	sealed[len(sealed)-1] ^= 1
	_, err = box.Open(PurposeOIDCClientSecret, []byte("row-1"), sealed)
	assert.ErrorIs(t, err, ErrSealedValue, "tampered")
	_, err = box.Open(PurposeOIDCClientSecret, []byte("row-1"), []byte("short"))
	assert.ErrorIs(t, err, ErrSealedValue)
}

func TestSecretBox_UsesAFreshNonceEveryTime(t *testing.T) {
	box := NewSecretBox("0123456789abcdef0123456789abcdef")
	a, err := box.Seal(PurposeOIDCClientSecret, nil, []byte("same"))
	require.NoError(t, err)
	b, err := box.Seal(PurposeOIDCClientSecret, nil, []byte("same"))
	require.NoError(t, err)
	assert.NotEqual(t, a, b)
}
