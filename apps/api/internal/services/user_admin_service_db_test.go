package services

// Real-database tests of the administration: settings (bounds, persistence, the 168-hour ceiling,
// automatic approval) and accounts (approve, create, change, reset, delete) with their guards —
// the last active administrator under concurrency above all.

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/database/dbtest"
	"zara/api/internal/framework/security"
)

type adminFixture struct {
	fixture
	admin   SignInOutputs
	adminIn RegisterInputs
	users   *DefaultUserAdminService
}

// newAdminFixture registers the first account (an active SuperAdmin) on a fresh schema.
func newAdminFixture(t *testing.T) adminFixture {
	t.Helper()
	f := newFixture(t, false)
	in := registration(t, "admin@example.test", "198.51.100.1")
	admin, err := f.accounts.Register(context.Background(), in)
	require.NoError(t, err)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return adminFixture{fixture: f, admin: admin, adminIn: in, users: NewUserAdminService(f.pool, logger)}
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	require.NoError(t, id.Scan(s))
	return id
}

func keyMaterial(t *testing.T) NewKeyMaterial {
	return NewKeyMaterial{AuthKey: randomBytes(t, 32), KdfSalt: randomBytes(t, 16), KdfParams: DefaultKdfParams, WrappedAccountKey: randomBytes(t, 60)}
}

func (f adminFixture) adminID(t *testing.T) pgtype.UUID { return mustUUID(t, f.admin.Account.ID) }

// createAdmin adds another active SuperAdmin and returns its id.
func (f adminFixture) createAdmin(t *testing.T, email string) pgtype.UUID {
	t.Helper()
	out, err := f.users.Create(context.Background(), CreateUserInputs{Actor: f.adminID(t), Email: email, Role: RoleSuperAdmin, Keys: keyMaterial(t)})
	require.NoError(t, err)
	return mustUUID(t, out.ID)
}

func TestSettings_StartAtThePlanDefaults(t *testing.T) {
	schema := dbtest.NewSchema(t)
	got, err := NewSettingsService(schema.Pool).Settings(context.Background())
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings, got)
	assert.Equal(t, int64(4*MiB), got.TextItemBytes)
	assert.Equal(t, int64(168), got.MaxLifetimeHours)
}

func TestSettings_AChangeIsStoredAndSeenByAnotherInstance(t *testing.T) {
	schema := dbtest.NewSchema(t)
	ctx := context.Background()
	want := DefaultSettings
	want.AutoApprove = true
	want.TextItemBytes = 2 * MiB
	want.ItemsPerVault = 7
	want.DefaultLifetimeHours = 2
	want.MaxLifetimeHours = 24
	want.AccountRetentionDays = 30

	got, err := NewSettingsService(schema.Pool).Update(ctx, pgtype.UUID{}, want)
	require.NoError(t, err)
	assert.Equal(t, want, got)

	// A fresh service holds nothing in memory: it is what a restarted instance sees.
	again, err := NewSettingsService(schema.Pool).Settings(ctx)
	require.NoError(t, err)
	assert.Equal(t, want, again)
}

func TestSettings_RefuseValuesOutsideTheirBounds(t *testing.T) {
	schema := dbtest.NewSchema(t)
	svc := NewSettingsService(schema.Pool)
	cases := map[string]func(*Settings){
		"169 hours":               func(s *Settings) { s.MaxLifetimeHours = 169 },
		"zero hours":              func(s *Settings) { s.MaxLifetimeHours = 0 },
		"default above maximum":   func(s *Settings) { s.MaxLifetimeHours = 10; s.DefaultLifetimeHours = 11 },
		"text item over 16 MiB":   func(s *Settings) { s.TextItemBytes = 16*MiB + 1 },
		"file over 2 GiB":         func(s *Settings) { s.FileBytes = 2*GiB + 1 },
		"vault over 100 GiB":      func(s *Settings) { s.VaultBytes = 100*GiB + 1 },
		"over 1000 items":         func(s *Settings) { s.ItemsPerVault = 1001 },
		"retention under 30 days": func(s *Settings) { s.AccountRetentionDays = 29 },
		"retention over 365 days": func(s *Settings) { s.AccountRetentionDays = 366 },
		"negative items":          func(s *Settings) { s.ItemsPerVault = -1 },
		"text item under one MiB": func(s *Settings) { s.TextItemBytes = MiB - 1 },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			in := DefaultSettings
			change(&in)
			_, err := svc.Update(context.Background(), pgtype.UUID{}, in)
			assert.ErrorIs(t, err, ErrInvalidSettings)
		})
	}
	got, err := svc.Settings(context.Background())
	require.NoError(t, err)
	assert.Equal(t, DefaultSettings, got, "nothing refused was stored")
}

