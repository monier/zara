package controllers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

const (
	vaultID = "1b6f2a4e-8c1d-4f3a-9e2b-7d5c6a1b2c3d"
	itemID  = "2b6f2a4e-8c1d-4f3a-9e2b-7d5c6a1b2c3d"
	// sealed40 is the base64url of 40 bytes: a sealed value (nonce, 12 bytes of ciphertext, tag).
	sealed40 = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

func vaultSessions() *fakeSessions {
	s := adminSessions()
	s.byToken["temporary"] = services.Principal{Email: "temp@example.test", Status: "active", MustChangePassword: true,
		Permissions: []string{services.PermissionGlobalReadWrite}}
	return s
}

func as(token string) map[string]string {
	return map[string]string{"Cookie": SessionCookieName + "=" + token}
}

func createVaultBody() string {
	return `{"tag":"` + key16 + `","encVaultId":"` + sealed40 + `","encName":"` + sealed40 + `","wrappedVkOwner":"` + key60 +
		`","shareSalt":"` + key16 + `","verifier":"` + key32 + `","wrappedVkShare":"` + key60 + `","encPassword":"` + sealed40 + `"}`
}

// Every owner route of this draft except the stream, with a valid body.
var vaultRoutes = []struct{ method, path, body string }{
	{http.MethodGet, "/api/v1/vaults", ""},
	{http.MethodPost, "/api/v1/vaults", createVaultBody()},
	{http.MethodGet, "/api/v1/vaults/" + vaultID, ""},
	{http.MethodPut, "/api/v1/vaults/" + vaultID, `{"encName":"` + sealed40 + `","expiresAt":"2030-01-01T00:00:00Z"}`},
	{http.MethodDelete, "/api/v1/vaults/" + vaultID, ""},
	{http.MethodGet, "/api/v1/vaults/" + vaultID + "/items/" + itemID, ""},
	{http.MethodPost, "/api/v1/vaults/" + vaultID + "/items", `{"id":"` + itemID + `","type":"text","encPayload":"` + sealed40 + `"}`},
	{http.MethodPut, "/api/v1/vaults/" + vaultID + "/items/" + itemID, `{"baseRev":1,"encPayload":"` + sealed40 + `"}`},
	{http.MethodDelete, "/api/v1/vaults/" + vaultID + "/items/" + itemID, ""},
	{http.MethodPut, "/api/v1/vaults/" + vaultID + "/items/order", `{"itemIds":["` + itemID + `"]}`},
	{http.MethodPost, "/api/v1/vaults/" + vaultID + "/items", `{"id":"` + itemID + `","type":"file","encPayload":"` + sealed40 + `","size":10,"chunkCount":1}`},
	{http.MethodPut, "/api/v1/vaults/" + vaultID + "/items/" + itemID + "/chunks/0", strings.Repeat("c", 26)},
	{http.MethodGet, "/api/v1/vaults/" + vaultID + "/items/" + itemID + "/upload", ""},
	{http.MethodPost, "/api/v1/vaults/" + vaultID + "/items/" + itemID + "/complete", ""},
	{http.MethodGet, "/api/v1/vaults/" + vaultID + "/items/" + itemID + "/chunks/0", ""},
}

func vaultRouter(vaults *fakeVaults, sessions *fakeSessions) http.Handler {
	return routerWith(healthy, &fakeAccounts{}, sessions, &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings}, vaults)
}

func TestVaults_EveryRouteNeedsAnActiveAccountWithVaultPermissions(t *testing.T) {
	for _, route := range vaultRoutes {
		for token, want := range map[string]int{"": http.StatusUnauthorized, "pending": http.StatusForbidden} {
			vaults := &fakeVaults{}
			headers := map[string]string{}
			if token != "" {
				headers = as(token)
			}
			rec, _ := send(vaultRouter(vaults, vaultSessions()), route.method, route.path, route.body, headers)
			assert.Equal(t, want, rec.Code, "%s %s as %q", route.method, route.path, token)
			assert.Zero(t, vaults.calls, "nothing reached the service")
		}
		for _, token := range []string{"standard", "admin"} {
			rec, body := send(vaultRouter(&fakeVaults{}, vaultSessions()), route.method, route.path, route.body, as(token))
			assert.Less(t, rec.Code, 300, "%s %s as %s: %v", route.method, route.path, token, body)
		}
	}
}

