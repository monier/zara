package controllers

import (
	"log/slog"
	"net/http"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// ConfigController serves GET /api/v1/config — public by design: a browser needs the instance
// salt and the KDF parameters before anyone signs in, and they are not secrets (plan section 5).
type ConfigController struct {
	instance services.InstanceService
	logger   *slog.Logger
}

// NewConfigController returns the controller.
func NewConfigController(instance services.InstanceService, logger *slog.Logger) *ConfigController {
	return &ConfigController{instance: instance, logger: logger}
}

// Get answers GET /api/v1/config.
func (c *ConfigController) Get(w http.ResponseWriter, r *http.Request) {
	out, err := c.instance.Config(r.Context())
	if err != nil {
		c.logger.ErrorContext(r.Context(), "config failed", slog.String("error", err.Error()))
		httpx.Failure(w, http.StatusServiceUnavailable, httpx.CodeServiceUnavailable, "Please try again in a moment.")
		return
	}
	httpx.Success(w, http.StatusOK, ConfigResponse{
		InstanceSalt: out.InstanceSalt,
		KdfParams:    toKdfParamsPayload(out.KdfParams),
		SSOProviders: toSSOProviderPayloads(out.SSOProviders),
		HasAccounts:  out.HasAccounts,
		AutoApprove:  out.AutoApprove,
	})
}

func toSSOProviderPayloads(in []services.OIDCProviderSummary) []SSOProviderPayload {
	out := make([]SSOProviderPayload, 0, len(in))
	for _, p := range in {
		out = append(out, SSOProviderPayload{ID: p.ID, Name: p.Name})
	}
	return out
}
