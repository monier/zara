package controllers

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// tagText is a canonical base64url tag of 16 bytes.
const tagText = "AQIDBAUGBwgJCgsMDQ4PEA"

func shareRouter(shares *fakeShares, vaults *fakeVaults) http.Handler {
	return routerWithShares(healthy, &fakeAccounts{}, vaultSessions(), &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings}, vaults, shares)
}

func cookieNamed(rec *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range rec.Result().Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

var viewerID = pgtype.UUID{Bytes: [16]byte{9, 8, 7, 6, 5, 4, 3, 2, 1, 0, 1, 2, 3, 4, 5, 6}, Valid: true}

func TestShare_HelloIssuesASignedViewerCookieAndAnswersUnknownTagsWith404(t *testing.T) {
	retry := time.Unix(1000, 0)
	shares := &fakeShares{hello: services.HelloOutputs{ViewerID: viewerID, Issued: true, Found: true, ShareSalt: make([]byte, 16), PwEpoch: 2,
		State: services.AttemptState{AttemptsLeft: 2, RetryAt: &retry, Now: retry.Add(-12 * time.Second)}}}
	rec, body := send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/hello", "", nil)
	require.Equal(t, http.StatusOK, rec.Code, body)
	data := body["data"].(map[string]any)
	assert.Equal(t, float64(2), data["pwEpoch"])
	assert.Equal(t, float64(2), data["attemptsLeft"])
	assert.Equal(t, float64(12), data["retryInSeconds"])

	cookie := cookieNamed(rec, ViewerCookieName)
	require.NotNil(t, cookie)
	assert.True(t, cookie.HttpOnly)
	assert.True(t, cookie.Secure)
	assert.Equal(t, "/api/v1/share", cookie.Path)
	assert.Equal(t, 400*24*3600, cookie.MaxAge)

	// The signed cookie is read back; a tampered one is ignored.
	shares.hello.Issued = false
	send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/hello", "", map[string]string{"Cookie": ViewerCookieName + "=" + cookie.Value})
	assert.Equal(t, viewerID, shares.helloIn.ViewerID)
	send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/hello", "", map[string]string{"Cookie": ViewerCookieName + "=" + cookie.Value[:len(cookie.Value)-2] + "AA"})
	assert.False(t, shares.helloIn.ViewerID.Valid)

	shares.hello = services.HelloOutputs{Found: false}
	rec, body = send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/hello", "", nil)
	assert.Equal(t, http.StatusNotFound, rec.Code)
	malformed, malformedBody := send(shareRouter(&fakeShares{}, &fakeVaults{}), http.MethodPost, "/api/v1/share/not-a-tag/hello", "", nil)
	assert.Equal(t, http.StatusNotFound, malformed.Code)
	assert.Equal(t, body["message"], malformedBody["message"])
}

func TestShare_WritesNeedTheAntiForgeryHeader(t *testing.T) {
	for _, path := range []string{"/hello", "/unlock"} {
		shares := &fakeShares{}
		rec, _ := send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+path, `{"pwEpoch":1,"verifier":"`+key32+`"}`,
			map[string]string{httpx.CSRFHeader: ""})
		assert.Equal(t, http.StatusForbidden, rec.Code, path)
		assert.Nil(t, shares.helloIn)
		assert.Nil(t, shares.unlockIn)
	}
}

