package controllers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

type principalKey struct{}

// principalFrom returns the request's authenticated caller, if any.
func principalFrom(ctx context.Context) (services.Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(services.Principal)
	return p, ok
}

// AuthMiddleware resolves the session cookie on every request and guards routes. It is the coarse
// gate of the runner's iam-model (two-layer enforcement); services enforce ownership.
type AuthMiddleware struct {
	sessions services.SessionService
	logger   *slog.Logger
}

// NewAuthMiddleware returns the middleware.
func NewAuthMiddleware(sessions services.SessionService, logger *slog.Logger) *AuthMiddleware {
	return &AuthMiddleware{sessions: sessions, logger: logger}
}

// Authenticate attaches the caller when the request carries a valid session, slides the session
// and refreshes the cookie. A request without one passes through anonymous; an unknown or expired
// cookie is cleared.
func (m *AuthMiddleware) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(SessionCookieName)
		if err != nil || cookie.Value == "" {
			next.ServeHTTP(w, r)
			return
		}
		resolved, err := m.sessions.Resolve(r.Context(), cookie.Value)
		if errors.Is(err, services.ErrUnauthenticated) {
			clearSessionCookie(w)
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			m.logger.ErrorContext(r.Context(), "session lookup failed", slog.String("error", err.Error()))
			httpx.Failure(w, http.StatusServiceUnavailable, httpx.CodeServiceUnavailable, "Please try again in a moment.")
			return
		}
		if resolved.Refreshed != nil {
			setSessionCookie(w, cookie.Value, *resolved.Refreshed)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, resolved.Principal)))
	})
}

// RequireSession answers 401 when the request has no valid session.
func (m *AuthMiddleware) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := principalFrom(r.Context()); !ok {
			httpx.Failure(w, http.StatusUnauthorized, httpx.CodeUnauthorized, "Sign in to continue.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequirePermission answers 401 without a session and 403 unless the caller's effective
// permissions satisfy code under services.HasPermission (Global-ReadWrite passes every check).
//
// It also holds an account flagged "must change password" on that step, on the server: every
// permission-guarded route (vaults, administration) answers 403 PASSWORD_CHANGE_REQUIRED until the
// temporary password is replaced. Only GET /auth/me, PUT /auth/keys and POST /auth/logout — which
// need a session, not a permission — stay open to it.
func (m *AuthMiddleware) RequirePermission(code string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			principal, ok := principalFrom(r.Context())
			if !ok {
				httpx.Failure(w, http.StatusUnauthorized, httpx.CodeUnauthorized, "Sign in to continue.")
				return
			}
			if principal.MustChangePassword {
				httpx.Failure(w, http.StatusForbidden, CodePasswordChangeRequired, "Choose a new password before you continue.")
				return
			}
			if !services.HasPermission(principal.Permissions, code) {
				httpx.Failure(w, http.StatusForbidden, httpx.CodeForbidden, "You do not have access to this.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
