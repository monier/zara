package controllers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

const (
	key32 = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	key16 = "AAAAAAAAAAAAAAAAAAAAAA"
)

var key60 = strings.Repeat("A", 80)

func registerBody(email string, memory int) string {
	return `{"email":"` + email + `","authKey":"` + key32 + `","kdfSalt":"` + key16 + `","kdfParams":{"algorithm":"argon2id","memoryKiB":` +
		jsonInt(memory) + `,"iterations":3,"parallelism":1},"wrappedAccountKey":"` + key60 + `"}`
}

func jsonInt(n int) string { b, _ := json.Marshal(n); return string(b) }

func send(h http.Handler, method, target, body string, headers map[string]string) (*httptest.ResponseRecorder, map[string]any) {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set(httpx.CSRFHeader, "1")
	for k, v := range headers {
		if v == "" {
			req.Header.Del(k)
		} else {
			req.Header.Set(k, v)
		}
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func sessionsWith(token string, permissions ...string) *fakeSessions {
	return &fakeSessions{byToken: map[string]services.Principal{token: {Email: "x@example.test", Status: "active", Permissions: permissions}}}
}

func TestConfig_IsPublicAndServesTheDefaults(t *testing.T) {
	rec, body := call(router(healthy), http.MethodGet, "/api/v1/config")

	require.Equal(t, http.StatusOK, rec.Code)
	data := body["data"].(map[string]any)
	assert.Equal(t, map[string]any{"algorithm": "argon2id", "memoryKiB": 65536.0, "iterations": 3.0, "parallelism": 1.0}, data["kdfParams"])
	assert.Equal(t, []any{}, data["ssoProviders"])
	assert.Equal(t, false, data["hasAccounts"])
}

func TestRegister_SetsAHardenedPersistentSessionCookie(t *testing.T) {
	accounts := &fakeAccounts{}
	rec, body := send(accountRouter(healthy, accounts, sessionsWith("t")), http.MethodPost, "/api/v1/auth/register", registerBody("  Jane.Doe@Example.COM ", 65536), nil)

	require.Equal(t, http.StatusCreated, rec.Code, body)
	assert.Equal(t, "jane.doe@example.com", accounts.lastEmail, "email is trimmed and lower-cased")
	cookies := rec.Result().Cookies()
	require.Len(t, cookies, 1)
	c := cookies[0]
	assert.Equal(t, SessionCookieName, c.Name)
	assert.Equal(t, "new-token", c.Value)
	assert.True(t, c.HttpOnly)
	assert.True(t, c.Secure)
	assert.Equal(t, http.SameSiteLaxMode, c.SameSite)
	assert.Equal(t, "/api", c.Path)
	assert.InDelta(t, services.SessionLifetime.Seconds(), float64(c.MaxAge), 5)
	assert.Equal(t, "active", body["data"].(map[string]any)["account"].(map[string]any)["status"])
}

func TestRegister_RefusesInvalidPayloads(t *testing.T) {
	h := router(healthy)
	cases := map[string]struct {
		body string
		code string
	}{
		"weaker kdf":     {registerBody("a@example.com", 1024), httpx.CodeValidationError},
		"bad email":      {registerBody("not-an-email", 65536), httpx.CodeValidationError},
		"unknown field":  {`{"email":"a@example.com","password":"correct horse battery"}`, httpx.CodeBadRequest},
		"not json":       {`nope`, httpx.CodeBadRequest},
		"short auth key": {strings.Replace(registerBody("a@example.com", 65536), key32, key16, 1), httpx.CodeValidationError},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec, body := send(h, http.MethodPost, "/api/v1/auth/register", tc.body, nil)
			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, tc.code, body["code"])
		})
	}
}

func TestWrites_NeedTheAntiForgeryHeader(t *testing.T) {
	rec, body := send(router(healthy), http.MethodPost, "/api/v1/auth/login", `{"email":"a@example.com","authKey":"`+key32+`"}`, map[string]string{httpx.CSRFHeader: ""})
	assert.Equal(t, http.StatusForbidden, rec.Code)
	assert.Equal(t, httpx.CodeForbidden, body["code"])
}