func TestSettings_TheLifetimeCeilingHoldsWhateverTheRowSays(t *testing.T) {
	schema := dbtest.NewSchema(t)
	ctx := context.Background()
	_, err := schema.Pool.Exec(ctx, "UPDATE settings SET value = '5000' WHERE key IN ('vault.maxLifetimeHours', 'vault.defaultLifetimeHours')")
	require.NoError(t, err)

	got, err := NewSettingsService(schema.Pool).Settings(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(HardMaxLifetimeHours), got.MaxLifetimeHours)
	assert.Equal(t, int64(HardMaxLifetimeHours), got.DefaultLifetimeHours)
	assert.Equal(t, 168*60*60, int(got.MaxLifetime().Seconds()))
	huge := got
	huge.MaxLifetimeHours = 10_000
	assert.Equal(t, got.MaxLifetime(), huge.MaxLifetime(), "MaxLifetime never exceeds 7 days")
}

func TestSettings_AutomaticApprovalDrivesRegistration(t *testing.T) {
	schema := dbtest.NewSchema(t)
	ctx := context.Background()
	settings := NewSettingsService(schema.Pool)
	base := fixtureOn(schema, false)
	accounts := NewAccountService(schema.Pool, base.sessions, base.limiter, settings, security.NewKeyedHasher(testSecret), slog.New(slog.NewJSONHandler(io.Discard, nil)))

	_, err := accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)
	off, err := accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.2"))
	require.NoError(t, err)
	assert.Equal(t, StatusPending, off.Account.Status)

	on := DefaultSettings
	on.AutoApprove = true
	_, err = settings.Update(ctx, pgtype.UUID{}, on)
	require.NoError(t, err)
	auto, err := accounts.Register(ctx, registration(t, "john.doe@example.com", "198.51.100.3"))
	require.NoError(t, err)
	assert.Equal(t, StatusActive, auto.Account.Status)
	assert.Equal(t, RoleStandard, auto.Account.Role)
}

func TestMigrations_KeepTheSettingsAnAdministratorChose(t *testing.T) {
	schema := dbtest.NewSchema(t)
	ctx := context.Background()
	chosen := DefaultSettings
	chosen.ItemsPerVault = 12
	_, err := NewSettingsService(schema.Pool).Update(ctx, pgtype.UUID{}, chosen)
	require.NoError(t, err)

	_, err = schema.Pool.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id > 1")
	require.NoError(t, err)
	require.NoError(t, dbtest.Reapply(schema))

	got, err := NewSettingsService(schema.Pool).Settings(ctx)
	require.NoError(t, err)
	assert.Equal(t, int64(12), got.ItemsPerVault)
}

