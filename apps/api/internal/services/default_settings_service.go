package services

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
)

// DefaultSettingsService keeps the settings in the settings table. It also serves as the
// RegistrationPolicy, so automatic approval follows registration.autoApprove.
type DefaultSettingsService struct {
	pool *pgxpool.Pool
}

// NewSettingsService returns the settings service.
func NewSettingsService(pool *pgxpool.Pool) *DefaultSettingsService {
	return &DefaultSettingsService{pool: pool}
}

// Settings implements SettingsService. A missing key reads as its default; a value outside its
// bounds is clamped (the bounds are law, whatever a row says).
func (s *DefaultSettingsService) Settings(ctx context.Context) (Settings, error) {
	rows, err := db.New(s.pool).ListSettings(ctx, SettingKeys)
	if err != nil {
		return Settings{}, fmt.Errorf("read settings: %w", err)
	}
	out := DefaultSettings
	for _, row := range rows {
		if err := out.set(row.Key, row.Value); err != nil {
			return Settings{}, err
		}
	}
	return out.clamped(), nil
}

// Update implements SettingsService.
func (s *DefaultSettingsService) Update(ctx context.Context, actor pgtype.UUID, in Settings) (Settings, error) {
	if err := in.Validate(); err != nil {
		return Settings{}, err
	}
	values := map[string]any{SettingAutoApprove: in.AutoApprove}
	for key, value := range in.numbers() {
		values[key] = value
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Settings{}, fmt.Errorf("update settings: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)
	for _, key := range SettingKeys {
		raw, err := json.Marshal(values[key])
		if err != nil {
			return Settings{}, fmt.Errorf("encode %s: %w", key, err)
		}
		if err := q.UpsertSetting(ctx, db.UpsertSettingParams{Key: key, Value: raw, Actor: uuidString(actor)}); err != nil {
			return Settings{}, fmt.Errorf("update %s: %w", key, err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Settings{}, fmt.Errorf("update settings commit: %w", err)
	}
	return s.Settings(ctx)
}

// AutoApprove implements RegistrationPolicy over registration.autoApprove.
func (s *DefaultSettingsService) AutoApprove(ctx context.Context) (bool, error) {
	settings, err := s.Settings(ctx)
	if err != nil {
		return false, err
	}
	return settings.AutoApprove, nil
}

func (s *Settings) set(key string, raw []byte) error {
	if key == SettingAutoApprove {
		if err := json.Unmarshal(raw, &s.AutoApprove); err != nil {
			return fmt.Errorf("stored %s: %w", key, err)
		}
		return nil
	}
	var value int64
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("stored %s: %w", key, err)
	}
	switch key {
	case SettingTextItemBytes:
		s.TextItemBytes = value
	case SettingFileBytes:
		s.FileBytes = value
	case SettingVaultBytes:
		s.VaultBytes = value
	case SettingItemsPerVault:
		s.ItemsPerVault = value
	case SettingDefaultLifetimeHours:
		s.DefaultLifetimeHours = value
	case SettingMaxLifetimeHours:
		s.MaxLifetimeHours = value
	case SettingAccountRetentionDays:
		s.AccountRetentionDays = value
	}
	return nil
}
