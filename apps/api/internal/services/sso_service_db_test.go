package services

// Real-database tests of single sign-on (plan sections 5, 6.1 and 11) against an in-process
// identity provider: ID-token validation (signature, issuer, audience, expiry, nonce), the
// single-use handshake stored in PostgreSQL, the browser binding, a callback on another instance,
// the registration rules, identity by (provider, subject) only, the sealed client secret and the
// first encryption passphrase.

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/database/dbtest"
	"zara/api/internal/framework/security"
)

const (
	testClientID     = "zara-test"
	testClientSecret = "idp-client-secret-4f1c9b"
	testPublicURL    = "https://zara.example"
)

// fakeIdP is a minimal OpenID Connect provider. mint decides each ID token's claims and key.
type fakeIdP struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	forger *rsa.PrivateKey

	mu         sync.Mutex
	grants     map[string]idpGrant
	lastSecret string
	mint       func(claims map[string]any) *rsa.PrivateKey
}

type idpGrant struct{ nonce, challenge, subject, email string }

func newFakeIdP(t *testing.T) *fakeIdP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	forger, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	idp := &fakeIdP{key: key, forger: forger, grants: map[string]idpGrant{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		base := idp.server.URL
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token",
			"jwks_uri": base + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k1",
			"n": b64(key.N.Bytes()), "e": b64(big.NewInt(int64(key.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		require.NoError(t, r.ParseForm())
		clientID, secret, _ := r.BasicAuth()
		idp.mu.Lock()
		idp.lastSecret = secret
		g, ok := idp.grants[r.PostForm.Get("code")]
		delete(idp.grants, r.PostForm.Get("code"))
		mint := idp.mint
		idp.mu.Unlock()
		sum := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || clientID != testClientID || secret != testClientSecret || b64(sum[:]) != g.challenge {
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "invalid_grant"})
			return
		}
		now := time.Now()
		claims := map[string]any{"iss": idp.server.URL, "sub": g.subject, "aud": testClientID, "iat": now.Unix(),
			"exp": now.Add(5 * time.Minute).Unix(), "nonce": g.nonce, "email": g.email}
		signer := key
		if mint != nil {
			if k := mint(claims); k != nil {
				signer = k
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "id_token": sign(t, signer, claims)})
	})
	idp.server = httptest.NewServer(mux)
	t.Cleanup(idp.server.Close)
	return idp
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func sign(t *testing.T, key *rsa.PrivateKey, claims map[string]any) string {
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	input := b64(header) + "." + b64(payload)
	digest := sha256.Sum256([]byte(input))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	require.NoError(t, err)
	return input + "." + b64(sig)
}

// authorise plays the user at the provider: reads the authorisation request and issues a code.
func (idp *fakeIdP) authorise(t *testing.T, authURL, subject, email string) (state, code string) {
	t.Helper()
	u, err := url.Parse(authURL)
	require.NoError(t, err)
	q := u.Query()
	require.Equal(t, idp.server.URL+"/authorize", u.Scheme+"://"+u.Host+u.Path)
	require.Equal(t, testPublicURL+SSOCallbackPath, q.Get("redirect_uri"), "exact redirect URI on the instance's own origin")
	require.Equal(t, "S256", q.Get("code_challenge_method"))
	require.Equal(t, testClientID, q.Get("client_id"))
	require.NotEmpty(t, q.Get("nonce"))
	code = b64(randomBytes(t, 16))
	idp.mu.Lock()
	idp.grants[code] = idpGrant{nonce: q.Get("nonce"), challenge: q.Get("code_challenge"), subject: subject, email: email}
	idp.mu.Unlock()
	return q.Get("state"), code
}

type ssoFixture struct {
	fixture
	idp       *fakeIdP
	providers *DefaultOIDCProviderService
	sso       *DefaultSSOService
	provider  OIDCProvider
	logs      *syncBuffer
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// ssoOn builds the single sign-on services over schema — one "instance" — logging into logs.
func ssoOn(schema dbtest.Schema, idp *fakeIdP, autoApprove bool, logs *syncBuffer) ssoFixture {
	base := fixtureOn(schema, autoApprove)
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	hasher := security.NewKeyedHasher(testSecret)
	box := security.NewSecretBox(testSecret)
	providers := NewOIDCProviderService(schema.Pool, box, true, logger)
	sso := NewSSOService(schema.Pool, providers, base.accounts, base.limiter, hasher, box, testPublicURL, true, logger)
	return ssoFixture{fixture: base, idp: idp, providers: providers, sso: sso, logs: logs}
}

func newSSOFixture(t *testing.T, autoApprove bool) ssoFixture {
	t.Helper()
	logs := &syncBuffer{}
	f := ssoOn(dbtest.NewSchema(t), newFakeIdP(t), autoApprove, logs)
	secret := testClientSecret
	provider, err := f.providers.Create(context.Background(), pgtype.UUID{}, OIDCProviderInputs{
		Name: "Test SSO", Issuer: f.idp.server.URL, ClientID: testClientID, ClientSecret: &secret, Enabled: true,
	})
	require.NoError(t, err)
	f.provider = provider
	return f
}

// signOn runs one whole flow and returns the callback's result.
func (f ssoFixture) signOn(t *testing.T, subject, email string) (SignInOutputs, error) {
	t.Helper()
	start, err := f.sso.Start(context.Background(), f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	state, code := f.idp.authorise(t, start.AuthURL, subject, email)
	return f.sso.Complete(context.Background(), SSOCallback{State: state, Code: code, Binding: start.Binding, ClientAddress: "198.51.100.10"})
}

func countUsers(t *testing.T, f ssoFixture) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n))
	return n
}

