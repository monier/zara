package controllers

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/services"
)

// fakeSSO records what reached it and answers err when set.
type fakeSSO struct {
	err      error
	callback services.SSOCallback
	provider string
}

func (f *fakeSSO) RedirectURI() string { return "https://zara.example/api/v1/auth/oidc/callback" }
func (f *fakeSSO) Start(_ context.Context, providerID, _ string) (services.SSOStart, error) {
	f.provider = providerID
	if f.err != nil {
		return services.SSOStart{}, f.err
	}
	return services.SSOStart{AuthURL: "https://id.example.com/authorize?state=s", Binding: "binding-value"}, nil
}
func (f *fakeSSO) Complete(_ context.Context, in services.SSOCallback) (services.SignInOutputs, error) {
	f.callback = in
	if f.err != nil {
		return services.SignInOutputs{}, f.err
	}
	return services.SignInOutputs{Account: account, Session: services.Session{Token: "sso-token", ExpiresAt: time.Now().Add(time.Hour)}}, nil
}

// fakeProviders keeps providers in memory; the stored secret is kept to prove it is never echoed.
type fakeProviders struct {
	err     error
	secrets []string
	list    []services.OIDCProvider
}

func (f *fakeProviders) List(context.Context) ([]services.OIDCProvider, error) { return f.list, f.err }
func (f *fakeProviders) Enabled(context.Context) ([]services.OIDCProviderSummary, error) {
	return nil, f.err
}
func (f *fakeProviders) Create(_ context.Context, _ pgtype.UUID, in services.OIDCProviderInputs) (services.OIDCProvider, error) {
	if in.ClientSecret != nil {
		f.secrets = append(f.secrets, *in.ClientSecret)
	}
	p := services.OIDCProvider{ID: userID, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID, ClientSecretSet: in.ClientSecret != nil, Enabled: in.Enabled}
	f.list = append(f.list, p)
	return p, f.err
}
func (f *fakeProviders) Update(_ context.Context, _ pgtype.UUID, _ pgtype.UUID, in services.OIDCProviderInputs) (services.OIDCProvider, error) {
	if in.ClientSecret != nil {
		f.secrets = append(f.secrets, *in.ClientSecret)
	}
	return services.OIDCProvider{ID: userID, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID, ClientSecretSet: true, Enabled: in.Enabled}, f.err
}
func (f *fakeProviders) Delete(context.Context, pgtype.UUID) error { return f.err }

func withSSO(t *testing.T, sso *fakeSSO, providers *fakeProviders) {
	t.Helper()
	previousSSO, previousProviders := currentSSO, currentProviders
	currentSSO, currentProviders = sso, providers
	t.Cleanup(func() { currentSSO, currentProviders = previousSSO, previousProviders })
}

func TestSSOStart_RedirectsToTheProviderWithAScopedBindingCookie(t *testing.T) {
	sso := &fakeSSO{}
	withSSO(t, sso, &fakeProviders{})
	rec, _ := call(router(healthy), http.MethodGet, "/api/v1/auth/oidc/"+userID+"/start")

	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "https://id.example.com/authorize?state=s", rec.Header().Get("Location"))
	assert.Equal(t, userID, sso.provider)
	binding := cookieNamed(rec, SSOBindingCookieName)
	require.NotNil(t, binding)
	assert.Equal(t, "binding-value", binding.Value)
	assert.Equal(t, "/api/v1/auth/oidc", binding.Path)
	assert.True(t, binding.HttpOnly)
	assert.True(t, binding.Secure)
	assert.Equal(t, http.SameSiteLaxMode, binding.SameSite)
}

func TestSSOStart_FailuresReturnToTheSignInScreen(t *testing.T) {
	for err, want := range map[error]string{
		&services.SSORefusal{Reason: "provider disabled"}: "/signin?sso=failed",
		services.ErrRateLimited:                           "/signin?sso=limited",
	} {
		withSSO(t, &fakeSSO{err: err}, &fakeProviders{})
		rec, _ := call(router(healthy), http.MethodGet, "/api/v1/auth/oidc/"+userID+"/start")
		assert.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, want, rec.Header().Get("Location"))
		assert.Nil(t, cookieNamed(rec, SSOBindingCookieName))
	}
}

func TestSSOCallback_SetsTheSessionAndReturnsToTheApp(t *testing.T) {
	sso := &fakeSSO{}
	withSSO(t, sso, &fakeProviders{})
	rec, _ := send(router(healthy), http.MethodGet, "/api/v1/auth/oidc/callback?state=st&code=cd", "",
		map[string]string{"Cookie": SSOBindingCookieName + "=binding-value"})

	require.Equal(t, http.StatusFound, rec.Code)
	assert.Equal(t, "/", rec.Header().Get("Location"), "always this origin's own path")
	assert.Equal(t, services.SSOCallback{State: "st", Code: "cd", Binding: "binding-value", ClientAddress: "192.0.2.1"}, sso.callback)
	session := cookieNamed(rec, SessionCookieName)
	require.NotNil(t, session)
	assert.Equal(t, "sso-token", session.Value)
	cleared := cookieNamed(rec, SSOBindingCookieName)
	require.NotNil(t, cleared)
	assert.Equal(t, -1, cleared.MaxAge)
}