func TestVaults_WritesNeedTheAntiForgeryHeader(t *testing.T) {
	for _, route := range vaultRoutes {
		if route.method == http.MethodGet {
			continue
		}
		vaults := &fakeVaults{}
		headers := as("standard")
		headers[httpx.CSRFHeader] = ""
		rec, _ := send(vaultRouter(vaults, vaultSessions()), route.method, route.path, route.body, headers)
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s", route.method, route.path)
		assert.Zero(t, vaults.calls)
	}
}

// Run note (b): the server, not only the web app, holds an account with a temporary password.
func TestMustChangePassword_RefusesEveryRouteButMeKeysAndLogout(t *testing.T) {
	routes := append([]struct{ method, path, body string }{}, vaultRoutes...)
	routes = append(routes, adminRoutes...)
	routes = append(routes, struct{ method, path, body string }{http.MethodGet, "/api/v1/vaults/" + vaultID + "/events", ""})
	for _, route := range routes {
		vaults := &fakeVaults{}
		users := &fakeUserAdmin{}
		h := routerWith(healthy, &fakeAccounts{}, vaultSessions(), users, &fakeSettings{current: services.DefaultSettings}, vaults)
		rec, body := send(h, route.method, route.path, route.body, as("temporary"))
		assert.Equal(t, http.StatusForbidden, rec.Code, "%s %s", route.method, route.path)
		assert.Equal(t, CodePasswordChangeRequired, body["code"], "%s %s", route.method, route.path)
		assert.Zero(t, vaults.calls)
		assert.Empty(t, users.created.Email)
	}

	h := vaultRouter(&fakeVaults{}, vaultSessions())
	rec, _ := send(h, http.MethodGet, "/api/v1/auth/me", "", as("temporary"))
	assert.Equal(t, http.StatusOK, rec.Code)
	rec, _ = send(h, http.MethodPut, "/api/v1/auth/keys", `{"currentAuthKey":"`+key32+`",`+keyFields()+`}`, as("temporary"))
	assert.Equal(t, http.StatusOK, rec.Code)
	rec, _ = send(h, http.MethodPost, "/api/v1/auth/logout", "", as("temporary"))
	assert.Equal(t, http.StatusOK, rec.Code)
}

func TestVaults_CreatePassesOnlyCiphertextAndTheVerifier(t *testing.T) {
	vaults := &fakeVaults{}
	rec, body := send(vaultRouter(vaults, vaultSessions()), http.MethodPost, "/api/v1/vaults", createVaultBody(), as("standard"))
	require.Equal(t, http.StatusCreated, rec.Code, body)
	assert.Len(t, vaults.created.Tag, 16)
	assert.Len(t, vaults.created.Verifier, 32)
	assert.Nil(t, vaults.created.ExpiresInHours, "omitted = the default lifetime")
	vault := body["data"].(map[string]any)["vault"].(map[string]any)
	assert.NotContains(t, vault, "tag")
	assert.NotContains(t, vault, "verifierHash")
	assert.NotContains(t, vault, "wrappedVkShare")
}

func TestVaults_RefusesInvalidBodies(t *testing.T) {
	cases := map[string]struct{ method, path, body string }{
		"a short tag":           {http.MethodPost, "/api/v1/vaults", strings.Replace(createVaultBody(), key16, "AAAA", 1)},
		"an unknown field":      {http.MethodPost, "/api/v1/vaults", strings.Replace(createVaultBody(), `{`, `{"name":"plain",`, 1)},
		"a zero lifetime":       {http.MethodPost, "/api/v1/vaults", strings.Replace(createVaultBody(), `{`, `{"expiresInHours":0,`, 1)},
		"an item of other type": {http.MethodPost, "/api/v1/vaults/" + vaultID + "/items", `{"id":"` + itemID + `","type":"html","encPayload":"` + sealed40 + `"}`},
		"a payload too short":   {http.MethodPost, "/api/v1/vaults/" + vaultID + "/items", `{"id":"` + itemID + `","type":"text","encPayload":"AAAA"}`},
		"an item id not a uuid": {http.MethodPost, "/api/v1/vaults/" + vaultID + "/items", `{"id":"x","type":"text","encPayload":"` + sealed40 + `"}`},
		"no base revision":      {http.MethodPut, "/api/v1/vaults/" + vaultID + "/items/" + itemID, `{"encPayload":"` + sealed40 + `"}`},
	}
	for name, c := range cases {
		vaults := &fakeVaults{}
		rec, body := send(vaultRouter(vaults, vaultSessions()), c.method, c.path, c.body, as("standard"))
		assert.Equal(t, http.StatusBadRequest, rec.Code, "%s: %v", name, body)
		assert.Zero(t, vaults.calls, name)
	}
}

