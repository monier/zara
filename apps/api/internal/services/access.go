package services

import (
	"context"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/db"
)

// Permission codes, seeded by migration (plan section 4, deviation D-3).
const (
	PermissionGlobalReadWrite = "Global-ReadWrite"
	PermissionVaultRead       = "Vault-Read"
	PermissionVaultWrite      = "Vault-Write"
)

// Role codes, seeded by migration.
const (
	RoleSuperAdmin = "SuperAdmin"
	RoleStandard   = "Standard"
)

// Account statuses.
const (
	StatusPending  = "pending"
	StatusActive   = "active"
	StatusDisabled = "disabled"
)

// AuthMethodPassword marks an account signing in with a password-derived auth key.
const AuthMethodPassword = "password"

// AuthMethodOIDC marks an account signing in through an OpenID Connect provider (plan section 6.1).
const AuthMethodOIDC = "oidc"

// Principal is the caller of an authenticated request, resolved from its session on every request.
type Principal struct {
	SessionID          pgtype.UUID
	UserID             pgtype.UUID
	Email              string
	Role               string
	Status             string
	MustChangePassword bool
	// Permissions is the effective permission set, from effectivePermissions — never another query.
	Permissions []string
}

// HasPermission is the one permission check (runner iam-model → Hierarchy): Global-ReadWrite
// passes every check; otherwise the required code itself must be held. Global-ReadOnly and the
// tenant rungs do not exist in this mono-tenant model (deviation D-3).
func HasPermission(permissions []string, required string) bool {
	if slices.Contains(permissions, PermissionGlobalReadWrite) {
		return true
	}
	return slices.Contains(permissions, required)
}

// effectivePermissions is the single derivation of a user's permission set, used by the request
// guard, sign-in and /auth/me alike. Only an active account's role grants anything.
func effectivePermissions(ctx context.Context, q *db.Queries, userID pgtype.UUID) ([]string, error) {
	permissions, err := q.ListEffectivePermissions(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("effective permissions: %w", err)
	}
	if permissions == nil {
		permissions = []string{}
	}
	return permissions, nil
}
