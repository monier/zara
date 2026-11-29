package services

import (
	"context"
	"log/slog"
)

// DefaultHealthService probes the injected dependencies on every call; it caches nothing.
type DefaultHealthService struct {
	probes []DependencyProbe
	gate   ReadinessGate
	logger *slog.Logger
}

// NewHealthService returns a HealthService over probes, ready once gate is.
func NewHealthService(probes []DependencyProbe, gate ReadinessGate, logger *slog.Logger) *DefaultHealthService {
	return &DefaultHealthService{probes: probes, gate: gate, logger: logger}
}

// Check implements HealthService.
func (s *DefaultHealthService) Check(ctx context.Context) HealthOutputs {
	out := HealthOutputs{Healthy: true, Dependencies: make([]DependencyStatus, 0, len(s.probes))}
	for _, probe := range s.probes {
		err := probe.Check(ctx)
		if err != nil {
			out.Healthy = false
			s.logger.WarnContext(ctx, "dependency unavailable", slog.String("dependency", probe.Name()), slog.String("error", err.Error()))
		}
		out.Dependencies = append(out.Dependencies, DependencyStatus{Name: probe.Name(), Available: err == nil})
	}
	out.Ready = out.Healthy && s.gate.Ready()
	return out
}
