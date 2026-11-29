package services

import "context"

// RegistrationPolicy decides whether a registration after the first is active at once.
type RegistrationPolicy interface {
	// AutoApprove reports the "approve automatically" setting (plan section 9.1).
	AutoApprove(ctx context.Context) (bool, error)
}
