package services

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
)

// AccountService registers accounts and signs them in. It receives only what plan section 3.1
// lets the server hold: an auth key (hashed with Argon2id before it is stored or compared), the
// KDF salt and parameters, and the wrapped account key. Never a password or an unwrapped key.
type AccountService interface {
	// Prelogin returns the KDF salt and parameters for email — a deterministic fake for an unknown
	// email, so the answer never reveals whether an account exists.
	Prelogin(ctx context.Context, email, clientAddress string) (PreloginOutputs, error)
	// Register creates an account and a session. The first account of the instance becomes an
	// active SuperAdmin; later ones are Standard and pending unless automatic approval is on.
	Register(ctx context.Context, in RegisterInputs) (SignInOutputs, error)
	// SignIn checks the auth key and issues a session. Wrong key, unknown email and disabled
	// account all return ErrInvalidCredentials.
	SignIn(ctx context.Context, in SignInInputs) (SignInOutputs, error)
	// SignOut ends the given session.
	SignOut(ctx context.Context, sessionID pgtype.UUID) error
	// Account returns the account behind userID with its fresh effective permissions.
	Account(ctx context.Context, userID pgtype.UUID) (AccountOutputs, error)
	// SignInWithIdentity signs in the account of a verified single sign-on identity, registering it
	// under the registration rules when the identity is new. A disabled account gets
	// ErrInvalidCredentials.
	SignInWithIdentity(ctx context.Context, in IdentityInputs) (SignInOutputs, error)
	// ChangeKeys replaces the auth key and the wrapped account key after a password change, clears
	// mustChangePassword and ends the account's other sessions.
	ChangeKeys(ctx context.Context, in ChangeKeysInputs) (AccountOutputs, error)
}

// PreloginOutputs is what the browser needs to derive its keys.
type PreloginOutputs struct {
	KdfSalt   []byte
	KdfParams KdfParams
}

// RegisterInputs is a registration as the browser sends it.
type RegisterInputs struct {
	Email             string
	AuthKey           []byte
	KdfSalt           []byte
	KdfParams         KdfParams
	WrappedAccountKey []byte
	ClientAddress     string
}

// SignInInputs is a sign-in as the browser sends it.
type SignInInputs struct {
	Email         string
	AuthKey       []byte
	ClientAddress string
}

// IdentityInputs is an identity an identity provider vouched for (ID token verified).
type IdentityInputs struct {
	ProviderID    pgtype.UUID
	Subject       string
	Email         string
	ClientAddress string
}

// ChangeKeysInputs replaces an account's key material.
type ChangeKeysInputs struct {
	UserID            pgtype.UUID
	SessionID         pgtype.UUID
	CurrentAuthKey    []byte
	AuthKey           []byte
	KdfSalt           []byte
	KdfParams         KdfParams
	WrappedAccountKey []byte
	ClientAddress     string
}

// AccountOutputs describes an account to its owner.
type AccountOutputs struct {
	ID                 string
	Email              string
	Role               string
	Status             string
	AuthMethod         string
	MustChangePassword bool
	Permissions        []string
	KdfSalt            []byte
	KdfParams          KdfParams
	WrappedAccountKey  []byte
}

// SignInOutputs is an account with the session just issued for it.
type SignInOutputs struct {
	Account AccountOutputs
	Session Session
}
