package security

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/argon2"
)

// Server-side Argon2id cost for auth keys. The input is a 32-byte key derived in the browser by a
// memory-hard KDF, not a password, so the OWASP minimum profile is ample: it keeps a stolen
// database from being replayed as auth keys while costing each sign-in a few milliseconds.
const (
	authHashMemoryKiB   = 19456
	authHashIterations  = 2
	authHashParallelism = 1
	authHashSaltLength  = 16
	authHashLength      = 32
)

// ErrMalformedAuthHash reports a stored hash this code cannot read.
var ErrMalformedAuthHash = errors.New("malformed auth hash")

var b64 = base64.RawStdEncoding

// HashAuthKey returns the PHC string `$argon2id$v=19$m=…,t=…,p=…$salt$hash` of authKey with a
// fresh random salt.
func HashAuthKey(authKey []byte) (string, error) {
	salt := make([]byte, authHashSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth hash salt: %w", err)
	}
	return encode(salt, argon2.IDKey(authKey, salt, authHashIterations, authHashMemoryKiB, authHashParallelism, authHashLength),
		authHashMemoryKiB, authHashIterations, authHashParallelism), nil
}

// VerifyAuthKey reports whether authKey matches the stored PHC string, in constant time.
func VerifyAuthKey(stored string, authKey []byte) (bool, error) {
	memory, iterations, parallelism, salt, want, err := decode(stored)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey(authKey, salt, iterations, memory, parallelism, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// BurnAuthKeyCheck spends the same time as one VerifyAuthKey, so an unknown email answers no
// faster than a wrong password. The hashed value is fixed and public: it is not a secret.
func BurnAuthKeyCheck(authKey []byte) {
	dummyOnce.Do(func() {
		salt := make([]byte, authHashSaltLength)
		dummyHash = encode(salt, argon2.IDKey(make([]byte, 32), salt, authHashIterations, authHashMemoryKiB, authHashParallelism, authHashLength),
			authHashMemoryKiB, authHashIterations, authHashParallelism)
	})
	_, _ = VerifyAuthKey(dummyHash, authKey)
}

func encode(salt, hash []byte, memory, iterations uint32, parallelism uint8) string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, memory, iterations, parallelism,
		b64.EncodeToString(salt), b64.EncodeToString(hash))
}

func decode(stored string) (memory, iterations uint32, parallelism uint8, salt, hash []byte, err error) {
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) {
		return 0, 0, 0, nil, nil, ErrMalformedAuthHash
	}
	if _, scanErr := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &iterations, &parallelism); scanErr != nil {
		return 0, 0, 0, nil, nil, ErrMalformedAuthHash
	}
	if salt, err = b64.DecodeString(parts[4]); err != nil {
		return 0, 0, 0, nil, nil, ErrMalformedAuthHash
	}
	if hash, err = b64.DecodeString(parts[5]); err != nil || len(hash) == 0 {
		return 0, 0, 0, nil, nil, ErrMalformedAuthHash
	}
	if memory == 0 || iterations == 0 || parallelism == 0 {
		return 0, 0, 0, nil, nil, ErrMalformedAuthHash
	}
	return memory, iterations, parallelism, salt, hash, nil
}
