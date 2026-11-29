// Package controllers is the HTTP entry layer.
package controllers

import (
	"net/http"

	"zara/api/internal/framework/httpx"
	"zara/api/internal/services"
)

// HealthController serves the unauthenticated health and readiness endpoints (the standard
// exceptions to authentication in the runner's api-conventions).
type HealthController struct {
	health  services.HealthService
	version string
}

// NewHealthController returns the controller.
func NewHealthController(health services.HealthService, version string) *HealthController {
	return &HealthController{health: health, version: version}
}

// Health answers GET /api/v1/health: always 200, reporting each dependency.
func (c *HealthController) Health(w http.ResponseWriter, r *http.Request) {
	out := c.health.Check(r.Context())
	state := "Healthy"
	if !out.Healthy {
		state = "Degraded"
	}
	deps := make([]HealthDependency, 0, len(out.Dependencies))
	for _, d := range out.Dependencies {
		deps = append(deps, HealthDependency{Name: d.Name, Available: d.Available})
	}
	httpx.Success(w, http.StatusOK, HealthResponse{App: "zara-api", Version: c.version, State: state, Dependencies: deps})
}

// Ready answers GET /api/v1/ready: 200 when the database answers and is migrated, else 503.
func (c *HealthController) Ready(w http.ResponseWriter, r *http.Request) {
	if !c.health.Check(r.Context()).Ready {
		httpx.Failure(w, http.StatusServiceUnavailable, httpx.CodeServiceUnavailable, "Not ready yet.")
		return
	}
	httpx.Success(w, http.StatusOK, ReadyResponse{Ready: true})
}
