package httpx

import (
	"log/slog"
	"net/http"
	"runtime/debug"
)

// Recoverer is the last-resort net for panics. Known failures are mapped by each controller; this
// only renders an uncaught fault as INTERNAL_SERVER_ERROR without interpreting it, and logs it.
func Recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				recovered := recover()
				if recovered == nil {
					return
				}
				if recovered == http.ErrAbortHandler {
					panic(recovered)
				}
				logger.ErrorContext(r.Context(), "request panicked",
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.String("correlationId", CorrelationID(r.Context())),
					slog.Any("panic", recovered),
					slog.String("stack", string(debug.Stack())),
				)
				Failure(w, http.StatusInternalServerError, CodeInternalServerError, "An unexpected error occurred.")
			}()
			next.ServeHTTP(w, r)
		})
	}
}
