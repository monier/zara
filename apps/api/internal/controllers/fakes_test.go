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

type fakeUserAdmin struct{}

func (fakeUserAdmin) List(context.Context, services.ListUsersInputs) (services.ListUsersOutputs, error) {
	return services.ListUsersOutputs{Items: []services.UserSummary{{ID: "u1", Email: "admin@example.test", Role: "SuperAdmin", Status: "active", AuthMethod: "password", CreatedAt: time.Unix(0, 0)}}, Total: 1}, nil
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
