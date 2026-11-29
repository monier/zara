package httpx

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const shell = "<!doctype html><title>Zara</title><div id=\"root\"></div>"

func webDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte(shell), 0o644))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "assets", "index-abc123.js"), []byte("console.log(1)"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "favicon.svg"), []byte("<svg/>"), 0o644))
	return dir
}

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestWebApp_ServesTheShellAtRootAndForClientRoutes(t *testing.T) {
	h := WebApp(webDir(t))

	for _, target := range []string{"/", "/v", "/v/", "/index.html", "/some/client/route"} {
		rec := get(h, target)
		assert.Equal(t, http.StatusOK, rec.Code, target)
		assert.Equal(t, shell, rec.Body.String(), target)
		assert.Equal(t, "no-cache", rec.Header().Get("Cache-Control"), target)
		assert.Contains(t, rec.Header().Get("Content-Type"), "text/html", target)
	}
}

func TestWebApp_ServesHashedAssetsWithALongCache(t *testing.T) {
	rec := get(WebApp(webDir(t)), "/assets/index-abc123.js")

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "console.log(1)", rec.Body.String())
	assert.Equal(t, "public, max-age=31536000, immutable", rec.Header().Get("Cache-Control"))
	assert.Contains(t, rec.Header().Get("Content-Type"), "javascript")
}

func TestWebApp_NeverServesAFileOutsideItsFolder(t *testing.T) {
	dir := webDir(t)
	secret := filepath.Join(filepath.Dir(dir), "secret.txt")
	require.NoError(t, os.WriteFile(secret, []byte("top secret"), 0o644))
	t.Cleanup(func() { _ = os.Remove(secret) })
	h := WebApp(dir)

	for _, target := range []string{"/../secret.txt", "/%2e%2e/secret.txt", "/assets/../../secret.txt"} {
		rec := get(h, target)
		assert.NotContains(t, rec.Body.String(), "top secret", target)
	}
}

func TestWebApp_ServesADirectoryPathAsTheShell(t *testing.T) {
	rec := get(WebApp(webDir(t)), "/assets/")

	assert.Equal(t, shell, rec.Body.String())
}

func TestWebApp_RefusesWritesWithTheEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()

	WebApp(webDir(t)).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", nil))

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, "METHOD_NOT_ALLOWED", decode(t, rec)["code"])
}

func TestWebApp_AnswersNotFoundWhenNoWebAppIsInstalled(t *testing.T) {
	rec := get(WebApp(t.TempDir()), "/")

	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, "NOT_FOUND", decode(t, rec)["code"])
	assert.ErrorIs(t, CheckWebApp(t.TempDir()), ErrWebAppMissing)
}
