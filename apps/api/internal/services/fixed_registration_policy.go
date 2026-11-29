package services

import "context"

// FixedRegistrationPolicy answers a constant. Production wires DefaultSettingsService
// (registration.autoApprove); tests use this to pin the answer.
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
