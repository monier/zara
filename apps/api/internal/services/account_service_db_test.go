package services

// Real-database tests (testcontainers-go): the first-account rule under concurrency, the
// database-backed registration limit, uniform sign-in failures, sessions and key changes.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"zara/api/internal/framework/database/dbtest"
	"zara/api/internal/framework/security"
)

const testSecret = "test-secret-0123456789abcdef0123456789"

type fixture struct {
	pool     *pgxpool.Pool
	accounts *DefaultAccountService
	sessions *DefaultSessionService
	limiter  *PostgresRateLimiter
	schema   dbtest.Schema
}

func newFixture(t *testing.T, autoApprove bool) fixture {
	t.Helper()
	schema := dbtest.NewSchema(t)
	return fixtureOn(schema, autoApprove)
}

// fixtureOn builds a fresh set of services over an existing schema — a second "instance".
func fixtureOn(schema dbtest.Schema, autoApprove bool) fixture {
	hasher := security.NewKeyedHasher(testSecret)
	sessions := NewSessionService(schema.Pool, hasher)
	limiter := NewPostgresRateLimiter(schema.Pool)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	accounts := NewAccountService(schema.Pool, sessions, limiter, NewFixedRegistrationPolicy(autoApprove), hasher, logger)
	return fixture{pool: schema.Pool, accounts: accounts, sessions: sessions, limiter: limiter, schema: schema}
}

func randomBytes(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	_, err := rand.Read(b)
	require.NoError(t, err)
	return b
}

func registration(t *testing.T, email, address string) RegisterInputs {
	return RegisterInputs{
		Email:             email,
		AuthKey:           randomBytes(t, 32),
		KdfSalt:           randomBytes(t, 16),
		KdfParams:         DefaultKdfParams,
		WrappedAccountKey: randomBytes(t, 60),
		ClientAddress:     address,
	}
}

func countRole(t *testing.T, pool *pgxpool.Pool, role string) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(context.Background(), "SELECT count(*) FROM users WHERE role_code = $1", role).Scan(&n))
	return n
}

func TestRegister_TheFirstAccountBecomesAnActiveSuperAdmin(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()

	first, err := f.accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)
	assert.Equal(t, RoleSuperAdmin, first.Account.Role)
	assert.Equal(t, StatusActive, first.Account.Status)
	assert.Equal(t, []string{PermissionGlobalReadWrite}, first.Account.Permissions)
	assert.NotEmpty(t, first.Session.Token)

	second, err := f.accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.2"))
	require.NoError(t, err)
	assert.Equal(t, RoleStandard, second.Account.Role)
	assert.Equal(t, StatusPending, second.Account.Status)
	assert.Empty(t, second.Account.Permissions, "a pending account holds no permission")
}

func TestRegister_AutomaticApprovalMakesLaterAccountsActive(t *testing.T) {
	f := newFixture(t, true)
	ctx := context.Background()
	_, err := f.accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)

	later, err := f.accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.2"))
	require.NoError(t, err)
	assert.Equal(t, RoleStandard, later.Account.Role)
	assert.Equal(t, StatusActive, later.Account.Status)
	assert.Equal(t, []string{PermissionVaultRead, PermissionVaultWrite}, later.Account.Permissions)
}

func TestRegister_SimultaneousFirstRegistrationsYieldExactlyOneSuperAdmin(t *testing.T) {
	schema := dbtest.NewSchema(t)
	const contenders = 16
	var wg sync.WaitGroup
	results := make(chan SignInOutputs, contenders)
	errs := make(chan error, contenders)
	start := make(chan struct{})
	for i := range contenders {
		// Each contender is its own "instance": separate services over the same database.
		instance := fixtureOn(schema, false)
		input := registration(t, fmt.Sprintf("user%02d@example.test", i), fmt.Sprintf("198.51.100.%d", i+1))
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			out, err := instance.accounts.Register(context.Background(), input)
			if err != nil {
				errs <- err
				return
			}
			results <- out
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		require.NoError(t, err)
	}
	superAdmins := 0
	for out := range results {
		if out.Account.Role == RoleSuperAdmin {
			superAdmins++
			assert.Equal(t, StatusActive, out.Account.Status)
		} else {
			assert.Equal(t, StatusPending, out.Account.Status)
		}
	}
	assert.Equal(t, 1, superAdmins)
	assert.Equal(t, 1, countRole(t, schema.Pool, RoleSuperAdmin))
	assert.Equal(t, contenders-1, countRole(t, schema.Pool, RoleStandard))
}

