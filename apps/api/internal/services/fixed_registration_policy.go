package services

import "context"

// FixedRegistrationPolicy answers a constant. Until the settings work (draft 4) reads
// registration.autoApprove from the database, the composition root wires it with false: every
// registration after the first waits for approval.
type FixedRegistrationPolicy struct {
	autoApprove bool
}

// NewFixedRegistrationPolicy returns a policy that always answers autoApprove.
func NewFixedRegistrationPolicy(autoApprove bool) *FixedRegistrationPolicy {
	return &FixedRegistrationPolicy{autoApprove: autoApprove}
}

// AutoApprove implements RegistrationPolicy.
func (p *FixedRegistrationPolicy) AutoApprove(context.Context) (bool, error) {
	return p.autoApprove, nil
}
