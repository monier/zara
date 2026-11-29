// Package services is the business layer.
package services

import "context"

// HealthService reports whether this instance and its dependencies can serve requests.
type HealthService interface {
	// Check probes every dependency now; it never fails, it reports.
	Check(ctx context.Context) HealthOutputs
}

// HealthOutputs is the result of one health check.
type HealthOutputs struct {
	// Healthy is true when every dependency answered.
	Healthy bool
	// Ready is true when Healthy and the database schema is fully migrated on this instance.
	Ready bool
	// Dependencies lists each dependency with its availability, in a stable order.
	Dependencies []DependencyStatus
}

// DependencyStatus is one dependency's availability.
type DependencyStatus struct {
	Name      string
	Available bool
}