func TestUserAdmin_ListsPendingFirstWithoutKeyMaterial(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	for _, email := range []string{"jane.doe@example.com", "john.doe@example.com"} {
		_, err := f.accounts.Register(ctx, registration(t, email, "198.51.100.1"))
		require.NoError(t, err)
	}

	all, err := f.users.List(ctx, ListUsersInputs{Take: 50})
	require.NoError(t, err)
	assert.Equal(t, 3, all.Total)
	require.Len(t, all.Items, 3)
	assert.Equal(t, StatusPending, all.Items[0].Status)
	assert.Equal(t, StatusActive, all.Items[2].Status)
	assert.True(t, all.Items[2].LastAdministrator, "the only SuperAdmin is flagged")
	assert.False(t, all.Items[0].LastAdministrator)

	pending, err := f.users.List(ctx, ListUsersInputs{Status: StatusPending, Take: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, pending.Total)
	assert.Len(t, pending.Items, 1)

	f.createAdmin(t, "second.admin@example.test")
	all, err = f.users.List(ctx, ListUsersInputs{Status: StatusActive, Take: 50})
	require.NoError(t, err)
	for _, item := range all.Items {
		assert.False(t, item.LastAdministrator, "two SuperAdmins: neither is the last")
	}
}

func TestUserAdmin_ApproveActivatesAPendingRegistrationOnce(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	in := registration(t, "jane.doe@example.com", "198.51.100.2")
	pending, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)
	id := mustUUID(t, pending.Account.ID)

	approved, err := f.users.Approve(ctx, f.adminID(t), id)
	require.NoError(t, err)
	assert.Equal(t, StatusActive, approved.Status)
	var validatedBy string
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT validated_by FROM users WHERE id = $1", id).Scan(&validatedBy))
	assert.Equal(t, f.admin.Account.ID, validatedBy)

	signedIn, err := f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: in.AuthKey, ClientAddress: "198.51.100.2"})
	require.NoError(t, err)
	assert.Equal(t, []string{PermissionVaultRead, PermissionVaultWrite}, signedIn.Account.Permissions)

	_, err = f.users.Approve(ctx, f.adminID(t), id)
	assert.ErrorIs(t, err, ErrNotPending)
	_, err = f.users.Approve(ctx, f.adminID(t), mustUUID(t, "00000000-0000-4000-8000-000000000000"))
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestUserAdmin_CreatesAnActiveAccountThatMustChangeItsPassword(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	keys := keyMaterial(t)

	out, err := f.users.Create(ctx, CreateUserInputs{Actor: f.adminID(t), Email: "jane.doe@example.com", Role: RoleStandard, Keys: keys})
	require.NoError(t, err)
	assert.Equal(t, StatusActive, out.Status)
	assert.True(t, out.MustChangePassword)

	signedIn, err := f.accounts.SignIn(ctx, SignInInputs{Email: "jane.doe@example.com", AuthKey: keys.AuthKey, ClientAddress: "198.51.100.3"})
	require.NoError(t, err)
	assert.True(t, signedIn.Account.MustChangePassword)
	assert.Equal(t, keys.WrappedAccountKey, signedIn.Account.WrappedAccountKey)

	var stored string
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT auth_hash FROM users WHERE email = 'jane.doe@example.com'").Scan(&stored))
	assert.NotContains(t, stored, string(keys.AuthKey))

	_, err = f.users.Create(ctx, CreateUserInputs{Actor: f.adminID(t), Email: "jane.doe@example.com", Role: RoleStandard, Keys: keyMaterial(t)})
	assert.ErrorIs(t, err, ErrEmailTaken)
}

func TestUserAdmin_DisablingRevokesEverySessionAtOnce(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	keys := keyMaterial(t)
	created, err := f.users.Create(ctx, CreateUserInputs{Actor: f.adminID(t), Email: "jane.doe@example.com", Role: RoleStandard, Keys: keys})
	require.NoError(t, err)
	id := mustUUID(t, created.ID)
	session, err := f.accounts.SignIn(ctx, SignInInputs{Email: created.Email, AuthKey: keys.AuthKey, ClientAddress: "198.51.100.4"})
	require.NoError(t, err)

	out, err := f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: id, Email: created.Email, Role: RoleStandard, Status: StatusDisabled})
	require.NoError(t, err)
	assert.Equal(t, StatusDisabled, out.Status)
	var sessions int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM sessions WHERE user_id = $1", id).Scan(&sessions))
	assert.Zero(t, sessions)
	_, err = f.sessions.Resolve(ctx, session.Session.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated)
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: created.Email, AuthKey: keys.AuthKey, ClientAddress: "198.51.100.4"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)

	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: id, Email: "jane.roe@example.com", Role: RoleSuperAdmin, Status: StatusActive})
	require.NoError(t, err)
	promoted, err := f.accounts.SignIn(ctx, SignInInputs{Email: "jane.roe@example.com", AuthKey: keys.AuthKey, ClientAddress: "198.51.100.4"})
	require.NoError(t, err, "re-enabled under a new email, the same keys still sign in")
	assert.Equal(t, []string{PermissionGlobalReadWrite}, promoted.Account.Permissions)
}

