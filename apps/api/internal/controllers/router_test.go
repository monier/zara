package controllers

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/security"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

type fixedHealth services.HealthOutputs

func (f fixedHealth) Check(context.Context) services.HealthOutputs { return services.HealthOutputs(f) }

var webApp = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html")
	_, _ = w.Write([]byte("<!doctype html><title>Zara</title>"))
})

func router(out services.HealthOutputs) http.Handler {
	return accountRouter(out, &fakeAccounts{}, &fakeSessions{})
}

func accountRouter(out services.HealthOutputs, accounts *fakeAccounts, sessions *fakeSessions) http.Handler {
	return fullRouter(out, accounts, sessions, &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings})
}

func fullRouter(out services.HealthOutputs, accounts *fakeAccounts, sessions *fakeSessions, users *fakeUserAdmin, settings *fakeSettings) http.Handler {
	return routerWith(out, accounts, sessions, users, settings, &fakeVaults{})
}

func routerWith(out services.HealthOutputs, accounts *fakeAccounts, sessions *fakeSessions, users *fakeUserAdmin, settings *fakeSettings, vaults *fakeVaults) http.Handler {
	return routerWithShares(out, accounts, sessions, users, settings, vaults, &fakeShares{})
}

// testHasher signs viewer cookies in controller tests.
var testHasher = security.NewKeyedHasher("test-secret-test-secret-test-secret!")

func routerWithShares(out services.HealthOutputs, accounts *fakeAccounts, sessions *fakeSessions, users *fakeUserAdmin, settings *fakeSettings, vaults *fakeVaults, shares *fakeShares) http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	v := validation.New()
	return NewRouter(RouterDeps{
		Logger:             logger,
		Health:             NewHealthController(fixedHealth(out), "1.2.3"),
		Auth:               NewAuthMiddleware(sessions, logger),
		Config:             NewConfigController(fakeInstance{}, logger),
		Account:            NewAuthController(accounts, v, httpx.NewClientAddressResolver("", nil), logger),
		AdminUsers:         NewAdminUsersController(users, v, logger),
		AdminSettings:      NewAdminSettingsController(settings, v, logger),
		AdminJobs:          NewAdminJobsController(&fakeJobs{}, v, logger),
		Vaults:             NewVaultsController(vaults, settings, services.NewEventHub(nil, "test", logger), v, logger).WithFiles(&fakeFiles{vaults: vaults}),
		Share:              NewShareController(shares, services.NewEventHub(nil, "test", logger), testHasher, httpx.NewClientAddressResolver("", nil), v, logger).WithFiles(&fakeFiles{vaults: vaults}),
		SSO:                NewSSOController(currentSSO, httpx.NewClientAddressResolver("", nil), logger),
		AdminOIDCProviders: NewAdminOIDCProvidersController(currentProviders, "https://zara.example/api/v1/auth/oidc/callback", v, logger),
		WebApp:             webApp,
	})
}

// currentSSO and currentProviders are the single sign-on fakes every test router uses; SSO tests
// replace them and restore them.
var (
	currentSSO       = &fakeSSO{}
	currentProviders = &fakeProviders{}
)

var healthy = services.HealthOutputs{Healthy: true, Ready: true, Dependencies: []services.DependencyStatus{{Name: "postgres", Available: true}}}

func call(h http.Handler, method, target string) (*httptest.ResponseRecorder, map[string]any) {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec, body
}

func TestHealth_AnswersInTheEnvelopeWithItsDependencies(t *testing.T) {
	rec, body := call(router(healthy), http.MethodGet, "/api/v1/health")

	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, map[string]any{
		"status":  "Success",
		"message": "OK",
		"data": map[string]any{
			"app":          "zara-api",
			"version":      "1.2.3",
			"state":        "Healthy",
			"dependencies": []any{map[string]any{"name": "postgres", "available": true}},
		},
	}, body)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, httpx.ContentSecurityPolicy, rec.Header().Get("Content-Security-Policy"))
}

func TestHealth_ReportsDegradedWhenTheDatabaseIsDown(t *testing.T) {
	rec, body := call(router(services.HealthOutputs{Dependencies: []services.DependencyStatus{{Name: "postgres"}}}), http.MethodGet, "/api/v1/health")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "Degraded", body["data"].(map[string]any)["state"])
}

func TestReady_AnswersOkOrServiceUnavailable(t *testing.T) {
	rec, body := call(router(healthy), http.MethodGet, "/api/v1/ready")
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, map[string]any{"ready": true}, body["data"])

	rec, body = call(router(services.HealthOutputs{Healthy: true}), http.MethodGet, "/api/v1/ready")
	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "SERVICE_UNAVAILABLE", body["code"])
}

func TestRouter_NeverLetsTheWebAppShadowTheAPI(t *testing.T) {
	for _, target := range []string{"/api", "/api/", "/api/v1", "/api/v1/nope", "/api/v2/health", "/api/v1/health/extra"} {
		rec, body := call(router(healthy), http.MethodGet, target)
		assert.Equal(t, http.StatusNotFound, rec.Code, target)
		assert.Equal(t, map[string]any{"status": "Error", "code": "NOT_FOUND", "message": "No such route.", "data": nil}, body, target)
		assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"), target)
	}
}

func TestRouter_RefusesAnUnsupportedMethodWithTheEnvelope(t *testing.T) {
	rec, body := call(router(healthy), http.MethodPost, "/api/v1/health")

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "METHOD_NOT_ALLOWED", body["code"])
}

func TestRouter_HandsEveryOtherPathToTheWebApp(t *testing.T) {
	for _, target := range []string{"/", "/v", "/apiary"} {
		rec, _ := call(router(healthy), http.MethodGet, target)
		assert.Equal(t, http.StatusOK, rec.Code, target)
		assert.Contains(t, rec.Body.String(), "<title>Zara</title>", target)
		assert.Equal(t, "noindex", rec.Header().Get("X-Robots-Tag"), target)
	}
}