func TestShare_UnlockSetsASessionCookieScopedToTheVault(t *testing.T) {
	shares := &fakeShares{unlock: services.UnlockOutputs{Token: "tok", ExpiresAt: time.Now().Add(time.Hour), WrappedVKShare: make([]byte, 60), ShareSalt: make([]byte, 16), PwEpoch: 1}}
	rec, body := send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/unlock", `{"pwEpoch":1,"verifier":"`+key32+`"}`,
		map[string]string{"Cookie": ViewerCookieName + "=" + signViewerID(testHasher, viewerID)})
	require.Equal(t, http.StatusOK, rec.Code, body)
	assert.Equal(t, viewerID, shares.unlockIn.ViewerID)
	assert.Len(t, shares.unlockIn.Verifier, 32)
	cookie := cookieNamed(rec, ShareSessionCookieName)
	require.NotNil(t, cookie)
	assert.Equal(t, "/api/v1/share/"+tagText, cookie.Path)
	assert.True(t, cookie.HttpOnly)
	assert.Greater(t, cookie.MaxAge, 3500)
	assert.NotContains(t, rec.Body.String(), "tok", "the token travels in the cookie only")

	// A verifier that is not base64url reaches the rules as a (counted) wrong password.
	send(shareRouter(shares, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/unlock", `{"pwEpoch":1,"verifier":"%%%"}`, nil)
	assert.Nil(t, shares.unlockIn.Verifier)
}

func TestShare_AttemptAnswersCarryTheViewersState(t *testing.T) {
	now := time.Unix(5000, 0)
	retry, locked := now.Add(30*time.Second), now.Add(24*time.Hour)
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{&services.AttemptError{Kind: services.AttemptWrong, State: services.AttemptState{AttemptsLeft: 2, RetryAt: &retry, Now: now}}, http.StatusUnauthorized, CodeWrongPassword},
		{&services.AttemptError{Kind: services.AttemptWait, State: services.AttemptState{AttemptsLeft: 2, RetryAt: &retry, Now: now}}, http.StatusTooManyRequests, CodeShareWait},
		{&services.AttemptError{Kind: services.AttemptLocked, State: services.AttemptState{LockedUntil: &locked, Now: now}}, http.StatusTooManyRequests, CodeShareLocked},
		{services.ErrSharePaused, http.StatusConflict, CodeSharePaused},
		{services.ErrViewerRequired, http.StatusBadRequest, CodeViewerRequired},
		{services.ErrNotFound, http.StatusNotFound, httpx.CodeNotFound},
		{services.ErrRateLimited, http.StatusTooManyRequests, httpx.CodeTooManyRequests},
	}
	for _, c := range cases {
		rec, body := send(shareRouter(&fakeShares{err: c.err}, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/unlock", `{"pwEpoch":1,"verifier":"`+key32+`"}`, nil)
		assert.Equal(t, c.status, rec.Code, c.code)
		assert.Equal(t, c.code, body["code"])
		assert.Nil(t, cookieNamed(rec, ShareSessionCookieName))
	}
	_, body := send(shareRouter(&fakeShares{err: cases[2].err}, &fakeVaults{}), http.MethodPost, "/api/v1/share/"+tagText+"/unlock", `{"pwEpoch":1,"verifier":"`+key32+`"}`, nil)
	assert.Equal(t, float64(24*3600), body["data"].(map[string]any)["lockedForSeconds"])
}

func TestShare_ReadingNeedsAViewerSessionAndOwnerRoutesRefuseOne(t *testing.T) {
	shares := &fakeShares{}
	rec, _ := send(shareRouter(shares, &fakeVaults{}), http.MethodGet, "/api/v1/share/"+tagText, "", nil)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	shares.sessionOK = true
	rec, body := send(shareRouter(shares, &fakeVaults{}), http.MethodGet, "/api/v1/share/"+tagText, "", map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
	require.Equal(t, http.StatusOK, rec.Code, body)
	assert.Equal(t, "tok", shares.token)
	rec, _ = send(shareRouter(shares, &fakeVaults{}), http.MethodGet, "/api/v1/share/"+tagText+"/items/"+itemID, "", map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
	assert.Equal(t, http.StatusOK, rec.Code)

	// A viewer session is no account: every owner route refuses it, writes included.
	viewerCookies := map[string]string{"Cookie": ShareSessionCookieName + "=tok; " + ViewerCookieName + "=" + signViewerID(testHasher, viewerID)}
	routes := append(vaultRoutes, struct{ method, path, body string }{http.MethodPost, "/api/v1/vaults/" + vaultID + "/rotate", rotateBody(1)},
		struct{ method, path, body string }{http.MethodPost, "/api/v1/vaults/" + vaultID + "/ack", `{"kind":"attempts"}`})
	for _, route := range routes {
		vaults := &fakeVaults{}
		rec, _ := send(shareRouter(shares, vaults), route.method, route.path, route.body, viewerCookies)
		assert.Equal(t, http.StatusUnauthorized, rec.Code, "%s %s", route.method, route.path)
		assert.Zero(t, vaults.calls)
		assert.Nil(t, vaults.rotated)
	}
	// There is no viewer route that writes content.
	for _, method := range []string{http.MethodPut, http.MethodDelete, http.MethodPost} {
		rec, _ := send(shareRouter(shares, &fakeVaults{}), method, "/api/v1/share/"+tagText+"/items/"+itemID, `{}`, viewerCookies)
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
	}
}

func rotateBody(epoch int) string {
	return `{"pwEpoch":` + jsonInt(epoch) + `,"shareSalt":"` + key16 + `","verifier":"` + key32 + `","wrappedVkShare":"` + key60 + `","encPassword":"` + sealed40 + `"}`
}

func TestVaults_RotateAndAckReachTheServiceForTheOwner(t *testing.T) {
	vaults := &fakeVaults{}
	rec, body := send(vaultRouter(vaults, vaultSessions()), http.MethodPost, "/api/v1/vaults/"+vaultID+"/rotate", rotateBody(3), as("standard"))
	require.Equal(t, http.StatusOK, rec.Code, body)
	require.NotNil(t, vaults.rotated)
	assert.Equal(t, int32(3), vaults.rotated.BasePwEpoch)
	assert.Len(t, vaults.rotated.Verifier, 32)

	rec, _ = send(vaultRouter(vaults, vaultSessions()), http.MethodPost, "/api/v1/vaults/"+vaultID+"/ack", `{"kind":"autoRotation"}`, as("standard"))
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, services.AckAutoRotation, vaults.acked)
	rec, _ = send(vaultRouter(vaults, vaultSessions()), http.MethodPost, "/api/v1/vaults/"+vaultID+"/ack", `{"kind":"everything"}`, as("standard"))
	assert.Equal(t, http.StatusBadRequest, rec.Code)

	rec, body = send(vaultRouter(&fakeVaults{err: services.ErrRotationConflict}, vaultSessions()), http.MethodPost, "/api/v1/vaults/"+vaultID+"/rotate", rotateBody(1), as("standard"))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, CodeRotationConflict, body["code"])
}

func TestShare_TheRequestLogNeverHoldsTheTag(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))
	handler := httpx.RequestLogger(logger)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for _, path := range []string{"/api/v1/share/" + tagText + "/hello", "/api/v1/share/" + tagText, "/api/v1/share/" + tagText + "/events"} {
		handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"verifier":"secret-verifier"}`)))
	}
	assert.NotContains(t, buf.String(), tagText)
	assert.NotContains(t, buf.String(), "secret-verifier")
	assert.Contains(t, buf.String(), `/api/v1/share/{tag}/hello`)
}
