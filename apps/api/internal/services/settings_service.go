package services

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

// SettingsService is the one typed accessor of the UI-managed settings (plan section 9.1). Every
// consumer — registration, the limits of the vault routes, the retention jobs — reads through
// Settings; only administration writes through Update.
type SettingsService interface {
	// Settings returns the current values, read from the database on every call (no cache).
	Settings(ctx context.Context) (Settings, error)
	// Update replaces every value after Validate; ErrInvalidSettings names the broken rule.
	Update(ctx context.Context, actor pgtype.UUID, in Settings) (Settings, error)
}
