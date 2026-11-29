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
	pool   *pgxpool.Pool
	policy RegistrationPolicy
}

// NewInstanceService returns the instance service.
func NewInstanceService(pool *pgxpool.Pool, policy RegistrationPolicy) *DefaultInstanceService {
	return &DefaultInstanceService{pool: pool, policy: policy}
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
	return InstanceOutputs{InstanceSalt: salt, KdfParams: DefaultKdfParams, HasAccounts: exists, AutoApprove: autoApprove}, nil
}
