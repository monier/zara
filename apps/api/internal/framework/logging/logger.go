// Package logging builds the API's structured logger.
package logging

import (
	"io"
	"log/slog"
)

// New returns a JSON logger writing to w at the given minimum level. Logs never carry request
// bodies, verifiers, auth keys, tags or URL fragments (plan section 11).
func New(w io.Writer, level slog.Level, version string) *slog.Logger {
	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level})
	return slog.New(handler).With(slog.String("app", "zara-api"), slog.String("version", version))
}
