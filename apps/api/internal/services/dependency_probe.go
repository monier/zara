package services

import "context"

// DependencyProbe checks one external dependency (the database today).
type DependencyProbe interface {
	// Name is the dependency's stable name, e.g. "postgres".
	Name() string
	// Check returns nil when the dependency answers.
	Check(ctx context.Context) error
}

// ReadinessGate reports whether start-up work this instance needs (migrations) has completed.
type ReadinessGate interface {
	Ready() bool
}
