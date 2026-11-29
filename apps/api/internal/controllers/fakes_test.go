package controllers

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/services"
)

type fakeInstance struct{}

func (fakeInstance) Config(context.Context) (services.InstanceOutputs, error) {
	return services.InstanceOutputs{InstanceSalt: "AAAAAAAAAAAAAAAAAAAAAA", KdfParams: services.DefaultKdfParams}, nil
}

// fakeUserAdmin returns err when set, else a fixed account; it records what it was asked.
type fakeUserAdmin struct {
	err     error
	created services.CreateUserInputs
	updated services.UpdateUserInputs
	reset   services.ResetPasswordInputs
	deleted pgtype.UUID
}

var adminUser = services.UserSummary{ID: "u1", Email: "admin@example.test", Role: "SuperAdmin", Status: "active", AuthMethod: "password",
	LastAdministrator: true, CreatedAt: time.Unix(0, 0)}

func (f *fakeUserAdmin) List(context.Context, services.ListUsersInputs) (services.ListUsersOutputs, error) {
	return services.ListUsersOutputs{Items: []services.UserSummary{adminUser}, Total: 1}, f.err
}
func (f *fakeUserAdmin) Create(_ context.Context, in services.CreateUserInputs) (services.UserSummary, error) {
	f.created = in
	return adminUser, f.err
}
func (f *fakeUserAdmin) Update(_ context.Context, in services.UpdateUserInputs) (services.UserSummary, error) {
	f.updated = in
	return adminUser, f.err
}
func (f *fakeUserAdmin) Approve(context.Context, pgtype.UUID, pgtype.UUID) (services.UserSummary, error) {
	return adminUser, f.err
}
func (f *fakeUserAdmin) Delete(_ context.Context, _ pgtype.UUID, id pgtype.UUID) error {
	f.deleted = id
	return f.err
}
func (f *fakeUserAdmin) ResetPassword(_ context.Context, in services.ResetPasswordInputs) (services.UserSummary, error) {
	f.reset = in
	return adminUser, f.err
}

// fakeSettings validates like the real service and keeps the last update.
type fakeSettings struct {
	current services.Settings
}

func (f *fakeSettings) Settings(context.Context) (services.Settings, error) { return f.current, nil }
func (f *fakeSettings) Update(_ context.Context, _ pgtype.UUID, in services.Settings) (services.Settings, error) {
	if err := in.Validate(); err != nil {
		return services.Settings{}, err
	}
	f.current = in
	return in, nil
}

// fakeSessions maps tokens to principals.
type fakeSessions struct {
	byToken map[string]services.Principal
}

func (f *fakeSessions) Start(context.Context, pgtype.UUID) (services.Session, error) {
	return services.Session{Token: "tok", ExpiresAt: time.Now().Add(services.SessionLifetime)}, nil
}

func (f *fakeSessions) Resolve(_ context.Context, token string) (services.ResolvedSession, error) {
	p, ok := f.byToken[token]
	if !ok {
		return services.ResolvedSession{}, services.ErrUnauthenticated
	}
	return services.ResolvedSession{Principal: p}, nil
}

func (f *fakeSessions) End(context.Context, pgtype.UUID) error { return nil }

// fakeAccounts returns err when set, else a fixed account.
type fakeAccounts struct {
	err       error
	lastEmail string
	signedOut bool
}

var account = services.AccountOutputs{ID: "u1", Email: "admin@example.test", Role: "SuperAdmin", Status: "active", AuthMethod: "password",
	Permissions: []string{"Global-ReadWrite"}, KdfSalt: make([]byte, 16), KdfParams: services.DefaultKdfParams, WrappedAccountKey: make([]byte, 60)}

func (f *fakeAccounts) result() (services.SignInOutputs, error) {
	if f.err != nil {
		return services.SignInOutputs{}, f.err
	}
	return services.SignInOutputs{Account: account, Session: services.Session{Token: "new-token", ExpiresAt: time.Now().Add(services.SessionLifetime)}}, nil
}

func (f *fakeAccounts) Prelogin(_ context.Context, email, _ string) (services.PreloginOutputs, error) {
	f.lastEmail = email
	return services.PreloginOutputs{KdfSalt: make([]byte, 16), KdfParams: services.DefaultKdfParams}, f.err
}
func (f *fakeAccounts) Register(_ context.Context, in services.RegisterInputs) (services.SignInOutputs, error) {
	f.lastEmail = in.Email
	return f.result()
}
func (f *fakeAccounts) SignIn(_ context.Context, in services.SignInInputs) (services.SignInOutputs, error) {
	f.lastEmail = in.Email
	return f.result()
}
func (f *fakeAccounts) SignOut(context.Context, pgtype.UUID) error { f.signedOut = true; return nil }
func (f *fakeAccounts) Account(context.Context, pgtype.UUID) (services.AccountOutputs, error) {
	return account, f.err
}
func (f *fakeAccounts) ChangeKeys(context.Context, services.ChangeKeysInputs) (services.AccountOutputs, error) {
	return account, f.err
}
