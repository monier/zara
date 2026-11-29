package services

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// UserAdminService is the administration of accounts (Global-ReadWrite only, plan sections 5 and
// 6.1). Key material it receives was computed in the administrator's browser from a temporary
// password the server never sees; it never returns key material.
//
// Guards: the last active Global-ReadWrite account cannot be demoted, disabled or deleted
// (ErrLastAdministrator, decided under an advisory lock so concurrent changes cannot both pass);
// nobody deletes, disables or resets their own account here (ErrSelfAction).
type UserAdminService interface {
	// List returns one page of accounts, pending registrations first, optionally by status.
	List(ctx context.Context, in ListUsersInputs) (ListUsersOutputs, error)
	// Create adds an active password account that must change its password at first sign-in.
	Create(ctx context.Context, in CreateUserInputs) (UserSummary, error)
	// Update replaces an account's email, role and status (active or disabled). Disabling revokes
	// every session of the account at once. A pending account is approved or rejected instead
	// (ErrAccountPending).
	Update(ctx context.Context, in UpdateUserInputs) (UserSummary, error)
	// Approve activates a pending registration (ErrNotPending otherwise).
	Approve(ctx context.Context, actor, id pgtype.UUID) (UserSummary, error)
	// Delete removes an account, its sessions and its vaults; also the "Reject" of a registration.
	Delete(ctx context.Context, actor, id pgtype.UUID) error
	// ResetPassword replaces a password account's key material with new temporary material,
	// revokes its sessions and deletes its vaults (their key is gone — plan assumption A-4).
	ResetPassword(ctx context.Context, in ResetPasswordInputs) (UserSummary, error)
}

// ListUsersInputs selects a page.
type ListUsersInputs struct {
	// Status filters by account status when not empty.
	Status string
	Skip   int
	Take   int
}

// ListUsersOutputs is one page of accounts.
type ListUsersOutputs struct {
	Items []UserSummary
	Total int
}

// NewKeyMaterial is what a browser derives from a password (plan section 3.1).
type NewKeyMaterial struct {
	AuthKey           []byte
	KdfSalt           []byte
	KdfParams         KdfParams
	WrappedAccountKey []byte
}

// CreateUserInputs is an account created by an administrator.
type CreateUserInputs struct {
	Actor pgtype.UUID
	Email string
	Role  string
	Keys  NewKeyMaterial
}

// UpdateUserInputs replaces the mutable fields of an account.
type UpdateUserInputs struct {
	Actor  pgtype.UUID
	ID     pgtype.UUID
	Email  string
	Role   string
	Status string
}

// ResetPasswordInputs is new temporary key material for an account.
type ResetPasswordInputs struct {
	Actor pgtype.UUID
	ID    pgtype.UUID
	Keys  NewKeyMaterial
}

// UserSummary is one account as an administrator sees it — never its key material.
type UserSummary struct {
	ID                 string
	Email              string
	Role               string
	Status             string
	AuthMethod         string
	MustChangePassword bool
	// LastAdministrator is true for the only active Global-ReadWrite account: it cannot be
	// demoted, disabled or deleted.
	LastAdministrator bool
	CreatedAt         time.Time
	LastSignInAt      *time.Time
}
