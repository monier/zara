// Package logging builds the API's structured logger.
package logging

import (
	"io"
	"log/slog"
)

// New returns a JSON logger writing to w at the given minimum level, with the masking handler
// (masking.go) registered once in front of the sink, so every entry — from the request log, the
// services, the job library — is masked by attribute name. Logs never carry request bodies,
// verifiers, auth keys, tags or URL fragments (plan section 11); the masking is the net under that
// rule, not a licence to log such values.
func New(w io.Writer, level slog.Level, version string) *slog.Logger {
	handler := newMaskingHandler(slog.NewJSONHandler(w, &slog.HandlerOptions{Level: level}))
	return slog.New(handler).With(slog.String("app", "zara-api"), slog.String("version", version))
}
