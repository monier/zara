package services

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/db"
)

// DefaultUserAdminService implements UserAdminService.
type DefaultUserAdminService struct {
	pool *pgxpool.Pool
}

// NewUserAdminService returns the user administration service.
func NewUserAdminService(pool *pgxpool.Pool) *DefaultUserAdminService {
	return &DefaultUserAdminService{pool: pool}
}

// List implements UserAdminService.
func (s *DefaultUserAdminService) List(ctx context.Context, in ListUsersInputs) (ListUsersOutputs, error) {
	q := db.New(s.pool)
	status := pgtype.Text{String: in.Status, Valid: in.Status != ""}
	total, err := q.CountUsers(ctx, status)
	if err != nil {
		return ListUsersOutputs{}, fmt.Errorf("count users: %w", err)
	}
	rows, err := q.ListUsers(ctx, db.ListUsersParams{Status: status, Skip: int32(in.Skip), Take: int32(in.Take)})
	if err != nil {
		return ListUsersOutputs{}, fmt.Errorf("list users: %w", err)
	}
	out := ListUsersOutputs{Items: make([]UserSummary, 0, len(rows)), Total: int(total)}
	for _, row := range rows {
		summary := UserSummary{
			ID:         uuidString(row.ID),
			Email:      row.Email,
			Role:       row.RoleCode,
			Status:     row.Status,
			AuthMethod: row.AuthMethod,
			CreatedAt:  row.CreatedAt.Time,
		}
		if row.LastSignInAt.Valid {
			t := row.LastSignInAt.Time
			summary.LastSignInAt = &t
		}
		out.Items = append(out.Items, summary)
	}
	return out, nil
}
