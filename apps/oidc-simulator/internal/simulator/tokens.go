package simulator

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"time"
)

// Behaviour makes an ID token deliberately wrong, so the relying party's checks can be exercised.
type Behaviour string

// The token behaviours a test can pick on the authorisation page.
const (
	BehaviourValid         Behaviour = "valid"
	BehaviourWrongNonce    Behaviour = "wrong-nonce"
	BehaviourWrongAudience Behaviour = "wrong-audience"
	BehaviourOtherIssuer   Behaviour = "other-issuer"
	BehaviourExpired       Behaviour = "expired"
	BehaviourBadSignature  Behaviour = "bad-signature"
)

// Behaviours lists every behaviour with the label the page shows.
var Behaviours = []struct {
	Value Behaviour
	Label string
}{
	{BehaviourValid, "Valid token"},
	{BehaviourWrongNonce, "Wrong nonce"},
	{BehaviourWrongAudience, "Wrong audience"},
	{BehaviourOtherIssuer, "Another issuer"},
	{BehaviourExpired, "Expired"},
	{BehaviourBadSignature, "Bad signature"},
}

func knownBehaviour(value string) (Behaviour, bool) {
	for _, b := range Behaviours {
		if string(b.Value) == value {
			return b.Value, true
		}
	}
	return "", false
}

// signer holds the simulator's signing key (created at start: the simulator is dev-only and the
// relying party fetches the keys on every sign-in) and a second key used to forge bad signatures.
type signer struct {
	key   *rsa.PrivateKey
	other *rsa.PrivateKey
	kid   string
}

func newSigner() (*signer, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("signing key: %w", err)
	}
	other, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("forging key: %w", err)
	}
	sum := sha256.Sum256(key.N.Bytes())
	return &signer{key: key, other: other, kid: b64(sum[:8])}, nil
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

// jwks is the JSON Web Key Set publishing the signing key.
func (s *signer) jwks() map[string]any {
	return map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": s.kid,
		"n": b64(s.key.N.Bytes()), "e": b64(big.NewInt(int64(s.key.E)).Bytes()),
	}}}
}

// idToken signs the ID token of grant with RS256, applying the grant's behaviour.
func (s *signer) idToken(issuer string, g grant, now time.Time) (string, error) {
	claims := map[string]any{
		"iss":            issuer,
		"sub":            g.Subject,
		"aud":            g.ClientID,
		"iat":            now.Unix(),
		"exp":            now.Add(5 * time.Minute).Unix(),
		"nonce":          g.Nonce,
		"email":          g.Email,
		"email_verified": true,
	}
	key := s.key
	switch g.Behaviour {
	case BehaviourWrongNonce:
		claims["nonce"] = "not-" + g.Nonce
	case BehaviourWrongAudience:
		claims["aud"] = "another-client"
	case BehaviourOtherIssuer:
		claims["iss"] = issuer + "/another-issuer"
	case BehaviourExpired:
		claims["iat"] = now.Add(-2 * time.Hour).Unix()
		claims["exp"] = now.Add(-time.Hour).Unix()
	case BehaviourBadSignature:
		key = s.other
	}
	header, err := json.Marshal(map[string]string{"alg": "RS256", "kid": s.kid, "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	signingInput := b64(header) + "." + b64(payload)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign: %w", err)
	}
	return signingInput + "." + b64(signature), nil
}