func TestUserAdmin_ChangesFollowTheirRules(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	pending, err := f.accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.5"))
	require.NoError(t, err)
	pendingID := mustUUID(t, pending.Account.ID)

	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: pendingID, Email: "jane.doe@example.com", Role: RoleStandard, Status: StatusActive})
	assert.ErrorIs(t, err, ErrAccountPending)
	_, err = f.users.ResetPassword(ctx, ResetPasswordInputs{Actor: f.adminID(t), ID: pendingID, Keys: keyMaterial(t)})
	assert.ErrorIs(t, err, ErrAccountPending)
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: f.adminID(t), Email: "jane.doe@example.com", Role: RoleSuperAdmin, Status: StatusActive})
	assert.ErrorIs(t, err, ErrEmailTaken)
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: f.adminID(t), ID: mustUUID(t, "00000000-0000-4000-8000-000000000000"), Email: "x@example.test", Role: RoleStandard, Status: StatusActive})
	assert.ErrorIs(t, err, ErrNotFound)

	// Rejecting a registration is deleting it.
	require.NoError(t, f.users.Delete(ctx, f.adminID(t), pendingID))
	_, err = f.users.Approve(ctx, f.adminID(t), pendingID)
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestUserAdmin_TheLastAdministratorCannotBeDemotedDisabledOrDeleted(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	me := f.adminID(t)
	email := f.admin.Account.Email

	_, err := f.users.Update(ctx, UpdateUserInputs{Actor: me, ID: me, Email: email, Role: RoleStandard, Status: StatusActive})
	assert.ErrorIs(t, err, ErrLastAdministrator)
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: me, ID: me, Email: email, Role: RoleSuperAdmin, Status: StatusDisabled})
	assert.ErrorIs(t, err, ErrLastAdministrator)
	assert.ErrorIs(t, f.users.Delete(ctx, me, me), ErrLastAdministrator)

	// Changing the email of the last administrator is fine.
	out, err := f.users.Update(ctx, UpdateUserInputs{Actor: me, ID: me, Email: "root@example.test", Role: RoleSuperAdmin, Status: StatusActive})
	require.NoError(t, err)
	assert.True(t, out.LastAdministrator)

	// With a second administrator: demoting yourself is allowed, deleting, disabling or resetting
	// yourself is not.
	other := f.createAdmin(t, "second.admin@example.test")
	assert.ErrorIs(t, f.users.Delete(ctx, me, me), ErrSelfAction)
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: me, ID: me, Email: "root@example.test", Role: RoleSuperAdmin, Status: StatusDisabled})
	assert.ErrorIs(t, err, ErrSelfAction)
	_, err = f.users.ResetPassword(ctx, ResetPasswordInputs{Actor: me, ID: me, Keys: keyMaterial(t)})
	assert.ErrorIs(t, err, ErrSelfAction)
	demoted, err := f.users.Update(ctx, UpdateUserInputs{Actor: me, ID: me, Email: "root@example.test", Role: RoleStandard, Status: StatusActive})
	require.NoError(t, err)
	assert.Equal(t, RoleStandard, demoted.Role)

	// Now `other` is the last one; a disabled SuperAdmin does not count.
	_, err = f.users.Update(ctx, UpdateUserInputs{Actor: other, ID: me, Email: "root@example.test", Role: RoleSuperAdmin, Status: StatusDisabled})
	require.NoError(t, err)
	assert.ErrorIs(t, f.users.Delete(ctx, other, other), ErrLastAdministrator)
	require.NoError(t, f.users.Delete(ctx, other, me), "a disabled SuperAdmin can be deleted")
}

