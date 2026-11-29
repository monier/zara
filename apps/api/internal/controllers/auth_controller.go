package controllers

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// Messages of the uniform answers. Wrong password, unknown email and disabled account share one.
const (
	messageInvalidCredentials = "The email or password is incorrect."
	messageRateLimited        = "Too many attempts from this address. Please wait and try again."
)

// AuthController serves the account routes of plan section 5 (except single sign-on).
type AuthController struct {
	accounts  services.AccountService
	validator *validation.Validator
	addresses *httpx.ClientAddressResolver
	logger    *slog.Logger
}

// NewAuthController returns the controller.
func NewAuthController(accounts services.AccountService, validator *validation.Validator,
	addresses *httpx.ClientAddressResolver, logger *slog.Logger) *AuthController {
	return &AuthController{accounts: accounts, validator: validator, addresses: addresses, logger: logger}
}

// Prelogin answers POST /api/v1/auth/prelogin (public, rate-limited per address).
func (c *AuthController) Prelogin(w http.ResponseWriter, r *http.Request) {
	var req PreloginRequest
	if !c.decode(w, r, &req) {
		return
	}
	req.Email = normalizeEmail(req.Email)
	if !c.validate(w, &req) {
		return
	}
	out, err := c.accounts.Prelogin(r.Context(), req.Email, c.clientAddress(r))
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, PreloginResponse{KdfSalt: validation.EncodeBase64URL(out.KdfSalt), KdfParams: toKdfParamsPayload(out.KdfParams)})
}

// Register answers POST /api/v1/auth/register (public, 5 per address per hour).
func (c *AuthController) Register(w http.ResponseWriter, r *http.Request) {
	var req RegisterRequest
	if !c.decode(w, r, &req) {
		return
	}
	req.Email = normalizeEmail(req.Email)
	if !c.validate(w, &req) {
		return
	}
	authKey, _ := validation.DecodeBase64URL(req.AuthKey)
	salt, _ := validation.DecodeBase64URL(req.KdfSalt)
	wrapped, _ := validation.DecodeBase64URL(req.WrappedAccountKey)

	out, err := c.accounts.Register(r.Context(), services.RegisterInputs{
		Email:             req.Email,
		AuthKey:           authKey,
		KdfSalt:           salt,
		KdfParams:         req.KdfParams.toService(),
		WrappedAccountKey: wrapped,
		ClientAddress:     c.clientAddress(r),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	setSessionCookie(w, out.Session.Token, out.Session.ExpiresAt)
	httpx.Success(w, http.StatusCreated, RegisterResponse{Account: toAccountPayload(out.Account)})
}

// Login answers POST /api/v1/auth/login (public, failures rate-limited per address).
func (c *AuthController) Login(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if !c.decode(w, r, &req) {
		return
	}
	req.Email = normalizeEmail(req.Email)
	if !c.validate(w, &req) {
		return
	}
	authKey, _ := validation.DecodeBase64URL(req.AuthKey)
	out, err := c.accounts.SignIn(r.Context(), services.SignInInputs{Email: req.Email, AuthKey: authKey, ClientAddress: c.clientAddress(r)})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	setSessionCookie(w, out.Session.Token, out.Session.ExpiresAt)
	httpx.Success(w, http.StatusOK, LoginResponse{Account: toAccountPayload(out.Account)})
}

// Logout answers POST /api/v1/auth/logout: ends the session if there is one and clears the cookie.
// Idempotent: signing out twice is not an error.
func (c *AuthController) Logout(w http.ResponseWriter, r *http.Request) {
	if principal, ok := principalFrom(r.Context()); ok {
		if err := c.accounts.SignOut(r.Context(), principal.SessionID); err != nil {
			c.fail(w, r, err)
			return
		}
	}
	clearSessionCookie(w)
	httpx.Success(w, http.StatusOK, nil)
}

// Me answers GET /api/v1/auth/me (session required).
func (c *AuthController) Me(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	out, err := c.accounts.Account(r.Context(), principal.UserID)
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, MeResponse{Account: toAccountPayload(out)})
}

// SetKeys answers PUT /api/v1/auth/keys (session required): a password change re-wraps the
// account key in the browser; the server swaps the stored material and ends other sessions.
func (c *AuthController) SetKeys(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req SetKeysRequest
	if !c.decode(w, r, &req) {
		return
	}
	if !c.validate(w, &req) {
		return
	}
	current, _ := validation.DecodeBase64URL(req.CurrentAuthKey)
	authKey, _ := validation.DecodeBase64URL(req.AuthKey)
	salt, _ := validation.DecodeBase64URL(req.KdfSalt)
	wrapped, _ := validation.DecodeBase64URL(req.WrappedAccountKey)

	out, err := c.accounts.ChangeKeys(r.Context(), services.ChangeKeysInputs{
		UserID:            principal.UserID,
		SessionID:         principal.SessionID,
		CurrentAuthKey:    current,
		AuthKey:           authKey,
		KdfSalt:           salt,
		KdfParams:         req.KdfParams.toService(),
		WrappedAccountKey: wrapped,
		ClientAddress:     c.clientAddress(r),
	})
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, SetKeysResponse{Account: toAccountPayload(out)})
}

func (c *AuthController) decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := httpx.DecodeJSON(w, r, dst); err != nil {
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeBadRequest, "The request body is not valid JSON of the expected shape.")
		return false
	}
	return true
}

func (c *AuthController) validate(w http.ResponseWriter, req any) bool {
	if err := c.validator.Struct(req); err != nil {
		var verr *validation.Error
		message := "The request is invalid."
		if errors.As(err, &verr) {
			message = verr.Error() + "."
		}
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, message)
		return false
	}
	return true
}

// fail maps each typed service error to its envelope; anything else is an unexpected fault.
func (c *AuthController) fail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, services.ErrInvalidCredentials):
		httpx.Failure(w, http.StatusUnauthorized, CodeInvalidCredentials, messageInvalidCredentials)
	case errors.Is(err, services.ErrCurrentKeyIncorrect):
		httpx.Failure(w, http.StatusUnprocessableEntity, CodeCurrentPasswordIncorrect, "The current password is incorrect.")
	case errors.Is(err, services.ErrEmailTaken):
		httpx.Failure(w, http.StatusConflict, httpx.CodeConflict, "An account with this email already exists. Sign in instead.")
	case errors.Is(err, services.ErrRateLimited):
		httpx.Failure(w, http.StatusTooManyRequests, httpx.CodeTooManyRequests, messageRateLimited)
	case errors.Is(err, services.ErrNotFound):
		clearSessionCookie(w)
		httpx.Failure(w, http.StatusUnauthorized, httpx.CodeUnauthorized, "Sign in to continue.")
	default:
		c.logger.ErrorContext(r.Context(), "account request failed", slog.String("error", err.Error()))
		httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
	}
}

func (c *AuthController) clientAddress(r *http.Request) string {
	return c.addresses.Resolve(r).String()
}

func normalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}