func TestSSO_FirstSignInOnAnEmptyInstanceBecomesSuperAdminThenOthersWait(t *testing.T) {
	f := newSSOFixture(t, false)

	first, err := f.signOn(t, "subject-1", "SSO.User@Example.test")
	require.NoError(t, err)
	assert.Equal(t, RoleSuperAdmin, first.Account.Role)
	assert.Equal(t, StatusActive, first.Account.Status)
	assert.Equal(t, AuthMethodOIDC, first.Account.AuthMethod)
	assert.Equal(t, "sso.user@example.test", first.Account.Email)
	assert.Empty(t, first.Account.WrappedAccountKey, "no key until the passphrase is set")
	assert.NotEmpty(t, first.Session.Token)

	second, err := f.signOn(t, "subject-2", "sso.other@example.test")
	require.NoError(t, err)
	assert.Equal(t, RoleStandard, second.Account.Role)
	assert.Equal(t, StatusPending, second.Account.Status)

	again, err := f.signOn(t, "subject-1", "changed@example.test")
	require.NoError(t, err)
	assert.Equal(t, first.Account.ID, again.Account.ID, "the identity is (provider, subject), not the email")
	var signedIn pgtype.Timestamptz
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT last_sign_in_at FROM users WHERE id = $1", first.Account.ID).Scan(&signedIn))
	assert.True(t, signedIn.Valid, "SSO sign-ins count for account retention")
	assert.Equal(t, 2, countUsers(t, f))
}

func TestSSO_AutomaticApprovalAppliesToSSORegistrations(t *testing.T) {
	f := newSSOFixture(t, true)
	_, err := f.signOn(t, "first", "a@example.test")
	require.NoError(t, err)
	out, err := f.signOn(t, "second", "b@example.test")
	require.NoError(t, err)
	assert.Equal(t, StatusActive, out.Account.Status)
}