func TestLogin_MapsServiceFailuresToUniformAnswers(t *testing.T) {
	cases := map[error]struct {
		status int
		code   string
	}{
		services.ErrInvalidCredentials: {http.StatusUnauthorized, CodeInvalidCredentials},
		services.ErrRateLimited:        {http.StatusTooManyRequests, httpx.CodeTooManyRequests},
	}
	for err, want := range cases {
		rec, body := send(accountRouter(healthy, &fakeAccounts{err: err}, sessionsWith("t")), http.MethodPost, "/api/v1/auth/login", `{"email":"a@example.com","authKey":"`+key32+`"}`, nil)
		assert.Equal(t, want.status, rec.Code)
		assert.Equal(t, want.code, body["code"])
		assert.Empty(t, rec.Result().Cookies())
	}
	_, body := send(accountRouter(healthy, &fakeAccounts{err: services.ErrInvalidCredentials}, sessionsWith("t")), http.MethodPost, "/api/v1/auth/login", `{"email":"a@example.com","authKey":"`+key32+`"}`, nil)
	assert.Equal(t, messageInvalidCredentials, body["message"])
}

func TestMe_NeedsASession(t *testing.T) {
	h := accountRouter(healthy, &fakeAccounts{}, sessionsWith("good"))

	rec, body := send(h, http.MethodGet, "/api/v1/auth/me", "", nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, httpx.CodeUnauthorized, body["code"])

	rec, _ = send(h, http.MethodGet, "/api/v1/auth/me", "", map[string]string{"Cookie": SessionCookieName + "=forged"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge, "an unknown cookie is cleared")

	rec, body = send(h, http.MethodGet, "/api/v1/auth/me", "", map[string]string{"Cookie": SessionCookieName + "=good"})
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "admin@example.test", body["data"].(map[string]any)["account"].(map[string]any)["email"])
}

func TestAdministration_NeedsGlobalReadWrite(t *testing.T) {
	sessions := &fakeSessions{byToken: map[string]services.Principal{
		"standard": {Permissions: []string{services.PermissionVaultRead, services.PermissionVaultWrite}},
		"pending":  {Permissions: []string{}},
		"admin":    {Permissions: []string{services.PermissionGlobalReadWrite}},
	}}
	h := accountRouter(healthy, &fakeAccounts{}, sessions)

	for token, want := range map[string]int{"": http.StatusUnauthorized, "standard": http.StatusForbidden, "pending": http.StatusForbidden, "admin": http.StatusOK} {
		headers := map[string]string{}
		if token != "" {
			headers["Cookie"] = SessionCookieName + "=" + token
		}
		rec, _ := send(h, http.MethodGet, "/api/v1/admin/users", "", headers)
		assert.Equal(t, want, rec.Code, token)
	}
	rec, _ := send(h, http.MethodGet, "/api/v1/admin/users?status=bogus", "", map[string]string{"Cookie": SessionCookieName + "=admin"})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestLogout_EndsTheSessionAndClearsTheCookie(t *testing.T) {
	accounts := &fakeAccounts{}
	rec, _ := send(accountRouter(healthy, accounts, sessionsWith("good")), http.MethodPost, "/api/v1/auth/logout", "", map[string]string{"Cookie": SessionCookieName + "=good"})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.True(t, accounts.signedOut)
	require.Len(t, rec.Result().Cookies(), 1)
	assert.Equal(t, -1, rec.Result().Cookies()[0].MaxAge)
}

func TestHasPermission_GlobalReadWritePassesEveryCheck(t *testing.T) {
	assert.True(t, services.HasPermission([]string{services.PermissionGlobalReadWrite}, services.PermissionVaultWrite))
	assert.True(t, services.HasPermission([]string{services.PermissionVaultRead}, services.PermissionVaultRead))
	assert.False(t, services.HasPermission([]string{services.PermissionVaultRead, services.PermissionVaultWrite}, services.PermissionGlobalReadWrite))
	assert.False(t, services.HasPermission(nil, services.PermissionVaultRead))
}
