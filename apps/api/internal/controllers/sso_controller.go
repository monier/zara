package controllers

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// SSOBindingCookieName names the cookie binding a single sign-on handshake to the browser that
// started it (against login forgery): a random value whose keyed hash is stored with the state.
const SSOBindingCookieName = "zara_sso"

// ssoCookiePath scopes the binding cookie to the two single sign-on routes.
const ssoCookiePath = "/api/v1/auth/oidc"

// Where the browser lands after the callback: always a path of this origin, never a URL taken from
// the request (no open redirect).
const (
	ssoSuccessPath = "/"
	ssoFailurePath = "/signin?sso=failed"
	ssoLimitedPath = "/signin?sso=limited"
)

// SSOController serves the browser navigations of the single sign-on flow (plan section 5):
// GET /auth/oidc/{providerId}/start and GET /auth/oidc/callback. Both answer with redirects, never
// with JSON, because the browser arrives by navigation.
type SSOController struct {
	sso       services.SSOService
	addresses *httpx.ClientAddressResolver
	logger    *slog.Logger
}

// NewSSOController returns the controller.
func NewSSOController(sso services.SSOService, addresses *httpx.ClientAddressResolver, logger *slog.Logger) *SSOController {
	return &SSOController{sso: sso, addresses: addresses, logger: logger}
}

// Start answers GET /api/v1/auth/oidc/{providerId}/start: stores the handshake and sends the
// browser to the provider, with the binding cookie.
func (c *SSOController) Start(w http.ResponseWriter, r *http.Request) {
	out, err := c.sso.Start(r.Context(), chi.URLParam(r, "providerId"), c.addresses.Resolve(r).String())
	if err != nil {
		c.fail(w, r, "start", err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: SSOBindingCookieName, Value: out.Binding, Path: ssoCookiePath,
		MaxAge: int(services.SSOStateLifetime.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, out.AuthURL, http.StatusFound)
}

// Callback answers GET /api/v1/auth/oidc/callback: completes the flow on whichever instance the
// provider sent the browser to, sets the session cookie and returns to the app.
func (c *SSOController) Callback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	binding := ""
	if cookie, err := r.Cookie(SSOBindingCookieName); err == nil {
		binding = cookie.Value
	}
	// The handshake is single-use whatever the outcome: the binding has served its purpose.
	http.SetCookie(w, &http.Cookie{
		Name: SSOBindingCookieName, Value: "", Path: ssoCookiePath, MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
	out, err := c.sso.Complete(r.Context(), services.SSOCallback{
		State: query.Get("state"), Code: query.Get("code"), Error: query.Get("error"), Binding: binding,
		ClientAddress: c.addresses.Resolve(r).String(),
	})
	if err != nil {
		c.fail(w, r, "callback", err)
		return
	}
	setSessionCookie(w, out.Session.Token, out.Session.ExpiresAt)
	c.logger.InfoContext(r.Context(), "sso sign-in", slog.String("userId", out.Account.ID), slog.String("status", out.Account.Status))
	http.Redirect(w, r, ssoSuccessPath, http.StatusFound)
}

// fail logs the reason (never a token, code, state or secret) and sends the browser back to the
// sign-in screen with one neutral marker.
func (c *SSOController) fail(w http.ResponseWriter, r *http.Request, step string, err error) {
	var refusal *services.SSORefusal
	switch {
	case errors.As(err, &refusal):
		c.logger.WarnContext(r.Context(), "sso refused", slog.String("step", step), slog.String("reason", refusal.Reason))
		http.Redirect(w, r, ssoFailurePath, http.StatusFound)
	case errors.Is(err, services.ErrRateLimited):
		http.Redirect(w, r, ssoLimitedPath, http.StatusFound)
	case errors.Is(err, services.ErrInvalidCredentials):
		c.logger.WarnContext(r.Context(), "sso refused", slog.String("step", step), slog.String("reason", "account disabled"))
		http.Redirect(w, r, ssoFailurePath, http.StatusFound)
	default:
		c.logger.ErrorContext(r.Context(), "sso failed", slog.String("step", step), slog.String("error", err.Error()))
		http.Redirect(w, r, ssoFailurePath, http.StatusFound)
	}
}