func TestRegister_RefusesADuplicateEmail(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	_, err := f.accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.1"))
	require.NoError(t, err)

	_, err = f.accounts.Register(ctx, registration(t, "jane.doe@example.com", "198.51.100.2"))
	assert.ErrorIs(t, err, ErrEmailTaken)
}

func TestRegister_TheSixthFromOneAddressWithinAnHourIsRefusedOnEveryInstance(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	for i := range RegisterRule.Limit {
		_, err := f.accounts.Register(ctx, registration(t, fmt.Sprintf("u%d@example.test", i), "203.0.113.5"))
		require.NoError(t, err, "registration %d", i+1)
	}

	_, err := f.accounts.Register(ctx, registration(t, "u5@example.test", "203.0.113.5"))
	assert.ErrorIs(t, err, ErrRateLimited)

	// A brand-new instance (fresh services, as after a restart) reads the same count.
	restarted := fixtureOn(f.schema, false)
	_, err = restarted.accounts.Register(ctx, registration(t, "u6@example.test", "203.0.113.5"))
	assert.ErrorIs(t, err, ErrRateLimited)

	// Another address is not affected.
	_, err = restarted.accounts.Register(ctx, registration(t, "u7@example.test", "203.0.113.6"))
	assert.NoError(t, err)

	// The address is stored only as a keyed hash.
	var leaked int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM rate_events WHERE position('203.0.113.5'::bytea in key_hash) > 0").Scan(&leaked))
	assert.Zero(t, leaked)
}

func TestRateLimiter_TakeIsAtomicUnderConcurrency(t *testing.T) {
	f := newFixture(t, false)
	rule := RateRule{Kind: "test", Limit: 3, Window: RegisterRule.Window}
	key := []byte("same-key")
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := f.limiter.Take(context.Background(), rule, key)
			assert.NoError(t, err)
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	assert.Equal(t, 3, allowed)
}

func TestSignIn_WrongKeyUnknownEmailAndDisabledAccountFailTheSameWay(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	in := registration(t, "admin@example.test", "198.51.100.1")
	_, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)
	disabled := registration(t, "gone@example.test", "198.51.100.1")
	_, err = f.accounts.Register(ctx, disabled)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE users SET status = 'disabled' WHERE email = 'gone@example.test'")
	require.NoError(t, err)

	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "admin@example.test", AuthKey: randomBytes(t, 32), ClientAddress: "198.51.100.9"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "nobody@example.test", AuthKey: in.AuthKey, ClientAddress: "198.51.100.9"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "gone@example.test", AuthKey: disabled.AuthKey, ClientAddress: "198.51.100.9"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)

	ok, err := f.accounts.SignIn(ctx, SignInInputs{Email: "admin@example.test", AuthKey: in.AuthKey, ClientAddress: "198.51.100.9"})
	require.NoError(t, err)
	assert.Equal(t, in.WrappedAccountKey, ok.Account.WrappedAccountKey)
	assert.Equal(t, in.KdfSalt, ok.Account.KdfSalt)
}

func TestSignIn_FailuresAreLimitedPerAddress(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	in := registration(t, "admin@example.test", "198.51.100.1")
	_, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)
	for range SignInFailureRule.Limit {
		_, err := f.accounts.SignIn(ctx, SignInInputs{Email: "admin@example.test", AuthKey: randomBytes(t, 32), ClientAddress: "198.51.100.66"})
		require.ErrorIs(t, err, ErrInvalidCredentials)
	}
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "admin@example.test", AuthKey: in.AuthKey, ClientAddress: "198.51.100.66"})
	assert.ErrorIs(t, err, ErrRateLimited)
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: "admin@example.test", AuthKey: in.AuthKey, ClientAddress: "198.51.100.67"})
	assert.NoError(t, err)
}

func TestPrelogin_ReturnsTheStoredSaltOrAStableFake(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	in := registration(t, "admin@example.test", "198.51.100.1")
	_, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)

	real, err := f.accounts.Prelogin(ctx, "admin@example.test", "198.51.100.1")
	require.NoError(t, err)
	assert.Equal(t, in.KdfSalt, real.KdfSalt)
	assert.Equal(t, DefaultKdfParams, real.KdfParams)

	fake1, err := f.accounts.Prelogin(ctx, "nobody@example.test", "198.51.100.1")
	require.NoError(t, err)
	fake2, err := fixtureOn(f.schema, false).accounts.Prelogin(ctx, "nobody@example.test", "198.51.100.2")
	require.NoError(t, err)
	assert.Len(t, fake1.KdfSalt, 16)
	assert.Equal(t, fake1.KdfSalt, fake2.KdfSalt, "the fake is stable across calls and instances")
	assert.Equal(t, DefaultKdfParams, fake1.KdfParams)
}

