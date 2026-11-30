package httpx

import (
	"context"
	"errors"
	"log/slog"
)

// LogFailure logs an unexpected failure of a request at level, unless the request was cancelled —
// the client went away (a closed tab, a dropped stream, a navigation) or the server is shutting
// down. A cancellation is not a fault of the service: it is logged at debug with `cancelled: true`,
// so ERROR stays meaningful for failures someone must look at.
func LogFailure(ctx context.Context, logger *slog.Logger, level slog.Level, msg string, err error, attrs ...slog.Attr) {
	all := make([]slog.Attr, 0, len(attrs)+2)
	all = append(all, attrs...)
	if err != nil {
		all = append(all, slog.String("error", err.Error()))
	}
	if Cancelled(ctx, err) {
		logger.LogAttrs(ctx, slog.LevelDebug, msg, append(all, slog.Bool("cancelled", true))...)
		return
	}
	logger.LogAttrs(ctx, level, msg, all...)
}

// Cancelled reports whether err comes from a cancelled request: its context is done, or the error
// is a context cancellation.
func Cancelled(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled)
}
