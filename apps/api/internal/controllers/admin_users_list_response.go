package controllers

import (
	"time"

	"zara/api/internal/services"
)

// AdminUserListItem is one account as the administration shows it: a row of GET
// /api/v1/admin/users (data.items) and the data.user of every other user route. It never carries
// key material or a hash.
type AdminUserListItem struct {
	// ID is the account's identifier.
	ID string `json:"id"`
	// Email is the account's email.
	Email string `json:"email"`
	// Role is "SuperAdmin" or "Standard".
	Role string `json:"role"`
	// Status is "pending", "active" or "disabled".
	Status string `json:"status"`
	// AuthMethod is "password" or "oidc".
	AuthMethod string `json:"authMethod"`
	// MustChangePassword is true until the account replaces its temporary password.
	MustChangePassword bool `json:"mustChangePassword"`
	// LastAdministrator is true for the only active Global-ReadWrite account, which cannot be
	// demoted, disabled or deleted.
	LastAdministrator bool `json:"lastAdministrator"`
	// CreatedAt is when the account was registered (RFC 3339, UTC).
	CreatedAt string `json:"createdAt"`
	// LastSignInAt is the last successful sign-in (RFC 3339, UTC), or null.
	LastSignInAt *string `json:"lastSignInAt"`
}

// AdminUserResponse is the data of the single-account administration routes.
type AdminUserResponse struct {
	// User is the account after the change.
	User AdminUserListItem `json:"user"`
}

func toAdminUserListItem(u services.UserSummary) AdminUserListItem {
	return AdminUserListItem{
		ID: u.ID, Email: u.Email, Role: u.Role, Status: u.Status, AuthMethod: u.AuthMethod,
		MustChangePassword: u.MustChangePassword, LastAdministrator: u.LastAdministrator,
		CreatedAt: u.CreatedAt.UTC().Format(time.RFC3339), LastSignInAt: formatOptionalTime(u.LastSignInAt),
	}
}