func TestSSO_AnEmailEqualToAPasswordAccountNeverLinksToIt(t *testing.T) {
	f := newSSOFixture(t, false)
	password, err := f.accounts.Register(context.Background(), registration(t, "jane.doe@example.com", "198.51.100.1"))
	require.NoError(t, err)

	out, err := f.signOn(t, "jane-at-idp", "jane.doe@example.com")
	require.NoError(t, err)
	assert.NotEqual(t, password.Account.ID, out.Account.ID)
	assert.Equal(t, AuthMethodOIDC, out.Account.AuthMethod)
	assert.Equal(t, StatusPending, out.Account.Status)

	// The password account still signs in with its key; prelogin still answers its own salt.
	pre, err := f.accounts.Prelogin(context.Background(), "jane.doe@example.com", "198.51.100.2")
	require.NoError(t, err)
	assert.Equal(t, password.Account.KdfSalt, pre.KdfSalt)
}

func TestSSO_RefusesTokensThatFailValidation(t *testing.T) {
	cases := map[string]func(f ssoFixture) func(map[string]any) *rsa.PrivateKey{
		"wrong nonce":    func(f ssoFixture) func(map[string]any) *rsa.PrivateKey { return set("nonce", "another-nonce") },
		"wrong audience": func(f ssoFixture) func(map[string]any) *rsa.PrivateKey { return set("aud", "another-client") },
		"other issuer": func(f ssoFixture) func(map[string]any) *rsa.PrivateKey {
			return set("iss", f.idp.server.URL+"/elsewhere")
		},
		"expired": func(f ssoFixture) func(map[string]any) *rsa.PrivateKey {
			return func(c map[string]any) *rsa.PrivateKey {
				c["iat"], c["exp"] = time.Now().Add(-2*time.Hour).Unix(), time.Now().Add(-time.Hour).Unix()
				return nil
			}
		},
		"bad signature": func(f ssoFixture) func(map[string]any) *rsa.PrivateKey {
			return func(map[string]any) *rsa.PrivateKey { return f.idp.forger }
		},
		"no nonce": func(f ssoFixture) func(map[string]any) *rsa.PrivateKey {
			return func(c map[string]any) *rsa.PrivateKey { delete(c, "nonce"); return nil }
		},
	}
	for name, mint := range cases {
		t.Run(name, func(t *testing.T) {
			f := newSSOFixture(t, true)
			f.idp.mint = mint(f)
			out, err := f.signOn(t, "subject", "sso.user@example.test")
			assert.ErrorIs(t, err, ErrSSORefused)
			assert.Empty(t, out.Session.Token)
			assert.Equal(t, 0, countUsers(t, f), "no account for a refused token")
		})
	}
}

func set(key string, value any) func(map[string]any) *rsa.PrivateKey {
	return func(c map[string]any) *rsa.PrivateKey { c[key] = value; return nil }
}

