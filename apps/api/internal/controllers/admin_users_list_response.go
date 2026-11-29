package controllers

// AdminUserListItem is one row of GET /api/v1/admin/users (data.items). It carries no key
// material and no hash.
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
	// CreatedAt is when the account was registered (RFC 3339, UTC).
	CreatedAt string `json:"createdAt"`
	// LastSignInAt is the last successful sign-in (RFC 3339, UTC), or null.
	LastSignInAt *string `json:"lastSignInAt"`
}