func TestSessions_ResolveSlideAndEnd(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	out, err := f.accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)

	// Another instance resolves the same token: nothing lives in process memory.
	other := fixtureOn(f.schema, false)
	resolved, err := other.sessions.Resolve(ctx, out.Session.Token)
	require.NoError(t, err)
	assert.Equal(t, "admin@example.test", resolved.Principal.Email)
	assert.Equal(t, []string{PermissionGlobalReadWrite}, resolved.Principal.Permissions)

	// Force the refresh interval to have passed: the next use slides the expiry forward.
	_, err = f.pool.Exec(ctx, "UPDATE sessions SET updated_at = now() - interval '2 minutes', expires_at = now() + interval '1 day'")
	require.NoError(t, err)
	resolved, err = f.sessions.Resolve(ctx, out.Session.Token)
	require.NoError(t, err)
	require.NotNil(t, resolved.Refreshed)
	assert.WithinDuration(t, timeNow().Add(SessionLifetime), *resolved.Refreshed, SessionLifetime/100)

	require.NoError(t, f.accounts.SignOut(ctx, resolved.Principal.SessionID))
	_, err = f.sessions.Resolve(ctx, out.Session.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated)
}

func TestSessions_ExpiredUnknownAndDisabledAreUnauthenticated(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	out, err := f.accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)

	_, err = f.sessions.Resolve(ctx, "forged-token")
	assert.ErrorIs(t, err, ErrUnauthenticated)

	_, err = f.pool.Exec(ctx, "UPDATE users SET status = 'disabled'")
	require.NoError(t, err)
	_, err = f.sessions.Resolve(ctx, out.Session.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated)
	var remaining int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM sessions").Scan(&remaining))
	assert.Zero(t, remaining, "a disabled account's session is deleted")

	_, err = f.pool.Exec(ctx, "UPDATE users SET status = 'active'")
	require.NoError(t, err)
	var userID pgtype.UUID
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT id FROM users WHERE email = 'admin@example.test'").Scan(&userID))
	again, err := f.sessions.Start(ctx, userID)
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE sessions SET expires_at = now() - interval '1 second'")
	require.NoError(t, err)
	_, err = f.sessions.Resolve(ctx, again.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated)
}

func TestChangeKeys_NeedsTheCurrentKeyAndEndsOtherSessions(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	in := registration(t, "admin@example.test", "198.51.100.1")
	first, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)
	second, err := f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: in.AuthKey, ClientAddress: "198.51.100.1"})
	require.NoError(t, err)
	_, err = f.pool.Exec(ctx, "UPDATE users SET must_change_password = true")
	require.NoError(t, err)
	current, err := f.sessions.Resolve(ctx, second.Session.Token)
	require.NoError(t, err)

	newKey, newSalt, newWrapped := randomBytes(t, 32), randomBytes(t, 16), randomBytes(t, 60)
	change := ChangeKeysInputs{
		UserID: current.Principal.UserID, SessionID: current.Principal.SessionID, CurrentAuthKey: randomBytes(t, 32),
		AuthKey: newKey, KdfSalt: newSalt, KdfParams: DefaultKdfParams, WrappedAccountKey: newWrapped, ClientAddress: "198.51.100.1",
	}
	_, err = f.accounts.ChangeKeys(ctx, change)
	assert.ErrorIs(t, err, ErrCurrentKeyIncorrect)

	change.CurrentAuthKey = in.AuthKey
	updated, err := f.accounts.ChangeKeys(ctx, change)
	require.NoError(t, err)
	assert.False(t, updated.MustChangePassword)
	assert.Equal(t, newWrapped, updated.WrappedAccountKey)
	assert.Equal(t, newSalt, updated.KdfSalt)

	_, err = f.sessions.Resolve(ctx, first.Session.Token)
	assert.ErrorIs(t, err, ErrUnauthenticated, "other sessions end")
	_, err = f.sessions.Resolve(ctx, second.Session.Token)
	assert.NoError(t, err, "the session that changed the password stays")

	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: in.AuthKey, ClientAddress: "198.51.100.1"})
	assert.ErrorIs(t, err, ErrInvalidCredentials)
	_, err = f.accounts.SignIn(ctx, SignInInputs{Email: in.Email, AuthKey: newKey, ClientAddress: "198.51.100.1"})
	assert.NoError(t, err)
}

