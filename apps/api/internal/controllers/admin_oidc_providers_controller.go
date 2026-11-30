package controllers

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// OIDCProviderRequest is the body of POST /api/v1/admin/oidc-providers and of PUT
// /api/v1/admin/oidc-providers/{id} (plan section 5's PATCH, mapped to PUT with every field).
type OIDCProviderRequest struct {
	// Name is the label of the sign-in button.
	Name string `json:"name" validate:"required,max=60"`
	// Issuer is the provider's issuer URL (https; discovery at <issuer>/.well-known/openid-configuration).
	Issuer string `json:"issuer" validate:"required,max=300"`
	// ClientID is this instance's client id at the provider.
	ClientID string `json:"clientId" validate:"required,max=255"`
	// ClientSecret is write-only. Omitted (null) on PUT keeps the stored secret; "" removes it
	// (a public client, PKCE only). Never returned.
	ClientSecret *string `json:"clientSecret,omitempty" validate:"omitempty,max=1024"`
	// Enabled shows the provider's button on the sign-in screen.
	Enabled bool `json:"enabled"`
}

// OIDCProviderPayload describes a provider to the administration: never its secret.
type OIDCProviderPayload struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Issuer   string `json:"issuer"`
	ClientID string `json:"clientId"`
	// ClientSecretSet tells whether a client secret is stored.
	ClientSecretSet bool `json:"clientSecretSet"`
	Enabled         bool `json:"enabled"`
	// Accounts counts the accounts signing in through the provider (it cannot be removed, nor its
	// issuer changed, while any exists).
	Accounts int64 `json:"accounts"`
}

// OIDCProvidersResponse is the data of GET /api/v1/admin/oidc-providers.
type OIDCProvidersResponse struct {
	Providers []OIDCProviderPayload `json:"providers"`
	// RedirectURI is the exact redirect URI to register at a provider; null when PUBLIC_URL is unset
	// (single sign-on unavailable).
	RedirectURI *string `json:"redirectUri"`
}

// OIDCProviderResponse is the data of a provider write.
type OIDCProviderResponse struct {
	Provider OIDCProviderPayload `json:"provider"`
}

func toOIDCProviderPayload(p services.OIDCProvider) OIDCProviderPayload {
	return OIDCProviderPayload{ID: p.ID, Name: p.Name, Issuer: p.Issuer, ClientID: p.ClientID,
		ClientSecretSet: p.ClientSecretSet, Enabled: p.Enabled, Accounts: p.Accounts}
}

func (r OIDCProviderRequest) toService() services.OIDCProviderInputs {
	return services.OIDCProviderInputs{Name: r.Name, Issuer: r.Issuer, ClientID: r.ClientID, ClientSecret: r.ClientSecret, Enabled: r.Enabled}
}

// AdminOIDCProvidersController serves the single sign-on provider administration (Global-ReadWrite).
type AdminOIDCProvidersController struct {
	providers   services.OIDCProviderService
	redirectURI string
	validator   *validation.Validator
	logger      *slog.Logger
}

// NewAdminOIDCProvidersController returns the controller; redirectURI is "" when single sign-on is
// unavailable.
func NewAdminOIDCProvidersController(providers services.OIDCProviderService, redirectURI string, validator *validation.Validator,
	logger *slog.Logger) *AdminOIDCProvidersController {
	return &AdminOIDCProvidersController{providers: providers, redirectURI: redirectURI, validator: validator, logger: logger}
}

// List answers GET /api/v1/admin/oidc-providers.
func (c *AdminOIDCProvidersController) List(w http.ResponseWriter, r *http.Request) {
	out, err := c.providers.List(r.Context())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	items := make([]OIDCProviderPayload, 0, len(out))
	for _, p := range out {
		items = append(items, toOIDCProviderPayload(p))
	}
	var redirect *string
	if c.redirectURI != "" {
		redirect = &c.redirectURI
	}
	httpx.Success(w, http.StatusOK, OIDCProvidersResponse{Providers: items, RedirectURI: redirect})
}

// Create answers POST /api/v1/admin/oidc-providers.
func (c *AdminOIDCProvidersController) Create(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req OIDCProviderRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.providers.Create(r.Context(), principal.UserID, req.toService())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusCreated, OIDCProviderResponse{Provider: toOIDCProviderPayload(out)})
}

// Update answers PUT /api/v1/admin/oidc-providers/{id}.
func (c *AdminOIDCProvidersController) Update(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.id(w, r)
	if !ok {
		return
	}
	var req OIDCProviderRequest
	if !decodeBody(w, r, &req) || !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.providers.Update(r.Context(), principal.UserID, id, req.toService())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, OIDCProviderResponse{Provider: toOIDCProviderPayload(out)})
}

// Delete answers DELETE /api/v1/admin/oidc-providers/{id}.
func (c *AdminOIDCProvidersController) Delete(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	id, ok := c.id(w, r)
	if !ok {
		return
	}
	if err := c.providers.Delete(r.Context(), id); err != nil {
		c.fail(w, r, err)
		return
	}
	c.logger.InfoContext(r.Context(), "sso provider removed", slog.String("providerId", id.String()), slog.String("actor", principal.UserID.String()))
	httpx.Success(w, http.StatusOK, nil)
}

func (c *AdminOIDCProvidersController) id(w http.ResponseWriter, r *http.Request) (pgtype.UUID, bool) {
	var id pgtype.UUID
	if err := id.Scan(chi.URLParam(r, "id")); err != nil || !id.Valid {
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such provider.")
		return id, false
	}
	return id, true
}

func (c *AdminOIDCProvidersController) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, services.ErrInvalidProvider):
		message := strings.TrimPrefix(err.Error(), services.ErrInvalidProvider.Error()+": ")
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, strings.ToUpper(message[:1])+message[1:]+".")
	case errors.Is(err, services.ErrProviderInUse):
		httpx.Failure(w, http.StatusConflict, CodeProviderInUse, "Accounts sign in with this provider: disable it instead, and keep its issuer.")
	case errors.Is(err, services.ErrNotFound):
		httpx.Failure(w, http.StatusNotFound, httpx.CodeNotFound, "No such provider.")
	default:
		c.logger.ErrorContext(r.Context(), "provider request failed", slog.String("error", err.Error()))
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
	}
}