// raceAdministrators runs two changes at the same moment, each by one administrator against the
// other, and returns their errors.
func raceAdministrators(t *testing.T, first, second func() error) []error {
	t.Helper()
	start := make(chan struct{})
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, fn := range []func() error{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = fn()
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func TestUserAdmin_TwoAdministratorsRemovingEachOtherLeaveOne(t *testing.T) {
	ctx := context.Background()
	for _, action := range []string{"demote", "disable", "delete"} {
		t.Run(action, func(t *testing.T) {
			f := newAdminFixture(t)
			b := f.createAdmin(t, "b@example.test")
			c := f.createAdmin(t, "c@example.test")
			// Leave exactly two administrators: b and c.
			_, err := f.users.Update(ctx, UpdateUserInputs{Actor: b, ID: f.adminID(t), Email: f.admin.Account.Email, Role: RoleStandard, Status: StatusActive})
			require.NoError(t, err)

			remove := func(actor, target pgtype.UUID, email string) func() error {
				return func() error {
					switch action {
					case "demote":
						_, err := f.users.Update(ctx, UpdateUserInputs{Actor: actor, ID: target, Email: email, Role: RoleStandard, Status: StatusActive})
						return err
					case "disable":
						_, err := f.users.Update(ctx, UpdateUserInputs{Actor: actor, ID: target, Email: email, Role: RoleSuperAdmin, Status: StatusDisabled})
						return err
					default:
						return f.users.Delete(ctx, actor, target)
					}
				}
			}
			for round := 0; round < 5 && !t.Failed(); round++ {
				errs := raceAdministrators(t, remove(b, c, "c@example.test"), remove(c, b, "b@example.test"))
				succeeded, refused := 0, 0
				for _, err := range errs {
					switch {
					case err == nil:
						succeeded++
					case errors.Is(err, ErrLastAdministrator):
						refused++
					default:
						t.Fatalf("unexpected error: %v", err)
					}
				}
				assert.Equal(t, 1, succeeded)
				assert.Equal(t, 1, refused)
				var admins int
				require.NoError(t, f.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE status = 'active' AND role_code = 'SuperAdmin'`).Scan(&admins))
				require.Equal(t, 1, admins, "exactly one administrator is left")
				if action == "delete" {
					break // one of the two is gone for good
				}
				// Restore both for the next round, through the survivor.
				survivor, loser, loserEmail := b, c, "c@example.test"
				if errs[1] == nil {
					survivor, loser, loserEmail = c, b, "b@example.test"
				}
				_, err := f.users.Update(ctx, UpdateUserInputs{Actor: survivor, ID: loser, Email: loserEmail, Role: RoleSuperAdmin, Status: StatusActive})
				require.NoError(t, err)
			}
		})
	}
}

func TestUserAdmin_ResetReplacesTheKeysAndRevokesSessions(t *testing.T) {
	f := newAdminFixture(t)
	ctx := context.Background()
	in := registration(t, "jane.doe@example.com", "198.51.100.6")
	pending, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)
	id := mustUUID(t, pending.Account.ID)
	_, err = f.users.Approve(ctx, f.adminID(t), id)
	require.NoError(t, err)
	session, err := f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: in.AuthKey, ClientAddress: "198.51.100.6"})
	require.NoError(t, err)

	keys := keyMaterial(t)
	out, err := f.users.ResetPassword(ctx, ResetPasswordInputs{Actor: f.adminID(t), ID: id, Keys: keys})
	require.NoError(t, err)
	assert.True(t, out.MustChangePassword)

	_, err = f.sessions.Resolve(ctx, session.Session.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated, "the reset ends every session")
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: in.AuthKey, ClientAddress: "198.51.100.6"})
	assert.ErrorIs(t, err, ErrInvalidCredentials, "the old password no longer signs in")
	signedIn, err := f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: keys.AuthKey, ClientAddress: "198.51.100.6"})
	require.NoError(t, err)
	assert.True(t, signedIn.Account.MustChangePassword)
	assert.Equal(t, keys.WrappedAccountKey, signedIn.Account.WrappedAccountKey)
	assert.Equal(t, keys.KdfSalt, signedIn.Account.KdfSalt)
}
