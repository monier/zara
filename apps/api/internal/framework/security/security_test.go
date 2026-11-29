package security

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKeyedHasher_IsDeterministicPerSecretAndPurpose(t *testing.T) {
	a := NewKeyedHasher("0123456789abcdef0123456789abcdef")
	b := NewKeyedHasher("0123456789abcdef0123456789abcdef")
	other := NewKeyedHasher("fedcba9876543210fedcba9876543210")

	value := []byte("198.51.100.7")
	assert.Equal(t, a.Hash(PurposeClientAddress, value), b.Hash(PurposeClientAddress, value))
	assert.Len(t, a.Hash(PurposeClientAddress, value), 32)
	assert.NotEqual(t, a.Hash(PurposeClientAddress, value), other.Hash(PurposeClientAddress, value))
	assert.NotEqual(t, a.Hash(PurposeClientAddress, value), a.Hash(PurposeSessionToken, value))
	assert.NotContains(t, string(a.Hash(PurposeClientAddress, value)), "198.51.100.7")
}

func TestHashAuthKey_VerifiesOnlyTheSameKey(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	stored, err := HashAuthKey(key)
	require.NoError(t, err)

	assert.True(t, strings.HasPrefix(stored, "$argon2id$v=19$m=19456,t=2,p=1$"))
	assert.NotContains(t, stored, string(key))

	ok, err := VerifyAuthKey(stored, key)
	require.NoError(t, err)
	assert.True(t, ok)

	wrong := bytes.Repeat([]byte{8}, 32)
	ok, err = VerifyAuthKey(stored, wrong)
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestHashAuthKey_SaltsEveryHash(t *testing.T) {
	key := bytes.Repeat([]byte{1}, 32)
	first, err := HashAuthKey(key)
	require.NoError(t, err)
	second, err := HashAuthKey(key)
	require.NoError(t, err)

	assert.NotEqual(t, first, second)
}

func TestVerifyAuthKey_RejectsMalformedHashes(t *testing.T) {
	for _, stored := range []string{"", "plain", "$argon2i$v=19$m=1,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=x,t=1,p=1$AAAA$AAAA", "$argon2id$v=19$m=0,t=1,p=1$AAAA$AAAA"} {
		_, err := VerifyAuthKey(stored, []byte("k"))
		assert.ErrorIs(t, err, ErrMalformedAuthHash, stored)
	}
}

func TestBurnAuthKeyCheck_DoesNotPanic(t *testing.T) {
	BurnAuthKeyCheck(bytes.Repeat([]byte{3}, 32))
}