func TestVaults_LimitErrorsCarryTheValue(t *testing.T) {
	cases := []struct {
		err     *services.LimitError
		code    string
		message string
	}{
		{&services.LimitError{Kind: services.LimitTextItemBytes, Limit: 4 * services.MiB}, CodeTextTooLarge, "A text block can hold at most 4 MiB."},
		{&services.LimitError{Kind: services.LimitItemsPerVault, Limit: 100}, CodeTooManyItems, "A vault can hold at most 100 items."},
		{&services.LimitError{Kind: services.LimitVaultBytes, Limit: 10 * services.GiB}, CodeVaultTooLarge, "A vault can hold at most 10 GiB in total."},
		{&services.LimitError{Kind: services.LimitLifetime, Limit: 168}, CodeLifetimeTooLong, "A vault can last at most 168 hours after its creation."},
	}
	for _, c := range cases {
		rec, body := send(vaultRouter(&fakeVaults{err: c.err}, vaultSessions()), http.MethodPost, vaultRoutes[6].path, vaultRoutes[6].body, as("standard"))
		assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
		assert.Equal(t, c.code, body["code"])
		assert.Equal(t, c.message, body["message"])
		assert.Equal(t, map[string]any{"limit": float64(c.err.Limit)}, body["data"])
	}
}

func TestVaults_ABodyOverEveryPossibleTextLimitIsRefusedWithTheCurrentLimit(t *testing.T) {
	vaults := &fakeVaults{}
	huge := `{"id":"` + itemID + `","type":"text","encPayload":"` + strings.Repeat("A", int(MaxItemBody)) + `"}`
	rec, body := send(vaultRouter(vaults, vaultSessions()), http.MethodPost, "/api/v1/vaults/"+vaultID+"/items", huge, as("standard"))
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, CodeTextTooLarge, body["code"])
	assert.Equal(t, "A text block can hold at most 4 MiB.", body["message"])
	assert.Zero(t, vaults.calls)
}

func TestVaults_MapsServiceErrorsToTheirCodes(t *testing.T) {
	cases := map[error][2]any{
		services.ErrNotFound:          {http.StatusNotFound, httpx.CodeNotFound},
		services.ErrTagTaken:          {http.StatusConflict, CodeTagTaken},
		services.ErrRevisionConflict:  {http.StatusConflict, CodeRevisionConflict},
		services.ErrItemOrderMismatch: {http.StatusConflict, CodeItemOrderMismatch},
		services.ErrItemExists:        {http.StatusConflict, CodeItemExists},
		services.ErrExpiryInPast:      {http.StatusUnprocessableEntity, CodeExpiryInPast},
	}
	for err, want := range cases {
		rec, body := send(vaultRouter(&fakeVaults{err: err}, vaultSessions()), http.MethodPost, "/api/v1/vaults", createVaultBody(), as("standard"))
		assert.Equal(t, want[0], rec.Code, err.Error())
		assert.Equal(t, want[1], body["code"], err.Error())
	}
}

func TestVaultEvents_AnAbsentVaultIsNotFound(t *testing.T) {
	rec, body := send(vaultRouter(&fakeVaults{err: services.ErrNotFound}, vaultSessions()), http.MethodGet, "/api/v1/vaults/"+vaultID+"/events", "", as("standard"))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, httpx.CodeNotFound, body["code"])
}

func TestVaultEvents_TheStreamOpensWithHelloAndTheSeq(t *testing.T) {
	h := vaultRouter(&fakeVaults{}, vaultSessions())
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/vaults/"+vaultID+"/events", nil)
	req.Header.Set("Cookie", SessionCookieName+"=standard")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		h.ServeHTTP(rec, req)
		close(done)
	}()
	time.Sleep(100 * time.Millisecond)
	cancel()
	<-done
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/event-stream", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Body.String(), "id: 1\nevent: hello\ndata: {\"vaultId\":\""+vaultID+"\",\"seq\":1,\"type\":\"hello\"}\n\n")
}
