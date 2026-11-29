package httpx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var body map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	return body
}

func TestSuccess_WritesTheSuccessEnvelope(t *testing.T) {
	rec := httptest.NewRecorder()

	Success(rec, http.StatusOK, map[string]int{"n": 1})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "application/json; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, map[string]any{"status": "Success", "message": "OK", "data": map[string]any{"n": float64(1)}}, decode(t, rec))
}

func TestSuccessPaged_NestsThePageInsideData(t *testing.T) {
	rec := httptest.NewRecorder()

	SuccessPaged(rec, []string{"a"}, Page{Skip: 0, Take: 20, Total: 1})

	assert.Equal(t, map[string]any{
		"status":  "Success",
		"message": "OK",
		"data": map[string]any{
			"items": []any{"a"},
			"page":  map[string]any{"skip": float64(0), "take": float64(20), "total": float64(1)},
		},
	}, decode(t, rec))
}

func TestFailure_WritesTheErrorEnvelopeWithNullData(t *testing.T) {
	rec := httptest.NewRecorder()

	Failure(rec, http.StatusNotFound, CodeNotFound, "No such route.")

	assert.Equal(t, http.StatusNotFound, rec.Code)
	body := decode(t, rec)
	assert.Equal(t, map[string]any{"status": "Error", "code": "NOT_FOUND", "message": "No such route.", "data": nil}, body)
	assert.Contains(t, body, "data")
}
