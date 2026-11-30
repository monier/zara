package controllers

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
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

// A chunk refused before its body is read (wrong length, no such chunk, file complete, no
// session) must still reach the client as its 4xx on a connection that stays usable. Go's server
// does not read an unread body over 256 KiB after the handler: it answers "Connection: close" and
// closes with the body still arriving, which the kernel turns into a reset; the client — Node's
// fetch in e2e, a browser for the owner — sees "write ECONNRESET" instead of the refusal. A real
// server and a raw connection show it: the whole chunk is written, the refusal is read, and a
// second request on the same connection is answered.
func TestFiles_ARefusedChunkIsAnsweredWithoutResettingTheConnection(t *testing.T) {
	body := bytes.Repeat([]byte("c"), int(services.MaxChunkCiphertextSize))
	cases := []struct {
		name   string
		err    error
		cookie bool
		status int
	}{
		{name: "wrong length", cookie: true, status: http.StatusUnprocessableEntity},
		{name: "no such chunk", err: services.ErrNotFound, cookie: true, status: http.StatusNotFound},
		{name: "file complete", err: services.ErrUploadFinished, cookie: true, status: http.StatusConflict},
		{name: "vault full", err: &services.LimitError{Kind: services.LimitVaultBytes, Limit: services.MiB}, cookie: true, status: http.StatusUnprocessableEntity},
		{name: "no session", status: http.StatusUnauthorized},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(filesRouter(&fakeVaults{err: tc.err}, &fakeShares{}))
			defer server.Close()
			conn, err := net.Dial("tcp", server.Listener.Addr().String())
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			require.NoError(t, conn.SetDeadline(time.Now().Add(10*time.Second)))

			head := fmt.Sprintf("PUT %s HTTP/1.1\r\nHost: zara.test\r\nContent-Type: application/octet-stream\r\nContent-Length: %d\r\n%s: 1\r\n", chunkPath, len(body), httpx.CSRFHeader)
			if tc.cookie {
				head += "Cookie: " + SessionCookieName + "=standard\r\n"
			}
			written := make(chan error, 1)
			go func() {
				_, err := conn.Write(append([]byte(head+"\r\n"), body...))
				written <- err
			}()

			reader := bufio.NewReader(conn)
			res, err := http.ReadResponse(reader, nil)
			require.NoError(t, err)
			_, err = io.Copy(io.Discard, res.Body)
			require.NoError(t, err)
			_ = res.Body.Close()
			assert.Equal(t, tc.status, res.StatusCode)
			assert.False(t, res.Close, "the refusal must not close the connection under the client's body")
			require.NoError(t, <-written, "the whole chunk is written without a reset")

			_, err = conn.Write([]byte("GET /api/v1/health HTTP/1.1\r\nHost: zara.test\r\n\r\n"))
			require.NoError(t, err)
			next, err := http.ReadResponse(reader, nil)
			require.NoError(t, err, "the same connection answers the next request")
			_ = next.Body.Close()
			assert.Equal(t, http.StatusOK, next.StatusCode)
		})
	}
}
