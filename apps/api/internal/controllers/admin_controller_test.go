package controllers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

const userID = "0b6f2a4e-8c1d-4f3a-9e2b-7d5c6a1b2c3d"

func keyFields() string {
	return `"authKey":"` + key32 + `","kdfSalt":"` + key16 + `","kdfParams":{"algorithm":"argon2id","memoryKiB":65536,"iterations":3,"parallelism":1},"wrappedAccountKey":"` + key60 + `"`
}

func adminSessions() *fakeSessions {
	return &fakeSessions{byToken: map[string]services.Principal{
		"admin":    {Email: "admin@example.test", Status: "active", Permissions: []string{services.PermissionGlobalReadWrite}},
		"standard": {Email: "jane.doe@example.com", Status: "active", Permissions: []string{services.PermissionVaultRead, services.PermissionVaultWrite}},
		"pending":  {Email: "john.doe@example.com", Status: "pending", Permissions: []string{}},
	}}
}

func asAdmin() map[string]string { return map[string]string{"Cookie": SessionCookieName + "=admin"} }

var settingsBody = `{"registration":{"autoApprove":true},"limits":{"textItemBytes":2097152,"fileBytes":1073741824,"vaultBytes":10737418240,"itemsPerVault":50},` +
	`"vault":{"defaultLifetimeHours":5,"maxLifetimeHours":24},"accounts":{"retentionDays":90}}`

// Every administration route of this draft, with a valid body.
var adminRoutes = []struct{ method, path, body string }{
	{http.MethodGet, "/api/v1/admin/users", ""},
	{http.MethodPost, "/api/v1/admin/users", `{"email":"new@example.test","role":"Standard",` + keyFields() + `}`},
	{http.MethodPut, "/api/v1/admin/users/" + userID, `{"email":"new@example.test","role":"Standard","status":"active"}`},
	{http.MethodDelete, "/api/v1/admin/users/" + userID, ""},
	{http.MethodPost, "/api/v1/admin/users/" + userID + "/approve", ""},
	{http.MethodPost, "/api/v1/admin/users/" + userID + "/reset-password", `{` + keyFields() + `}`},
	{http.MethodGet, "/api/v1/admin/settings", ""},
	{http.MethodPut, "/api/v1/admin/settings", settingsBody},
	{http.MethodGet, "/api/v1/admin/jobs", ""},
	{http.MethodPut, "/api/v1/admin/jobs/vault-retention", `{"enabled":false}`},
	{http.MethodPost, "/api/v1/admin/jobs/vault-retention/run", ""},
	{http.MethodGet, "/api/v1/admin/job-runs", ""},
	{http.MethodGet, "/api/v1/admin/job-runs/7", ""},
	{http.MethodGet, "/api/v1/admin/oidc-providers", ""},
	{http.MethodPost, "/api/v1/admin/oidc-providers", `{"name":"Company SSO","issuer":"https://id.example.com","clientId":"zara","clientSecret":"s","enabled":true}`},
	{http.MethodPut, "/api/v1/admin/oidc-providers/" + userID, `{"name":"Company SSO","issuer":"https://id.example.com","clientId":"zara","enabled":false}`},
	{http.MethodDelete, "/api/v1/admin/oidc-providers/" + userID, ""},
}

func TestAdministration_EveryRouteNeedsGlobalReadWrite(t *testing.T) {
	for _, route := range adminRoutes {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "standard": http.StatusForbidden, "pending": http.StatusForbidden} {
			users := &fakeUserAdmin{}
			settings := &fakeSettings{current: services.DefaultSettings}
			h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), users, settings)
			headers := map[string]string{}
			if token != "" {
				headers["Cookie"] = SessionCookieName + "=" + token
			}
			rec, _ := send(h, route.method, route.path, route.body, headers)
			assert.Equal(t, want, rec.Code, "%s %s as %q", route.method, route.path, token)
			assert.Empty(t, users.created.Email, "nothing reached the service")
			assert.Equal(t, services.DefaultSettings, settings.current)
		}
		rec, body := send(fullRouter(healthy, &fakeAccounts{}, adminSessions(), &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings}), route.method, route.path, route.body, asAdmin())
		assert.Less(t, rec.Code, 300, "%s %s as admin: %v", route.method, route.path, body)
	}
}

func TestAdministration_WritesNeedTheAntiForgeryHeader(t *testing.T) {
	for _, route := range adminRoutes {
		if route.method == http.MethodGet {
			continue
		}
		headers := asAdmin()
		headers[httpx.CSRFHeader] = ""
		rec, _ := send(accountRouter(healthy, &fakeAccounts{}, adminSessions()), route.method, route.path, route.body, headers)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s", route.method, route.path)
	}
}

func TestAdministration_NoAnswerCarriesKeyMaterial(t *testing.T) {
	for _, route := range adminRoutes {
		rec, _ := send(accountRouter(healthy, &fakeAccounts{}, adminSessions()), route.method, route.path, route.body, asAdmin())
		for _, field := range []string{"authKey", "authHash", "kdfSalt", "kdfParams", "wrappedAccountKey", key32, key16, key60} {
			assert.NotContains(t, rec.Body.String(), field, "%s %s", route.method, route.path)
		}
	}
}

