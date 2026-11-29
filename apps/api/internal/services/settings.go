package services

import (
	"errors"
	"fmt"
	"time"
)

// Byte units used by the limits.
const (
	MiB int64 = 1 << 20
	GiB int64 = 1 << 30
)

// HardMaxLifetimeHours is the ceiling of a vault's life after its creation (plan constraint 8: never
// more than 7 days). No setting can raise it: Settings.MaxLifetime never answers more.
const HardMaxLifetimeHours = 168

// Setting keys of plan section 9.1, as stored in the settings table.
const (
	SettingAutoApprove          = "registration.autoApprove"
	SettingTextItemBytes        = "limits.textItemBytes"
	SettingFileBytes            = "limits.fileBytes"
	SettingVaultBytes           = "limits.vaultBytes"
	SettingItemsPerVault        = "limits.itemsPerVault"
	SettingDefaultLifetimeHours = "vault.defaultLifetimeHours"
	SettingMaxLifetimeHours     = "vault.maxLifetimeHours"
	SettingAccountRetentionDays = "accounts.retentionDays"
)

// SettingKeys lists every UI-managed key (instance.salt is not one: it is fixed at creation).
var SettingKeys = []string{
	SettingAutoApprove, SettingTextItemBytes, SettingFileBytes, SettingVaultBytes, SettingItemsPerVault,
	SettingDefaultLifetimeHours, SettingMaxLifetimeHours, SettingAccountRetentionDays,
}

// Settings is the typed view of every UI-managed setting (plan section 9.1). It is read through
// SettingsService.Settings — the one accessor — and never cached: every instance reads the
// database, so a change applies everywhere at once and survives restarts.
type Settings struct {
	// AutoApprove makes registrations after the first active at once.
	AutoApprove bool
	// TextItemBytes is the largest text item ciphertext, 1–16 MiB.
	TextItemBytes int64
	// FileBytes is the largest file, 1 MiB–2 GiB.
	FileBytes int64
	// VaultBytes is the largest vault total, 1 MiB–100 GiB.
	VaultBytes int64
	// ItemsPerVault is the most items one vault holds, 1–1000.
	ItemsPerVault int64
	// DefaultLifetimeHours is a new vault's life, 1 to MaxLifetimeHours.
	DefaultLifetimeHours int64
	// MaxLifetimeHours is the longest life a vault can be given, 1–168.
	MaxLifetimeHours int64
	// AccountRetentionDays deletes accounts not signed in for this long, 30–365.
	AccountRetentionDays int64
}

// DefaultSettings are the plan section 9.1 defaults, also seeded by migration 00004.
var DefaultSettings = Settings{
	AutoApprove:          false,
	TextItemBytes:        4 * MiB,
	FileBytes:            2 * GiB,
	VaultBytes:           10 * GiB,
	ItemsPerVault:        100,
	DefaultLifetimeHours: 5,
	MaxLifetimeHours:     HardMaxLifetimeHours,
	AccountRetentionDays: 90,
}

// Bound is the inclusive range of a numeric setting.
type Bound struct {
	Min int64
	Max int64
}

// SettingBounds are the plan section 9.1 bounds, enforced on every write and clamped on every read.
// The lower bounds of the byte limits (1 MiB) are this implementation's choice: the plan gives
// only the upper ones.
var SettingBounds = map[string]Bound{
	SettingTextItemBytes:        {Min: 1 * MiB, Max: 16 * MiB},
	SettingFileBytes:            {Min: 1 * MiB, Max: 2 * GiB},
	SettingVaultBytes:           {Min: 1 * MiB, Max: 100 * GiB},
	SettingItemsPerVault:        {Min: 1, Max: 1000},
	SettingDefaultLifetimeHours: {Min: 1, Max: HardMaxLifetimeHours},
	SettingMaxLifetimeHours:     {Min: 1, Max: HardMaxLifetimeHours},
	SettingAccountRetentionDays: {Min: 30, Max: 365},
}

// ErrInvalidSettings wraps the first rule a settings update broke.
var ErrInvalidSettings = errors.New("invalid settings")

func (s Settings) numbers() map[string]int64 {
	return map[string]int64{
		SettingTextItemBytes:        s.TextItemBytes,
		SettingFileBytes:            s.FileBytes,
		SettingVaultBytes:           s.VaultBytes,
		SettingItemsPerVault:        s.ItemsPerVault,
		SettingDefaultLifetimeHours: s.DefaultLifetimeHours,
		SettingMaxLifetimeHours:     s.MaxLifetimeHours,
		SettingAccountRetentionDays: s.AccountRetentionDays,
	}
}

// Validate reports the first value outside its bounds, or a default lifetime above the maximum.
func (s Settings) Validate() error {
	for _, key := range SettingKeys {
		value, numeric := s.numbers()[key]
		if !numeric {
			continue
		}
		b := SettingBounds[key]
		if value < b.Min || value > b.Max {
			return fmt.Errorf("%w: %s must be between %d and %d", ErrInvalidSettings, key, b.Min, b.Max)
		}
	}
	if s.DefaultLifetimeHours > s.MaxLifetimeHours {
		return fmt.Errorf("%w: %s must not exceed %s", ErrInvalidSettings, SettingDefaultLifetimeHours, SettingMaxLifetimeHours)
	}
	return nil
}

// clamped brings every value into its bounds, so a hand-edited row can never lift a limit past
// the plan's ceiling (168 hours above all).
func (s Settings) clamped() Settings {
	clamp := func(key string, v int64) int64 {
		b := SettingBounds[key]
		return min(max(v, b.Min), b.Max)
	}
	s.TextItemBytes = clamp(SettingTextItemBytes, s.TextItemBytes)
	s.FileBytes = clamp(SettingFileBytes, s.FileBytes)
	s.VaultBytes = clamp(SettingVaultBytes, s.VaultBytes)
	s.ItemsPerVault = clamp(SettingItemsPerVault, s.ItemsPerVault)
	s.MaxLifetimeHours = clamp(SettingMaxLifetimeHours, s.MaxLifetimeHours)
	s.DefaultLifetimeHours = min(clamp(SettingDefaultLifetimeHours, s.DefaultLifetimeHours), s.MaxLifetimeHours)
	s.AccountRetentionDays = clamp(SettingAccountRetentionDays, s.AccountRetentionDays)
	return s
}

// MaxLifetime is the longest life a vault can be given, never above HardMaxLifetimeHours.
func (s Settings) MaxLifetime() time.Duration {
	return time.Duration(min(s.MaxLifetimeHours, HardMaxLifetimeHours)) * time.Hour
}

// DefaultLifetime is a new vault's life, never above MaxLifetime.
func (s Settings) DefaultLifetime() time.Duration {
	return min(time.Duration(s.DefaultLifetimeHours)*time.Hour, s.MaxLifetime())
}
