package services

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
	"zara/api/internal/framework/security"
)

const sessionTokenBytes = 32

// DefaultSessionService keeps sessions in the sessions table.
type DefaultSessionService struct {
	pool   *pgxpool.Pool
	hasher *security.KeyedHasher
}

// NewSessionService returns a SessionService over pool; tokens are hashed with hasher.
func NewSessionService(pool *pgxpool.Pool, hasher *security.KeyedHasher) *DefaultSessionService {
	return &DefaultSessionService{pool: pool, hasher: hasher}
}

// Start implements SessionService.
func (s *DefaultSessionService) Start(ctx context.Context, userID pgtype.UUID) (Session, error) {
	raw := make([]byte, sessionTokenBytes)
	if _, err := rand.Read(raw); err != nil {
		return Session{}, fmt.Errorf("session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	row, err := db.New(s.pool).InsertSession(ctx, db.InsertSessionParams{
		UserID:          userID,
		TokenHash:       s.tokenHash(token),
		LifetimeSeconds: SessionLifetime.Seconds(),
	})
	if err != nil {
		return Session{}, fmt.Errorf("insert session: %w", err)
	}
	return Session{Token: token, ExpiresAt: row.ExpiresAt.Time}, nil
}

// Resolve implements SessionService.
func (s *DefaultSessionService) Resolve(ctx context.Context, token string) (ResolvedSession, error) {
	if token == "" || len(token) > 128 {
		return ResolvedSession{}, ErrUnauthenticated
	}
	q := db.New(s.pool)
	row, err := q.GetActiveSession(ctx, s.tokenHash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return ResolvedSession{}, ErrUnauthenticated
	}
	if err != nil {
		return ResolvedSession{}, fmt.Errorf("read session: %w", err)
	}
	if row.Status == StatusDisabled {
		// A disabled account keeps no session (plan section 6.1).
		if err := q.DeleteSession(ctx, row.SessionID); err != nil {
			return ResolvedSession{}, fmt.Errorf("end session: %w", err)
		}
		return ResolvedSession{}, ErrUnauthenticated
	}

	permissions, err := effectivePermissions(ctx, q, row.ID)
	if err != nil {
		return ResolvedSession{}, err
	}
	out := ResolvedSession{Principal: Principal{
		SessionID:          row.SessionID,
		UserID:             row.ID,
		Email:              row.Email,
		Role:               row.RoleCode,
		Status:             row.Status,
		MustChangePassword: row.MustChangePassword,
		Permissions:        permissions,
	}}

	expires, err := q.SlideSession(ctx, db.SlideSessionParams{
		ID:                  row.SessionID,
		LifetimeSeconds:     SessionLifetime.Seconds(),
		RefreshAfterSeconds: SessionRefreshInterval.Seconds(),
	})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		// Refreshed less than SessionRefreshInterval ago: nothing to do.
	case err != nil:
		return ResolvedSession{}, fmt.Errorf("slide session: %w", err)
	default:
		t := expires.Time
		out.Refreshed = &t
	}
	return out, nil
}

// End implements SessionService.
func (s *DefaultSessionService) End(ctx context.Context, sessionID pgtype.UUID) error {
	if err := db.New(s.pool).DeleteSession(ctx, sessionID); err != nil {
		return fmt.Errorf("end session: %w", err)
	}
	return nil
}

func (s *DefaultSessionService) tokenHash(token string) []byte {
	return s.hasher.Hash(security.PurposeSessionToken, []byte(token))
}