func TestCreateUser_NormalisesTheEmailAndPassesOnlyKeyMaterial(t *testing.T) {
	users := &fakeUserAdmin{}
	h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), users, &fakeSettings{})
	rec, body := send(h, http.MethodPost, "/api/v1/admin/users", `{"email":"  New.User@Example.TEST ","role":"SuperAdmin",`+keyFields()+`}`, asAdmin())

	require.Equal(t, http.StatusCreated, rec.Code, body)
	assert.Equal(t, "new.user@example.test", users.created.Email)
	assert.Equal(t, services.RoleSuperAdmin, users.created.Role)
	assert.Len(t, users.created.Keys.AuthKey, 32)
	assert.Len(t, users.created.Keys.WrappedAccountKey, 60)
	assert.Equal(t, true, body["data"].(map[string]any)["user"].(map[string]any)["lastAdministrator"])
}

func TestAdministration_RefusesInvalidBodies(t *testing.T) {
	cases := map[string]struct{ method, path, body, code string }{
		"a password field": {http.MethodPost, "/api/v1/admin/users", `{"email":"a@example.test","role":"Standard","password":"correct horse battery",` + keyFields() + `}`, httpx.CodeBadRequest},
		"an unknown role":  {http.MethodPost, "/api/v1/admin/users", `{"email":"a@example.test","role":"Owner",` + keyFields() + `}`, httpx.CodeValidationError},
		"a short auth key": {http.MethodPost, "/api/v1/admin/users", strings.Replace(`{"email":"a@example.test","role":"Standard",`+keyFields()+`}`, key32, key16, 1), httpx.CodeValidationError},
		"status pending":   {http.MethodPut, "/api/v1/admin/users/" + userID, `{"email":"a@example.test","role":"Standard","status":"pending"}`, httpx.CodeValidationError},
		"missing email":    {http.MethodPut, "/api/v1/admin/users/" + userID, `{"role":"Standard","status":"active"}`, httpx.CodeValidationError},
		"weaker kdf reset": {http.MethodPost, "/api/v1/admin/users/" + userID + "/reset-password", strings.Replace(`{`+keyFields()+`}`, "65536", "1024", 1), httpx.CodeValidationError},
		"169 hours":        {http.MethodPut, "/api/v1/admin/settings", strings.Replace(settingsBody, `"maxLifetimeHours":24`, `"maxLifetimeHours":169`, 1), httpx.CodeValidationError},
		"no autoApprove":   {http.MethodPut, "/api/v1/admin/settings", strings.Replace(settingsBody, `"autoApprove":true`, ``, 1), httpx.CodeValidationError},
		"unknown setting":  {http.MethodPut, "/api/v1/admin/settings", strings.Replace(settingsBody, `"retentionDays":90`, `"retentionDays":90,"instanceSalt":"x"`, 1), httpx.CodeBadRequest},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rec, body := send(accountRouter(healthy, &fakeAccounts{}, adminSessions()), tc.method, tc.path, tc.body, asAdmin())
			assert.Equal(t, http.StatusBadRequest, rec.Code, body)
			assert.Equal(t, tc.code, body["code"])
		})
	}
}

func TestAdministration_AnIdThatIsNotAUuidIsNotFound(t *testing.T) {
	rec, body := send(accountRouter(healthy, &fakeAccounts{}, adminSessions()), http.MethodDelete, "/api/v1/admin/users/not-a-uuid", "", asAdmin())
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, httpx.CodeNotFound, body["code"])
}

func TestAdministration_MapsGuardsToTheirCodes(t *testing.T) {
	cases := map[error]struct {
		status int
		code   string
	}{
		services.ErrLastAdministrator:  {http.StatusConflict, CodeLastAdministrator},
		services.ErrSelfAction:         {http.StatusConflict, CodeOwnAccount},
		services.ErrNotPending:         {http.StatusConflict, CodeNotPending},
		services.ErrAccountPending:     {http.StatusConflict, CodeAccountPending},
		services.ErrNotPasswordAccount: {http.StatusConflict, CodeNotPasswordAccount},
		services.ErrEmailTaken:         {http.StatusConflict, CodeEmailTaken},
		services.ErrNotFound:           {http.StatusNotFound, httpx.CodeNotFound},
	}
	for err, want := range cases {
		h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), &fakeUserAdmin{err: err}, &fakeSettings{})
		rec, body := send(h, http.MethodDelete, "/api/v1/admin/users/"+userID, "", asAdmin())
		assert.Equal(t, want.status, rec.Code, err.Error())
		assert.Equal(t, want.code, body["code"], err.Error())
	}
}

func TestSettings_RoundTripTheWholeObject(t *testing.T) {
	settings := &fakeSettings{current: services.DefaultSettings}
	h := fullRouter(healthy, &fakeAccounts{}, adminSessions(), &fakeUserAdmin{}, settings)

	rec, body := send(h, http.MethodGet, "/api/v1/admin/settings", "", asAdmin())
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, map[string]any{
		"registration": map[string]any{"autoApprove": false},
		"limits":       map[string]any{"textItemBytes": 4194304.0, "fileBytes": 2147483648.0, "vaultBytes": 10737418240.0, "itemsPerVault": 100.0},
		"vault":        map[string]any{"defaultLifetimeHours": 5.0, "maxLifetimeHours": 168.0},
		"accounts":     map[string]any{"retentionDays": 90.0},
	}, body["data"])

	rec, body = send(h, http.MethodPut, "/api/v1/admin/settings", settingsBody, asAdmin())
	require.Equal(t, http.StatusOK, rec.Code, body)
	assert.True(t, settings.current.AutoApprove)
	assert.Equal(t, int64(24), settings.current.MaxLifetimeHours)
	assert.Equal(t, int64(50), settings.current.ItemsPerVault)
}
