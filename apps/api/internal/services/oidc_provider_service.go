package services

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

// OIDCProviderService administers the single sign-on providers (plan section 5, Global-ReadWrite).
// The client secret is write-only: it is sealed under a key derived from APP_SECRET and no output
// carries it — only whether one is set.
type OIDCProviderService interface {
	// List returns every provider, enabled or not.
	List(ctx context.Context) ([]OIDCProvider, error)
	// Enabled returns the providers shown on the sign-in screen: id and name only.
	Enabled(ctx context.Context) ([]OIDCProviderSummary, error)
	// Create adds a provider.
	Create(ctx context.Context, actor pgtype.UUID, in OIDCProviderInputs) (OIDCProvider, error)
	// Update replaces every field; a nil ClientSecret keeps the stored one, an empty one removes it.
	// Changing the issuer of a provider with accounts is ErrProviderInUse.
	Update(ctx context.Context, actor pgtype.UUID, id pgtype.UUID, in OIDCProviderInputs) (OIDCProvider, error)
	// Delete removes a provider with no account (ErrProviderInUse otherwise; disable it instead).
	Delete(ctx context.Context, id pgtype.UUID) error
}

// OIDCProviderInputs is a provider as the administrator edits it.
type OIDCProviderInputs struct {
	Name     string
	Issuer   string
	ClientID string
	// ClientSecret is nil to keep the stored secret (update), or the new value ("" = public client).
	ClientSecret *string
	Enabled      bool
}

// OIDCProvider describes a provider to the administration — never its secret.
type OIDCProvider struct {
	ID              string
	Name            string
	Issuer          string
	ClientID        string
	ClientSecretSet bool
	Enabled         bool
	// Accounts counts the accounts that sign in through the provider.
	Accounts int64
}

// OIDCProviderSummary is what the sign-in screen needs to draw a button.
type OIDCProviderSummary struct {
	ID   string
	Name string
}
