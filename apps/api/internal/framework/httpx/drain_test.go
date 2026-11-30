package httpx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// countingReader records how much of a request body was read.
type countingReader struct {
	r    io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

func TestDrainUnreadBody_ReadsARefusedBodyUpToTheBoundOnly(t *testing.T) {
	refuse := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		Failure(w, http.StatusUnprocessableEntity, CodeValidationError, "refused")
	})
	cases := []struct {
		name   string
		length int64
		size   int
		expect string
		want   int
	}{
		{name: "within the bound", length: 100, size: 100, want: 100},
		{name: "unknown length, cut at the bound", length: -1, size: 500, want: 128},
		{name: "declared over the bound", length: 500, size: 500, want: 0},
		{name: "expect 100-continue", length: 100, size: 100, expect: "100-continue", want: 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := &countingReader{r: strings.NewReader(strings.Repeat("x", tc.size))}
			req := httptest.NewRequest(http.MethodPut, "/api/v1/x", body)
			req.ContentLength = tc.length
			if tc.expect != "" {
				req.Header.Set("Expect", tc.expect)
			}
			rec := httptest.NewRecorder()
			DrainUnreadBody(128)(refuse).ServeHTTP(rec, req)
			assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
			assert.Equal(t, tc.want, body.read)
		})
	}
}
