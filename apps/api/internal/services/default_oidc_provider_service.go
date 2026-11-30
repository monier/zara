package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/security"
)

// Bounds of a provider's fields (also CHECKs of migration 00009).
const (
	MaxProviderNameLength     = 60
	MaxProviderIssuerLength   = 300
	MaxProviderClientIDLength = 255
	MaxProviderSecretLength   = 1024
)

// DefaultOIDCProviderService implements OIDCProviderService over PostgreSQL.
type DefaultOIDCProviderService struct {
	pool      *pgxpool.Pool
	box       *security.SecretBox
	allowHTTP bool
	logger    *slog.Logger
}

// NewOIDCProviderService returns the provider administration. allowHTTP accepts http issuers (the
// dev-only simulator, ZARA_DEV_OIDC_HTTP).
func NewOIDCProviderService(pool *pgxpool.Pool, box *security.SecretBox, allowHTTP bool, logger *slog.Logger) *DefaultOIDCProviderService {
	return &DefaultOIDCProviderService{pool: pool, box: box, allowHTTP: allowHTTP, logger: logger}
}

// ValidateIssuer accepts an absolute https URL (http only when allowHTTP) with a host and no query,
// fragment or user info — what OpenID Connect discovery requires of an issuer.
func ValidateIssuer(issuer string, allowHTTP bool) error {
	u, err := url.Parse(issuer)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.HasSuffix(issuer, "?") {
		return fmt.Errorf("%w: issuer must be an absolute URL without query or fragment", ErrInvalidProvider)
	}
	if u.Scheme != "https" && !(allowHTTP && u.Scheme == "http") {
		return fmt.Errorf("%w: issuer must use https", ErrInvalidProvider)
	}
	return nil
}

func (s *DefaultOIDCProviderService) clean(in OIDCProviderInputs) (OIDCProviderInputs, error) {
	in.Name = strings.TrimSpace(in.Name)
	in.Issuer = strings.TrimSpace(in.Issuer)
	in.ClientID = strings.TrimSpace(in.ClientID)
	switch {
	case in.Name == "" || utf8.RuneCountInString(in.Name) > MaxProviderNameLength:
		return in, fmt.Errorf("%w: name must have 1 to %d characters", ErrInvalidProvider, MaxProviderNameLength)
	case len(in.Issuer) > MaxProviderIssuerLength:
		return in, fmt.Errorf("%w: issuer is longer than %d characters", ErrInvalidProvider, MaxProviderIssuerLength)
	case in.ClientID == "" || len(in.ClientID) > MaxProviderClientIDLength:
		return in, fmt.Errorf("%w: client id must have 1 to %d characters", ErrInvalidProvider, MaxProviderClientIDLength)
	case in.ClientSecret != nil && len(*in.ClientSecret) > MaxProviderSecretLength:
		return in, fmt.Errorf("%w: client secret is longer than %d characters", ErrInvalidProvider, MaxProviderSecretLength)
	}
	return in, ValidateIssuer(in.Issuer, s.allowHTTP)
}

func (s *DefaultOIDCProviderService) seal(id pgtype.UUID, secret string) ([]byte, error) {
	if secret == "" {
		return nil, nil
	}
	return s.box.Seal(security.PurposeOIDCClientSecret, id.Bytes[:], []byte(secret))
}

func describeProvider(row db.OidcProvider, accounts int64) OIDCProvider {
	return OIDCProvider{
		ID: uuidString(row.ID), Name: row.Name, Issuer: row.Issuer, ClientID: row.ClientID,
		ClientSecretSet: len(row.EncClientSecret) > 0, Enabled: row.Enabled, Accounts: accounts,
	}
}

// List implements OIDCProviderService.
func (s *DefaultOIDCProviderService) List(ctx context.Context) ([]OIDCProvider, error) {
	q := db.New(s.pool)
	rows, err := q.ListOidcProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	out := make([]OIDCProvider, 0, len(rows))
	for _, row := range rows {
		n, err := q.CountOidcProviderAccounts(ctx, row.ID)
		if err != nil {
			return nil, fmt.Errorf("count provider accounts: %w", err)
		}
		out = append(out, describeProvider(row, n))
	}
	return out, nil
}

