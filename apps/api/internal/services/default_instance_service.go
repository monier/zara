package services

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
)

const instanceSaltKey = "instance.salt"

// DefaultInstanceService reads the instance facts from the database on every call (no cache).
type DefaultInstanceService struct {
	pool      *pgxpool.Pool
	policy    RegistrationPolicy
	providers OIDCProviderService
}

// NewInstanceService returns the instance service.
func NewInstanceService(pool *pgxpool.Pool, policy RegistrationPolicy) *DefaultInstanceService {
	return &DefaultInstanceService{pool: pool, policy: policy}
}

// WithSSO lists the enabled single sign-on providers in the configuration; nil (the default, or
// PUBLIC_URL unset) lists none.
func (s *DefaultInstanceService) WithSSO(providers OIDCProviderService) *DefaultInstanceService {
	s.providers = providers
	return s
}

// Config implements InstanceService.
func (s *DefaultInstanceService) Config(ctx context.Context) (InstanceOutputs, error) {
	q := db.New(s.pool)
	raw, err := q.GetSetting(ctx, instanceSaltKey)
	if err != nil {
		return InstanceOutputs{}, fmt.Errorf("instance salt: %w", err)
	}
	var salt string
	if err := json.Unmarshal(raw, &salt); err != nil {
		return InstanceOutputs{}, fmt.Errorf("instance salt: %w", err)
	}
	exists, err := q.AnyUserExists(ctx)
	if err != nil {
		return InstanceOutputs{}, fmt.Errorf("accounts: %w", err)
	}
	autoApprove, err := s.policy.AutoApprove(ctx)
	if err != nil {
		return InstanceOutputs{}, fmt.Errorf("registration policy: %w", err)
	}
	providers := []OIDCProviderSummary{}
	if s.providers != nil {
		if providers, err = s.providers.Enabled(ctx); err != nil {
			return InstanceOutputs{}, err
		}
	}
	return InstanceOutputs{InstanceSalt: salt, KdfParams: DefaultKdfParams, HasAccounts: exists, AutoApprove: autoApprove,
		SSOProviders: providers}, nil
}
