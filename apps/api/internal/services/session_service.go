package services

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// SessionLifetime is how long a session lasts after its last use (plan section 10: 7 days, sliding).
const SessionLifetime = 7 * 24 * time.Hour

// SessionRefreshInterval bounds how often a session's expiry is pushed forward (one write per
// interval rather than per request).
const SessionRefreshInterval = time.Minute

// Session is a freshly issued or refreshed session.
type Session struct {
	// Token is the cookie value: random, shown once, stored only as a keyed hash.
	Token string
	// ExpiresAt is when the session ends unless used again.
	ExpiresAt time.Time
}

// ResolvedSession is the outcome of reading a request's session token.
type ResolvedSession struct {
	Principal Principal
	// Refreshed holds the new expiry when this request slid the session forward, else nil.
	Refreshed *time.Time
}

// SessionService issues, resolves and ends database-backed sessions. Nothing about a session lives
// in process memory: any instance resolves any token, across restarts.
type SessionService interface {
	// Start issues a session for userID.
	Start(ctx context.Context, userID pgtype.UUID) (Session, error)
	// Resolve returns the caller behind token, sliding its expiry; ErrUnauthenticated when the
	// token is unknown or expired, or its account is disabled.
	Resolve(ctx context.Context, token string) (ResolvedSession, error)
	// End deletes one session (sign-out).
	End(ctx context.Context, sessionID pgtype.UUID) error
}
