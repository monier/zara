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

// AdminSettingsController serves GET and PUT /api/v1/admin/settings (Global-ReadWrite).
type AdminSettingsController struct {
	settings  services.SettingsService
	validator *validation.Validator
	logger    *slog.Logger
}

// NewAdminSettingsController returns the controller.
func NewAdminSettingsController(settings services.SettingsService, validator *validation.Validator, logger *slog.Logger) *AdminSettingsController {
	return &AdminSettingsController{settings: settings, validator: validator, logger: logger}
}

// Get answers GET /api/v1/admin/settings.
func (c *AdminSettingsController) Get(w http.ResponseWriter, r *http.Request) {
	out, err := c.settings.Settings(r.Context())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	httpx.Success(w, http.StatusOK, toSettingsPayload(out))
}

// Put answers PUT /api/v1/admin/settings: every value at once, each within its bounds.
func (c *AdminSettingsController) Put(w http.ResponseWriter, r *http.Request) {
	principal, _ := principalFrom(r.Context())
	var req SettingsPayload
	if !decodeBody(w, r, &req) {
		return
	}
	if !validateBody(w, c.validator, &req) {
		return
	}
	out, err := c.settings.Update(r.Context(), principal.UserID, req.toService())
	if err != nil {
		c.fail(w, r, err)
		return
	}
	c.logger.InfoContext(r.Context(), "settings changed", slog.String("actor", principal.UserID.String()))
	httpx.Success(w, http.StatusOK, toSettingsPayload(out))
}

func (c *AdminSettingsController) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, services.ErrInvalidSettings) {
		message := strings.TrimPrefix(err.Error(), services.ErrInvalidSettings.Error()+": ")
		httpx.Failure(w, http.StatusBadRequest, httpx.CodeValidationError, message+".")
		return
	}
	c.logger.ErrorContext(r.Context(), "settings request failed", slog.String("error", err.Error()))
	httpx.Failure(w, http.StatusInternalServerError, httpx.CodeInternalServerError, "Something went wrong. Please try again.")
}
