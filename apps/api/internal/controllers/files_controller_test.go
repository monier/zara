package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

func filesRouter(vaults *fakeVaults, shares *fakeShares) http.Handler {
	return routerWithShares(healthy, &fakeAccounts{}, vaultSessions(), &fakeUserAdmin{}, &fakeSettings{current: services.DefaultSettings}, vaults, shares)
}

var chunkPath = "/api/v1/vaults/" + vaultID + "/items/" + itemID + "/chunks/0"

func TestFiles_AFileItemDeclaresItsSizeAndChunkCount(t *testing.T) {
	path := "/api/v1/vaults/" + vaultID + "/items"
	rec, body := send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodPost, path,
		`{"id":"`+itemID+`","type":"file","encPayload":"`+sealed40+`"}`, as("standard"))
	assert.Equal(t, http.StatusBadRequest, rec.Code, body)
	rec, body = send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodPost, path,
		`{"id":"`+itemID+`","type":"file","encPayload":"`+sealed40+`","size":-1,"chunkCount":1}`, as("standard"))
	assert.Equal(t, http.StatusBadRequest, rec.Code, body)

	limited := &fakeVaults{err: &services.LimitError{Kind: services.LimitFileBytes, Limit: services.HardMaxFileBytes}}
	rec, body = send(filesRouter(limited, &fakeShares{}), http.MethodPost, path,
		`{"id":"`+itemID+`","type":"file","encPayload":"`+sealed40+`","size":2147483649,"chunkCount":513}`, as("standard"))
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, CodeFileTooLarge, body["code"])
	assert.Equal(t, "A file can be at most 2 GiB.", body["message"])
	assert.Equal(t, float64(services.HardMaxFileBytes), body["data"].(map[string]any)["limit"])
}

func TestFiles_AChunkIsRawCiphertextOfItsExactLength(t *testing.T) {
	// A declared length that differs is refused before the body is read.
	req := httptest.NewRequest(http.MethodPut, chunkPath, strings.NewReader(strings.Repeat("c", 25)))
	req.Header.Set(httpx.CSRFHeader, "1")
	req.Header.Set("Cookie", SessionCookieName+"=standard")
	rec := httptest.NewRecorder()
	filesRouter(&fakeVaults{}, &fakeShares{}).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Contains(t, rec.Body.String(), CodeChunkSize)

	// A body longer than the slot is cut at slot+1 and refused.
	req = httptest.NewRequest(http.MethodPut, chunkPath, strings.NewReader(strings.Repeat("c", 4096)))
	req.ContentLength = -1
	req.Header.Set(httpx.CSRFHeader, "1")
	req.Header.Set("Cookie", SessionCookieName+"=standard")
	rec = httptest.NewRecorder()
	filesRouter(&fakeVaults{}, &fakeShares{}).ServeHTTP(rec, req)
	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)

	rec, body := send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodPut, chunkPath, strings.Repeat("c", 26), as("standard"))
	require.Equal(t, http.StatusOK, rec.Code, body)
	assert.Equal(t, []any{float64(0)}, body["data"].(map[string]any)["upload"].(map[string]any)["received"])

	for _, bad := range []string{"-1", "01", "x", "99999999999"} {
		rec, _ = send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodPut, strings.Replace(chunkPath, "/0", "/"+bad, 1), "c", as("standard"))
		assert.Equal(t, http.StatusNotFound, rec.Code, bad)
	}
}

func TestFiles_DownloadsAreOpaqueBytes(t *testing.T) {
	rec, _ := send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodGet, chunkPath, "", as("standard"))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/octet-stream", rec.Header().Get("Content-Type"))
	assert.Equal(t, "10", rec.Header().Get("Content-Length"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "ciphertext", rec.Body.String())

	rec, body := send(filesRouter(&fakeVaults{err: services.ErrFileNotReady}, &fakeShares{}), http.MethodGet, chunkPath, "", as("standard"))
	assert.Equal(t, http.StatusConflict, rec.Code)
	assert.Equal(t, CodeFileNotReady, body["code"])
}

func TestFiles_AViewerReadsChunksWithItsSessionAndWritesNone(t *testing.T) {
	path := "/api/v1/share/" + tagText + "/items/" + itemID + "/chunks/0"
	rec, _ := send(filesRouter(&fakeVaults{}, &fakeShares{}), http.MethodGet, path, "", map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "no session")

	shares := &fakeShares{sessionOK: true}
	rec, _ = send(filesRouter(&fakeVaults{}, shares), http.MethodGet, path, "", map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "ciphertext", rec.Body.String())

	for _, method := range []string{http.MethodPut, http.MethodPost, http.MethodDelete} {
		rec, _ = send(filesRouter(&fakeVaults{}, shares), method, path, "c", map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code, method)
	}
	// A viewer session never reaches the owner's upload route.
	rec, _ = send(filesRouter(&fakeVaults{}, shares), http.MethodPut, chunkPath, strings.Repeat("c", 26), map[string]string{"Cookie": ShareSessionCookieName + "=tok"})
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
}
