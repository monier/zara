package services

import (
	"context"
	"time"
)

// UserAdminService is the administration of accounts (Global-ReadWrite only). This draft lists
// accounts; approving, creating, changing and deleting arrive with the administration work.
type UserAdminService interface {
	// List returns one page of accounts, pending registrations first, optionally by status.
	List(ctx context.Context, in ListUsersInputs) (ListUsersOutputs, error)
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

// UserSummary is one account as an administrator sees it — never its key material.
type UserSummary struct {
	ID           string
	Email        string
	Role         string
	Status       string
	AuthMethod   string
	CreatedAt    time.Time
	LastSignInAt *time.Time
}