func TestSSOCallback_RefusalsSetNoSession(t *testing.T) {
	for _, err := range []error{&services.SSORefusal{Reason: "nonce mismatch"}, services.ErrInvalidCredentials} {
		withSSO(t, &fakeSSO{err: err}, &fakeProviders{})
		rec, _ := call(router(healthy), http.MethodGet, "/api/v1/auth/oidc/callback?state=st&code=cd&next=https://evil.example")
		assert.Equal(t, http.StatusFound, rec.Code)
		assert.Equal(t, "/signin?sso=failed", rec.Header().Get("Location"))
		assert.Nil(t, cookieNamed(rec, SessionCookieName))
	}
}

func TestAdminProviders_NeverEchoTheClientSecret(t *testing.T) {
	providers := &fakeProviders{}
	withSSO(t, &fakeSSO{}, providers)
	h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings})
	headers := map[string]string{"Cookie": SessionCookieName + "=admin", "X-Zara-Csrf": "1", "Content-Type": "application/json"}

	rec, body := send(h, http.MethodPost, "/api/v1/admin/oidc-providers",
		`{"name":"Company SSO","issuer":"https://id.example.com","clientId":"zara","clientSecret":"very-secret-value","enabled":true}`, headers)
	require.Equal(t, http.StatusCreated, rec.Code, rec.Body.String())
	assert.Equal(t, []string{"very-secret-value"}, providers.secrets)
	assert.NotContains(t, rec.Body.String(), "very-secret-value")
	assert.Equal(t, true, body["data"].(map[string]any)["provider"].(map[string]any)["clientSecretSet"])

	rec, body = send(h, http.MethodGet, "/api/v1/admin/oidc-providers", "", headers)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), "very-secret-value")
	assert.Equal(t, "https://zara.example/api/v1/auth/oidc/callback", body["data"].(map[string]any)["redirectUri"])

	rec, _ = send(h, http.MethodPut, "/api/v1/admin/oidc-providers/"+userID,
		`{"name":"Company SSO","issuer":"https://id.example.com","clientId":"zara","enabled":false}`, headers)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Len(t, providers.secrets, 1, "an omitted secret is kept, not replaced")
}

func TestAdminProviders_MapErrors(t *testing.T) {
	for err, want := range map[error]struct {
		status int
		code   string
	}{
		services.ErrProviderInUse: {http.StatusConflict, CodeProviderInUse},
		services.ErrNotFound:      {http.StatusNotFound, "NOT_FOUND"},
		&wrapped{services.ErrInvalidProvider, "issuer must use https"}: {http.StatusBadRequest, "VALIDATION_ERROR"},
	} {
		withSSO(t, &fakeSSO{}, &fakeProviders{err: err})
		h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings})
		rec, body := send(h, http.MethodDelete, "/api/v1/admin/oidc-providers/"+userID, "", map[string]string{"Cookie": SessionCookieName + "=admin", "X-Zara-Csrf": "1"})
		assert.Equal(t, want.status, rec.Code)
		assert.Equal(t, want.code, body["code"])
		if want.code == "VALIDATION_ERROR" {
			assert.True(t, strings.HasPrefix(body["message"].(string), "Issuer must use https"))
		}
	}
}

type wrapped struct {
	target  error
	message string
}

func (w *wrapped) Error() string { return w.target.Error() + ": " + w.message }
func (w *wrapped) Unwrap() error { return w.target }

func TestSetKeys_AcceptsAFirstPassphraseWithoutTheCurrentKeyAndMapsKeysAlreadySet(t *testing.T) {
	body := `{` + keyFields() + `}`
	sessions := sessionsWith("tok", services.PermissionVaultRead)
	headers := map[string]string{"Cookie": SessionCookieName + "=tok", "Content-Type": "application/json"}

	rec, _ := send(accountRouter(healthy, &fakeAccounts{}, sessions), http.MethodPut, "/api/v1/auth/keys", body, headers)
	assert.Equal(t, http.StatusOK, rec.Code, rec.Body.String())

	rec, out := send(accountRouter(healthy, &fakeAccounts{err: services.ErrKeysAlreadySet}, sessions), http.MethodPut, "/api/v1/auth/keys", body, headers)
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, CodeKeysAlreadySet, out["code"])

	rec, _ = send(accountRouter(healthy, &fakeAccounts{}, sessions), http.MethodPut, "/api/v1/auth/keys",
		`{"currentAuthKey":"short",`+keyFields()+`}`, headers)
	assert.Equal(t, http.StatusBadRequest, rec.Code, "a present currentAuthKey must still be 32 bytes")
}