// Enabled implements OIDCProviderService.
func (s *DefaultOIDCProviderService) Enabled(ctx context.Context) ([]OIDCProviderSummary, error) {
	rows, err := db.New(s.pool).ListEnabledOidcProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("enabled providers: %w", err)
	}
	out := make([]OIDCProviderSummary, 0, len(rows))
	for _, row := range rows {
		out = append(out, OIDCProviderSummary{ID: uuidString(row.ID), Name: row.Name})
	}
	return out, nil
}

// Create implements OIDCProviderService.
func (s *DefaultOIDCProviderService) Create(ctx context.Context, actor pgtype.UUID, in OIDCProviderInputs) (OIDCProvider, error) {
	in, err := s.clean(in)
	if err != nil {
		return OIDCProvider{}, err
	}
	id, err := newUUID()
	if err != nil {
		return OIDCProvider{}, err
	}
	secret := ""
	if in.ClientSecret != nil {
		secret = *in.ClientSecret
	}
	sealed, err := s.seal(id, secret)
	if err != nil {
		return OIDCProvider{}, err
	}
	row, err := db.New(s.pool).InsertOidcProvider(ctx, db.InsertOidcProviderParams{
		ID: id, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID, EncClientSecret: sealed,
		Enabled: in.Enabled, Actor: uuidString(actor),
	})
	if err != nil {
		return OIDCProvider{}, fmt.Errorf("insert provider: %w", err)
	}
	s.logger.InfoContext(ctx, "sso provider added", slog.String("providerId", uuidString(id)), slog.String("actor", uuidString(actor)))
	return describeProvider(row, 0), nil
}

// Update implements OIDCProviderService.
func (s *DefaultOIDCProviderService) Update(ctx context.Context, actor pgtype.UUID, id pgtype.UUID, in OIDCProviderInputs) (OIDCProvider, error) {
	in, err := s.clean(in)
	if err != nil {
		return OIDCProvider{}, err
	}
	var out OIDCProvider
	err = inTx(ctx, s.pool, func(q *db.Queries) error {
		current, err := q.GetOidcProviderForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("read provider: %w", err)
		}
		accounts, err := q.CountOidcProviderAccounts(ctx, id)
		if err != nil {
			return fmt.Errorf("count provider accounts: %w", err)
		}
		if accounts > 0 && current.Issuer != in.Issuer {
			return ErrProviderInUse
		}
		sealed := current.EncClientSecret
		if in.ClientSecret != nil {
			if sealed, err = s.seal(id, *in.ClientSecret); err != nil {
				return err
			}
		}
		row, err := q.UpdateOidcProvider(ctx, db.UpdateOidcProviderParams{
			ID: id, Name: in.Name, Issuer: in.Issuer, ClientID: in.ClientID, EncClientSecret: sealed,
			Enabled: in.Enabled, Actor: uuidString(actor),
		})
		if err != nil {
			return fmt.Errorf("update provider: %w", err)
		}
		out = describeProvider(row, accounts)
		return nil
	})
	if err != nil {
		return OIDCProvider{}, err
	}
	s.logger.InfoContext(ctx, "sso provider changed", slog.String("providerId", uuidString(id)), slog.String("actor", uuidString(actor)),
		slog.Bool("enabled", out.Enabled), slog.Bool("secretReplaced", in.ClientSecret != nil))
	return out, nil
}

// Delete implements OIDCProviderService.
func (s *DefaultOIDCProviderService) Delete(ctx context.Context, id pgtype.UUID) error {
	return inTx(ctx, s.pool, func(q *db.Queries) error {
		if _, err := q.GetOidcProviderForUpdate(ctx, id); errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return fmt.Errorf("read provider: %w", err)
		}
		accounts, err := q.CountOidcProviderAccounts(ctx, id)
		if err != nil {
			return fmt.Errorf("count provider accounts: %w", err)
		}
		if accounts > 0 {
			return ErrProviderInUse
		}
		if err := q.DeleteOidcProvider(ctx, id); err != nil {
			return fmt.Errorf("delete provider: %w", err)
		}
		return nil
	})
}

// clientSecret opens a provider's stored client secret ("" for a public client).
func (s *DefaultOIDCProviderService) clientSecret(row db.OidcProvider) (string, error) {
	if len(row.EncClientSecret) == 0 {
		return "", nil
	}
	plain, err := s.box.Open(security.PurposeOIDCClientSecret, row.ID.Bytes[:], row.EncClientSecret)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}
