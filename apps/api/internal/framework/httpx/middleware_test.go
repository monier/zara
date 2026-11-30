package httpx

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })

func TestSecurityHeaders_SetsEveryPlanHeader(t *testing.T) {
	rec := httptest.NewRecorder()

	SecurityHeaders(ok).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	want := map[string]string{
		"Content-Security-Policy":    ContentSecurityPolicy,
		"Referrer-Policy":            "no-referrer",
		"X-Content-Type-Options":     "nosniff",
		"Cross-Origin-Opener-Policy": "same-origin",
		"X-Robots-Tag":               "noindex",
	}
	for header, value := range want {
		assert.Equal(t, value, rec.Header().Get(header), header)
	}
	assert.True(t, strings.HasPrefix(rec.Header().Get("Strict-Transport-Security"), "max-age="))
	assert.NotContains(t, ContentSecurityPolicy, "unsafe-inline")
}

func TestNoStore_ForbidsCaching(t *testing.T) {
	rec := httptest.NewRecorder()

	NoStore(ok).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))

	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

func TestRecoverer_TurnsAPanicIntoTheInternalErrorEnvelope(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	panicking := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("boom") })
	rec := httptest.NewRecorder()

	Recoverer(logger)(panicking).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/x", nil))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	assert.Equal(t, "INTERNAL_SERVER_ERROR", decode(t, rec)["code"])
	assert.Contains(t, logs.String(), "request panicked")
	assert.NotContains(t, rec.Body.String(), "boom")
}

func TestRequestLogger_LogsPathOnlyAndEchoesACorrelationId(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/thing?secret=s3cr3t", strings.NewReader(`{"password":"hunter2"}`))
	req.Header.Set(CorrelationHeader, "trace-123")

	RequestLogger(logger)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		assert.Equal(t, "trace-123", CorrelationID(r.Context()))
		w.WriteHeader(http.StatusAccepted)
	})).ServeHTTP(rec, req)

	assert.Equal(t, "trace-123", rec.Header().Get(CorrelationHeader))
	out := logs.String()
	assert.Contains(t, out, "request started")
	assert.Contains(t, out, "request completed")
	assert.Contains(t, out, `"status":202`)
	assert.NotContains(t, out, "s3cr3t")
	assert.NotContains(t, out, "hunter2")
}

func TestRequestLogger_ReplacesAMalformedCorrelationId(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set(CorrelationHeader, "bad id\nwith newline")

	RequestLogger(logger)(ok).ServeHTTP(rec, req)

	id := rec.Header().Get(CorrelationHeader)
	require.Len(t, id, 24)
	assert.NotContains(t, id, " ")
}

func TestRequireCSRFHeader_RefusesWritesWithoutTheHeader(t *testing.T) {
	handler := RequireCSRFHeader(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, "/api/v1/auth/logout", nil))
		assert.Equal(t, http.StatusForbidden, recorder.Code, method)

		recorder = httptest.NewRecorder()
		request := httptest.NewRequest(method, "/api/v1/auth/logout", nil)
		request.Header.Set(CSRFHeader, "1")
		handler.ServeHTTP(recorder, request)
		assert.Equal(t, http.StatusNoContent, recorder.Code, method)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil))
	assert.Equal(t, http.StatusNoContent, recorder.Code)
}

func TestRequestLogger_RecordsTheRouteTemplateNotTheResolvedPath(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	router := chi.NewRouter()
	router.Use(RequestLogger(logger))
	router.Get("/api/v1/share/{tag}/items/{itemId}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	router.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/v1/share/c2VjcmV0LXRhZw/items/42", nil))

	out := logs.String()
	assert.Contains(t, out, `"route":"/api/v1/share/{tag}/items/{itemId}"`)
	assert.Contains(t, out, `"path":"/api/v1/share/{tag}/items/42"`)
	assert.NotContains(t, out, "c2VjcmV0LXRhZw")
}
