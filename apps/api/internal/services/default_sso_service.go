package services

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2"

	"zara/api/internal/db"
	"zara/api/internal/framework/security"
)

// SSOHTTPTimeout bounds every server-to-provider call (discovery, token, keys).
const SSOHTTPTimeout = 10 * time.Second

// maxSubjectLength bounds the subject the account is keyed by (OpenID Connect: at most 255 ASCII).
const maxSubjectLength = 255

// DefaultSSOService implements SSOService. Nothing is cached between requests: discovery and the
// provider's keys are fetched for each flow, the handshake is a database row.
type DefaultSSOService struct {
	pool        *pgxpool.Pool
	providers   *DefaultOIDCProviderService
	accounts    AccountService
	limiter     RateLimiter
	hasher      *security.KeyedHasher
	box         *security.SecretBox
	redirectURI string
	allowHTTP   bool
	client      *http.Client
	now         func() time.Time
	logger      *slog.Logger
}

// NewSSOService returns the single sign-on flow. publicURL is the instance's own origin
// (PUBLIC_URL); empty disables single sign-on. allowHTTP accepts http providers (dev simulator).
func NewSSOService(pool *pgxpool.Pool, providers *DefaultOIDCProviderService, accounts AccountService, limiter RateLimiter,
	hasher *security.KeyedHasher, box *security.SecretBox, publicURL string, allowHTTP bool, logger *slog.Logger) *DefaultSSOService {
	redirect := ""
	if publicURL != "" {
		redirect = strings.TrimRight(publicURL, "/") + SSOCallbackPath
	}
	return &DefaultSSOService{
		pool: pool, providers: providers, accounts: accounts, limiter: limiter, hasher: hasher, box: box,
		redirectURI: redirect, allowHTTP: allowHTTP, client: &http.Client{Timeout: SSOHTTPTimeout}, now: time.Now, logger: logger,
	}
}

// WithClock replaces the clock the ID token's expiry is checked against (tests).
func (s *DefaultSSOService) WithClock(now func() time.Time) *DefaultSSOService {
	s.now = now
	return s
}

// RedirectURI implements SSOService.
func (s *DefaultSSOService) RedirectURI() string { return s.redirectURI }

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("random: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// discover fetches the provider's discovery document (its issuer must equal the configured one)
// and checks every endpoint uses https unless http is allowed (dev simulator).
func (s *DefaultSSOService) discover(ctx context.Context, issuer string) (*oidc.Provider, error) {
	if err := ValidateIssuer(issuer, s.allowHTTP); err != nil {
		return nil, refuse("issuer not allowed")
	}
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, s.client), issuer)
	if err != nil {
		return nil, refuse("discovery failed: " + err.Error())
	}
	var doc struct {
		JWKS string `json:"jwks_uri"`
	}
	if err := provider.Claims(&doc); err != nil {
		return nil, refuse("discovery unreadable")
	}
	for _, endpoint := range []string{provider.Endpoint().AuthURL, provider.Endpoint().TokenURL, doc.JWKS} {
		u, err := url.Parse(endpoint)
		if err != nil || u.Host == "" || (u.Scheme != "https" && !(s.allowHTTP && u.Scheme == "http")) {
			return nil, refuse("provider endpoint not allowed")
		}
	}
	return provider, nil
}

func (s *DefaultSSOService) enabledProvider(ctx context.Context, q *db.Queries, id pgtype.UUID) (db.OidcProvider, error) {
	row, err := q.GetOidcProvider(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.OidcProvider{}, refuse("unknown provider")
	}
	if err != nil {
		return db.OidcProvider{}, fmt.Errorf("read provider: %w", err)
	}
	if !row.Enabled {
		return db.OidcProvider{}, refuse("provider disabled")
	}
	return row, nil
}

func (s *DefaultSSOService) oauthConfig(row db.OidcProvider, provider *oidc.Provider, secret string) *oauth2.Config {
	endpoint := provider.Endpoint()
	endpoint.AuthStyle = oauth2.AuthStyleInHeader
	if secret == "" {
		// A public client: PKCE only, the client id in the form.
		endpoint.AuthStyle = oauth2.AuthStyleInParams
	}
	return &oauth2.Config{
		ClientID: row.ClientID, ClientSecret: secret, Endpoint: endpoint,
		RedirectURL: s.redirectURI, Scopes: []string{oidc.ScopeOpenID, "email"},
	}
}