func TestSSO_TheStateIsSingleUseAndBoundToTheBrowser(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()

	start, err := f.sso.Start(ctx, f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	state, code := f.idp.authorise(t, start.AuthURL, "subject", "sso.user@example.test")

	_, err = f.sso.Complete(ctx, SSOCallback{State: state + "x", Code: code, Binding: start.Binding})
	assert.ErrorIs(t, err, ErrSSORefused, "an altered state")

	_, err = f.sso.Complete(ctx, SSOCallback{State: state, Code: code, Binding: start.Binding})
	require.NoError(t, err)
	_, err = f.sso.Complete(ctx, SSOCallback{State: state, Code: code, Binding: start.Binding})
	assert.ErrorIs(t, err, ErrSSORefused, "a replayed state")

	start, err = f.sso.Start(ctx, f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	state, code = f.idp.authorise(t, start.AuthURL, "subject", "sso.user@example.test")
	_, err = f.sso.Complete(ctx, SSOCallback{State: state, Code: code, Binding: "another-browser"})
	assert.ErrorIs(t, err, ErrSSORefused, "a callback without the starting browser's binding")
	_, err = f.sso.Complete(ctx, SSOCallback{State: state, Code: code, Binding: start.Binding})
	assert.ErrorIs(t, err, ErrSSORefused, "the refused attempt consumed the state")
}

func TestSSO_AnExpiredHandshakeIsRefusedAndSwept(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()
	start, err := f.sso.Start(ctx, f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	state, code := f.idp.authorise(t, start.AuthURL, "subject", "sso.user@example.test")
	_, err = f.pool.Exec(ctx, "UPDATE oidc_states SET expires_at = now() - interval '1 second'")
	require.NoError(t, err)

	_, err = f.sso.Complete(ctx, SSOCallback{State: state, Code: code, Binding: start.Binding})
	assert.ErrorIs(t, err, ErrSSORefused)

	_, err = f.sso.Start(ctx, f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE oidc_states SET expires_at = now() - interval '1 second'")
	require.NoError(t, err)
	retention := NewRetentionService(f.pool, NewSettingsService(f.pool), nil, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	removed := map[string]int64{}
	require.NoError(t, retention.deleteShortLivedRows(ctx, func(k string, n int64) { removed[k] += n }))
	assert.Equal(t, int64(2), removed[RemovedOIDCStates], "the refused expired handshake and the second one")
}

func TestSSO_TheCallbackCompletesOnAnotherInstance(t *testing.T) {
	f := newSSOFixture(t, true)
	other := ssoOn(f.schema, f.idp, true, &syncBuffer{})

	start, err := f.sso.Start(context.Background(), f.provider.ID, "198.51.100.10")
	require.NoError(t, err)
	state, code := f.idp.authorise(t, start.AuthURL, "subject", "sso.user@example.test")
	out, err := other.sso.Complete(context.Background(), SSOCallback{State: state, Code: code, Binding: start.Binding})
	require.NoError(t, err)
	assert.Equal(t, RoleSuperAdmin, out.Account.Role)
}

func TestSSO_DisabledProvidersAndAccountsAreRefused(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()
	out, err := f.signOn(t, "subject", "sso.user@example.test")
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE users SET status = 'disabled' WHERE id = $1", out.Account.ID)
	require.NoError(t, err)
	_, err = f.signOn(t, "subject", "sso.user@example.test")
	assert.ErrorIs(t, err, ErrInvalidCredentials)

	var id pgtype.UUID
	require.NoError(t, id.Scan(f.provider.ID))
	_, err = f.providers.Update(ctx, pgtype.UUID{}, id, OIDCProviderInputs{Name: "Test SSO", Issuer: f.idp.server.URL, ClientID: testClientID, Enabled: false})
	require.NoError(t, err)
	_, err = f.sso.Start(ctx, f.provider.ID, "198.51.100.10")
	assert.ErrorIs(t, err, ErrSSORefused)
}

func TestSSO_TheClientSecretIsSealedSentOnlyToTheProviderAndNeverLogged(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()
	_, err := f.signOn(t, "subject", "sso.user@example.test")
	require.NoError(t, err)
	assert.Equal(t, testClientSecret, f.idp.lastSecret, "client_secret_basic at the token endpoint")

	var stored []byte
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT enc_client_secret FROM oidc_providers").Scan(&stored))
	assert.NotContains(t, string(stored), testClientSecret)

	list, err := f.providers.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.True(t, list[0].ClientSecretSet)
	assert.Equal(t, int64(1), list[0].Accounts)

	// Keeping the secret on update (nil) and replacing it.
	var id pgtype.UUID
	require.NoError(t, id.Scan(f.provider.ID))
	_, err = f.providers.Update(ctx, pgtype.UUID{}, id, OIDCProviderInputs{Name: "Renamed", Issuer: f.idp.server.URL, ClientID: testClientID, Enabled: true})
	require.NoError(t, err)
	_, err = f.signOn(t, "subject", "sso.user@example.test")
	require.NoError(t, err, "the kept secret still opens")

	assert.NotContains(t, f.logs.String(), testClientSecret)
	assert.NotContains(t, f.logs.String(), "client_secret")
}

func TestSSO_ProvidersInUseKeepTheirIssuerAndCannotBeRemoved(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()
	var id pgtype.UUID
	require.NoError(t, id.Scan(f.provider.ID))
	_, err := f.signOn(t, "subject", "sso.user@example.test")
	require.NoError(t, err)

	_, err = f.providers.Update(ctx, pgtype.UUID{}, id, OIDCProviderInputs{Name: "x", Issuer: "https://elsewhere.example", ClientID: testClientID, Enabled: true})
	assert.ErrorIs(t, err, ErrProviderInUse)
	assert.ErrorIs(t, f.providers.Delete(ctx, id), ErrProviderInUse)

	unused, err := f.providers.Create(ctx, pgtype.UUID{}, OIDCProviderInputs{Name: "Unused", Issuer: "https://id.example.com", ClientID: "c", Enabled: false})
	require.NoError(t, err)
	assert.False(t, unused.ClientSecretSet)
	require.NoError(t, id.Scan(unused.ID))
	assert.NoError(t, f.providers.Delete(ctx, id))
}

func TestSSO_ProviderFieldsAreValidated(t *testing.T) {
	f := newSSOFixture(t, true)
	strict := NewOIDCProviderService(f.pool, security.NewSecretBox(testSecret), false, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	for name, in := range map[string]OIDCProviderInputs{
		"http issuer":    {Name: "A", Issuer: "http://id.example.com", ClientID: "c"},
		"no host":        {Name: "A", Issuer: "https://", ClientID: "c"},
		"query":          {Name: "A", Issuer: "https://id.example.com?x=1", ClientID: "c"},
		"empty name":     {Name: "  ", Issuer: "https://id.example.com", ClientID: "c"},
		"empty clientId": {Name: "A", Issuer: "https://id.example.com", ClientID: ""},
	} {
		_, err := strict.Create(context.Background(), pgtype.UUID{}, in)
		assert.ErrorIs(t, err, ErrInvalidProvider, name)
	}
}

func TestSSO_TheFirstPassphraseIsSetOnceThenChangedWithProof(t *testing.T) {
	f := newSSOFixture(t, true)
	ctx := context.Background()
	out, err := f.signOn(t, "subject", "sso.user@example.test")
	require.NoError(t, err)
	var userID, sessionID pgtype.UUID
	require.NoError(t, userID.Scan(out.Account.ID))

	first := ChangeKeysInputs{UserID: userID, SessionID: sessionID, AuthKey: randomBytes(t, 32), KdfSalt: randomBytes(t, 16),
		KdfParams: DefaultKdfParams, WrappedAccountKey: randomBytes(t, 60), ClientAddress: "198.51.100.3"}
	account, err := f.accounts.ChangeKeys(ctx, first)
	require.NoError(t, err)
	assert.Equal(t, first.WrappedAccountKey, account.WrappedAccountKey)

	again := first
	again.WrappedAccountKey = randomBytes(t, 60)
	_, err = f.accounts.ChangeKeys(ctx, again)
	assert.ErrorIs(t, err, ErrCurrentKeyIncorrect, "a second set needs the current passphrase")

	change := again
	change.CurrentAuthKey = first.AuthKey
	change.AuthKey = randomBytes(t, 32)
	account, err = f.accounts.ChangeKeys(ctx, change)
	require.NoError(t, err)
	assert.Equal(t, change.WrappedAccountKey, account.WrappedAccountKey)

	// The SSO account's auth key never signs in by email and password.
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "sso.user@example.test", AuthKey: change.AuthKey, ClientAddress: "198.51.100.4"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)
}

func TestChangeKeys_APasswordAccountWithoutProofIsRefused(t *testing.T) {
	f := newFixture(t, false)
	out, err := f.accounts.Register(context.Background(), registration(t, "jane.doe@example.com", "198.51.100.5"))
	require.NoError(t, err)
	var userID pgtype.UUID
	require.NoError(t, userID.Scan(out.Account.ID))
	_, err = f.accounts.ChangeKeys(context.Background(), ChangeKeysInputs{UserID: userID, AuthKey: randomBytes(t, 32),
		KdfSalt: randomBytes(t, 16), KdfParams: DefaultKdfParams, WrappedAccountKey: randomBytes(t, 60), ClientAddress: "198.51.100.5"})
	assert.ErrorIs(t, err, ErrCurrentKeyIncorrect)
}