func TestZeroKnowledge_NoStoredValueEqualsTheAuthKey(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	in := registration(t, "admin@example.test", "198.51.100.1")
	out, err := f.accounts.Register(ctx, in)
	require.NoError(t, err)

	var authHash string
	var row []byte
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT auth_hash, convert_to(row_to_json(u)::text, 'UTF8') FROM users u").Scan(&authHash, &row))
	assert.True(t, strings.HasPrefix(authHash, "$argon2id$"))
	for _, encoded := range [][]byte{in.AuthKey, []byte(base64.RawURLEncoding.EncodeToString(in.AuthKey)), []byte(fmt.Sprintf("%x", in.AuthKey))} {
		assert.False(t, bytes.Contains(row, encoded), "the users row never holds the auth key")
	}
	var sessionRow []byte
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT convert_to(row_to_json(s)::text, 'UTF8') FROM sessions s").Scan(&sessionRow))
	assert.False(t, bytes.Contains(sessionRow, []byte(out.Session.Token)), "only the token's keyed hash is stored")
}

func TestInstanceConfig_ServesASaltOfAtLeast16BytesAndTheDefaults(t *testing.T) {
	schema := dbtest.NewSchema(t)
	svc := NewInstanceService(schema.Pool, NewFixedRegistrationPolicy(false))
	ctx := context.Background()

	out, err := svc.Config(ctx)
	require.NoError(t, err)
	salt, err := base64.RawURLEncoding.Strict().DecodeString(out.InstanceSalt)
	require.NoError(t, err)
	assert.GreaterOrEqual(t, len(salt), 16)
	assert.Equal(t, DefaultKdfParams, out.KdfParams)
	assert.False(t, out.HasAccounts)
	assert.False(t, out.AutoApprove)

	again, err := svc.Config(ctx)
	require.NoError(t, err)
	assert.Equal(t, out.InstanceSalt, again.InstanceSalt, "created once, never regenerated")

	accounts := fixtureOn(schema, false)
	_, err = accounts.accounts.Register(ctx, registration(t, "admin@example.test", "198.51.100.1"))
	require.NoError(t, err)
	out, err = svc.Config(ctx)
	require.NoError(t, err)
	assert.True(t, out.HasAccounts)
}

func TestUserAdmin_ListsPendingFirstWithoutKeyMaterial(t *testing.T) {
	f := newFixture(t, false)
	ctx := context.Background()
	for _, email := range []string{"admin@example.test", "jane.doe@example.com", "john.doe@example.com"} {
		_, err := f.accounts.Register(ctx, registration(t, email, "198.51.100.1"))
		require.NoError(t, err)
	}
	svc := NewUserAdminService(f.pool)

	all, err := svc.List(ctx, ListUsersInputs{Take: 50})
	require.NoError(t, err)
	assert.Equal(t, 3, all.Total)
	require.Len(t, all.Items, 3)
	assert.Equal(t, StatusPending, all.Items[0].Status)
	assert.Equal(t, StatusActive, all.Items[2].Status)

	pending, err := svc.List(ctx, ListUsersInputs{Status: StatusPending, Take: 1})
	require.NoError(t, err)
	assert.Equal(t, 2, pending.Total)
	assert.Len(t, pending.Items, 1)
}

func TestMigrations_AreIdempotent(t *testing.T) {
	schema := dbtest.NewSchema(t)
	ctx := context.Background()
	var salt []byte
	require.NoError(t, schema.Pool.QueryRow(ctx, "SELECT value::text::bytea FROM settings WHERE key = 'instance.salt'").Scan(&salt))

	_, err := schema.Pool.Exec(ctx, "DELETE FROM goose_db_version WHERE version_id > 1")
	require.NoError(t, err)
	require.NoError(t, dbtest.Reapply(schema))

	var after []byte
	require.NoError(t, schema.Pool.QueryRow(ctx, "SELECT value::text::bytea FROM settings WHERE key = 'instance.salt'").Scan(&after))
	assert.Equal(t, salt, after, "re-running keeps the instance salt")
	var permissions, links int
	require.NoError(t, schema.Pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM permissions), (SELECT count(*) FROM role_permissions)").Scan(&permissions, &links))
	assert.Equal(t, 3, permissions)
	assert.Equal(t, 3, links)
}