// Start implements SSOService.
func (s *DefaultSSOService) Start(ctx context.Context, providerID, clientAddress string) (SSOStart, error) {
	if s.redirectURI == "" {
		return SSOStart{}, refuse("PUBLIC_URL is not set")
	}
	allowed, err := s.limiter.Take(ctx, SSOStartRule, s.hasher.Hash(security.PurposeClientAddress, []byte(clientAddress)))
	if err != nil {
		return SSOStart{}, err
	}
	if !allowed {
		return SSOStart{}, ErrRateLimited
	}
	var id pgtype.UUID
	if err := id.Scan(providerID); err != nil || !id.Valid {
		return SSOStart{}, refuse("malformed provider id")
	}
	q := db.New(s.pool)
	row, err := s.enabledProvider(ctx, q, id)
	if err != nil {
		return SSOStart{}, err
	}
	provider, err := s.discover(ctx, row.Issuer)
	if err != nil {
		return SSOStart{}, err
	}

	state, err := randomToken()
	if err != nil {
		return SSOStart{}, err
	}
	nonce, err := randomToken()
	if err != nil {
		return SSOStart{}, err
	}
	binding, err := randomToken()
	if err != nil {
		return SSOStart{}, err
	}
	verifier := oauth2.GenerateVerifier()
	stateHash := s.hasher.Hash(security.PurposeOIDCState, []byte(state))
	sealedVerifier, err := s.box.Seal(security.PurposeOIDCVerifier, stateHash, []byte(verifier))
	if err != nil {
		return SSOStart{}, err
	}
	if err := q.InsertOidcState(ctx, db.InsertOidcStateParams{
		StateHash:       stateHash,
		ProviderID:      id,
		NonceHash:       s.hasher.Hash(security.PurposeOIDCNonce, []byte(nonce)),
		EncPkceVerifier: sealedVerifier,
		BrowserHash:     s.hasher.Hash(security.PurposeOIDCBrowser, []byte(binding)),
		LifetimeSeconds: SSOStateLifetime.Seconds(),
	}); err != nil {
		return SSOStart{}, fmt.Errorf("store handshake: %w", err)
	}
	authURL := s.oauthConfig(row, provider, "").AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier))
	return SSOStart{AuthURL: authURL, Binding: binding}, nil
}

// Complete implements SSOService.
func (s *DefaultSSOService) Complete(ctx context.Context, in SSOCallback) (SignInOutputs, error) {
	if s.redirectURI == "" {
		return SignInOutputs{}, refuse("PUBLIC_URL is not set")
	}
	if in.State == "" || len(in.State) > 128 {
		return SignInOutputs{}, refuse("missing state")
	}
	q := db.New(s.pool)
	// Single use: the row is gone after this statement, whatever happens next.
	handshake, err := q.ConsumeOidcState(ctx, s.hasher.Hash(security.PurposeOIDCState, []byte(in.State)))
	if errors.Is(err, pgx.ErrNoRows) {
		return SignInOutputs{}, refuse("unknown, expired or already used state")
	}
	if err != nil {
		return SignInOutputs{}, fmt.Errorf("consume handshake: %w", err)
	}
	if in.Binding == "" || subtle.ConstantTimeCompare(handshake.BrowserHash, s.hasher.Hash(security.PurposeOIDCBrowser, []byte(in.Binding))) != 1 {
		return SignInOutputs{}, refuse("callback from another browser")
	}
	if in.Error != "" {
		return SignInOutputs{}, refuse("provider answered an error")
	}
	if in.Code == "" {
		return SignInOutputs{}, refuse("missing code")
	}
	row, err := s.enabledProvider(ctx, q, handshake.ProviderID)
	if err != nil {
		return SignInOutputs{}, err
	}
	secret, err := s.providers.clientSecret(row)
	if err != nil {
		return SignInOutputs{}, refuse("client secret does not open")
	}
	verifier, err := s.box.Open(security.PurposeOIDCVerifier, handshake.StateHash, handshake.EncPkceVerifier)
	if err != nil {
		return SignInOutputs{}, refuse("handshake verifier does not open")
	}
	provider, err := s.discover(ctx, row.Issuer)
	if err != nil {
		return SignInOutputs{}, err
	}

	httpCtx := oidc.ClientContext(ctx, s.client)
	token, err := s.oauthConfig(row, provider, secret).Exchange(httpCtx, in.Code, oauth2.VerifierOption(string(verifier)))
	if err != nil {
		// The provider's error code only: its body is not logged.
		var retrieve *oauth2.RetrieveError
		if errors.As(err, &retrieve) && retrieve.ErrorCode != "" {
			return SignInOutputs{}, refuse("code exchange failed: " + retrieve.ErrorCode)
		}
		return SignInOutputs{}, refuse("code exchange failed")
	}
	rawIDToken, ok := token.Extra("id_token").(string)
	if !ok || rawIDToken == "" {
		return SignInOutputs{}, refuse("no ID token")
	}
	// Signature by the provider's published keys, issuer, audience (our client id) and expiry.
	idToken, err := provider.VerifierContext(httpCtx, &oidc.Config{ClientID: row.ClientID, Now: s.now}).Verify(httpCtx, rawIDToken)
	if err != nil {
		return SignInOutputs{}, refuse("ID token rejected: " + err.Error())
	}
	if idToken.Nonce == "" || subtle.ConstantTimeCompare(handshake.NonceHash, s.hasher.Hash(security.PurposeOIDCNonce, []byte(idToken.Nonce))) != 1 {
		return SignInOutputs{}, refuse("nonce mismatch")
	}
	if idToken.Subject == "" || len(idToken.Subject) > maxSubjectLength {
		return SignInOutputs{}, refuse("unusable subject")
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return SignInOutputs{}, refuse("unreadable claims")
	}
	email := strings.ToLower(strings.TrimSpace(claims.Email))
	if len(email) > 254 {
		email = ""
	}
	return s.accounts.SignInWithIdentity(ctx, IdentityInputs{
		ProviderID: row.ID, Subject: idToken.Subject, Email: email, ClientAddress: in.ClientAddress,
	})
}
