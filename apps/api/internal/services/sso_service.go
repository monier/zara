package services

import (
	"context"
	"time"
)

// SSOStateLifetime is how long a single sign-on handshake can be completed.
const SSOStateLifetime = 10 * time.Minute

// SSOCallbackPath is the redirect URI's path; the origin is PUBLIC_URL.
const SSOCallbackPath = "/api/v1/auth/oidc/callback"

// SSOService runs the OpenID Connect authorisation-code flow with PKCE, state and nonce (plan
// sections 5 and 11). The handshake lives in oidc_states, never in memory, so the callback can
// land on any instance.
type SSOService interface {
	// RedirectURI is the exact redirect URI registered with providers ("" when PUBLIC_URL is unset
	// and single sign-on is unavailable).
	RedirectURI() string
	// Start stores a new handshake for an enabled provider and returns where to send the browser,
	// plus the browser binding the callback must present (a cookie). ErrSSORefused when the provider
	// is unknown, disabled or unreachable; ErrRateLimited past SSOStartRule.
	Start(ctx context.Context, providerID, clientAddress string) (SSOStart, error)
	// Complete consumes the handshake named by state, exchanges the code, verifies the ID token
	// (signature by the provider's keys, issuer, audience, expiry, nonce) and signs the identity in.
	// Every failure is ErrSSORefused (or ErrInvalidCredentials for a disabled account,
	// ErrRateLimited for too many new accounts).
	Complete(ctx context.Context, in SSOCallback) (SignInOutputs, error)
}

// SSOStart is where to send the browser, and the binding to give it.
type SSOStart struct {
	AuthURL string
	Binding string
}

// SSOCallback is what the provider and the browser bring back.
type SSOCallback struct {
	State         string
	Code          string
	Error         string
	Binding       string
	ClientAddress string
}
