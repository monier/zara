package controllers

import "zara/api/internal/services"

// SettingsPayload is every UI-managed setting of plan section 9.1: the data of GET and PUT
// /api/v1/admin/settings and the body of PUT (a full replacement — plan section 5's PATCH, mapped
// to PUT). Sizes are bytes. Bounds are enforced by the server (services.SettingBounds).
type SettingsPayload struct {
	Registration RegistrationSettingsPayload `json:"registration"`
	Limits       LimitSettingsPayload        `json:"limits"`
	Vault        VaultSettingsPayload        `json:"vault"`
	Accounts     AccountSettingsPayload      `json:"accounts"`
}

// RegistrationSettingsPayload holds registration.*.
type RegistrationSettingsPayload struct {
	// AutoApprove makes new registrations active at once (registration.autoApprove).
	AutoApprove *bool `json:"autoApprove" validate:"required"`
}

// LimitSettingsPayload holds limits.*.
type LimitSettingsPayload struct {
	// TextItemBytes is the largest text item, 1–16 MiB.
	TextItemBytes int64 `json:"textItemBytes"`
	// FileBytes is the largest file, 1 MiB–2 GiB.
	FileBytes int64 `json:"fileBytes"`
	// VaultBytes is the largest vault total, 1 MiB–100 GiB.
	VaultBytes int64 `json:"vaultBytes"`
	// ItemsPerVault is the most items in one vault, 1–1000.
	ItemsPerVault int64 `json:"itemsPerVault"`
}

// VaultSettingsPayload holds vault.*.
type VaultSettingsPayload struct {
	// DefaultLifetimeHours is a new vault's life, 1 to MaxLifetimeHours.
	DefaultLifetimeHours int64 `json:"defaultLifetimeHours"`
	// MaxLifetimeHours is the longest life a vault can be given, 1–168 (168 is a hard ceiling).
	MaxLifetimeHours int64 `json:"maxLifetimeHours"`
}

// AccountSettingsPayload holds accounts.*.
type AccountSettingsPayload struct {
	// RetentionDays deletes accounts not signed in for this long, 30–365.
	RetentionDays int64 `json:"retentionDays"`
}

func toSettingsPayload(s services.Settings) SettingsPayload {
	autoApprove := s.AutoApprove
	return SettingsPayload{
		Registration: RegistrationSettingsPayload{AutoApprove: &autoApprove},
		Limits: LimitSettingsPayload{
			TextItemBytes: s.TextItemBytes, FileBytes: s.FileBytes, VaultBytes: s.VaultBytes, ItemsPerVault: s.ItemsPerVault,
		},
		Vault:    VaultSettingsPayload{DefaultLifetimeHours: s.DefaultLifetimeHours, MaxLifetimeHours: s.MaxLifetimeHours},
		Accounts: AccountSettingsPayload{RetentionDays: s.AccountRetentionDays},
	}
}

func (p SettingsPayload) toService() services.Settings {
	return services.Settings{
		AutoApprove:          p.Registration.AutoApprove != nil && *p.Registration.AutoApprove,
		TextItemBytes:        p.Limits.TextItemBytes,
		FileBytes:            p.Limits.FileBytes,
		VaultBytes:           p.Limits.VaultBytes,
		ItemsPerVault:        p.Limits.ItemsPerVault,
		DefaultLifetimeHours: p.Vault.DefaultLifetimeHours,
		MaxLifetimeHours:     p.Vault.MaxLifetimeHours,
		AccountRetentionDays: p.Accounts.RetentionDays,
	}
}
