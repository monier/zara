package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"regexp"
	"time"

	"github.com/go-chi/chi/v5"
)

// CorrelationHeader carries the correlation id in and out.
const CorrelationHeader = "X-Correlation-Id"

type correlationKey struct{}

var correlationPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// sharePathPattern finds the tag in a viewer route (/api/v1/share/<tag>/…).
var sharePathPattern = regexp.MustCompile(`^(/api/v1/share/)[^/]*`)

// LogPath is the request path as logs may show it: a viewer route's tag is replaced, so no log
// line ever holds a tag (plan section 11).
func LogPath(r *http.Request) string {
	return sharePathPattern.ReplaceAllString(r.URL.Path, "${1}{tag}")
}

// CorrelationID returns the request's correlation id, or "" outside a request.
func CorrelationID(ctx context.Context) string {
	id, _ := ctx.Value(correlationKey{}).(string)
	return id
}

// WithCorrelationID returns ctx carrying id (a valid one only), so work started by a request — a
// background job — logs under the same correlation id.
func WithCorrelationID(ctx context.Context, id string) context.Context {
	if !correlationPattern.MatchString(id) {
		return ctx
	}
	return context.WithValue(ctx, correlationKey{}, id)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	n, err := s.ResponseWriter.Write(b)
	s.bytes += n
	return n, err
}

// Flush keeps streaming responses (server-sent events) working through the recorder.
func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// RequestLogger logs every request at start and completion with a correlation id — the request
// telemetry of this app (no metrics platform: stdio only). The completion entry carries the method,
// the route template (`route`, e.g. /api/v1/vaults/{id}/items/{itemId}), the path (a viewer route's
// tag replaced), the status, the size and the duration. Never the query string, the body, the
// fragment or the client address.
func RequestLogger(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id := r.Header.Get(CorrelationHeader)
			if !correlationPattern.MatchString(id) {
				id = newCorrelationID()
			}
			w.Header().Set(CorrelationHeader, id)
			ctx := context.WithValue(r.Context(), correlationKey{}, id)
			r = r.WithContext(ctx)

			started := time.Now()
			attrs := []any{slog.String("method", r.Method), slog.String("path", LogPath(r)), slog.String("correlationId", id)}
			logger.DebugContext(ctx, "request started", attrs...)

			recorder := &statusRecorder{ResponseWriter: w}
			next.ServeHTTP(recorder, r)

			if recorder.status == 0 {
				recorder.status = http.StatusOK
			}
			if route := routePattern(r); route != "" {
				attrs = append(attrs, slog.String("route", route))
			}
			logger.InfoContext(ctx, "request completed", append(attrs,
				slog.Int("status", recorder.status),
				slog.Int("bytes", recorder.bytes),
				slog.Int64("durationMs", time.Since(started).Milliseconds()),
			)...)
		})
	}
}

func newCorrelationID() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// routePattern is the matched route template once routing ran (chi fills its route context as the
// request descends), or "" for a request no API route matched (the web app).
func routePattern(r *http.Request) string {
	rctx := chi.RouteContext(r.Context())
	if rctx == nil {
		return ""
	}
	return rctx.RoutePattern()
}
