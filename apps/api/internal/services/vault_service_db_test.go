package services

// Real-database tests of the owner side of vaults: ownership, expiry and its ceiling, the limits
// of plan section 9.1 (also under concurrency), optimistic revisions, the live sequence with its
// NOTIFY fan-out between instances, and the vaults deleted with their account (run note a).

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type vaultFixture struct {
	adminFixture
	vaults   *DefaultVaultService
	settings *DefaultSettingsService
	owner    pgtype.UUID
	other    pgtype.UUID
}

func newVaultFixture(t *testing.T) vaultFixture {
	t.Helper()
	f := newAdminFixture(t)
	settings := NewSettingsService(f.pool)
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	vf := vaultFixture{adminFixture: f, vaults: NewVaultService(f.pool, settings, logger), settings: settings}
	vf.owner = vf.createStandard(t, "jane.doe@example.com")
	vf.other = vf.createStandard(t, "john.roe@example.com")
	return vf
}

func (f vaultFixture) createStandard(t *testing.T, email string) pgtype.UUID {
	t.Helper()
	out, err := f.users.Create(context.Background(), CreateUserInputs{Actor: f.adminID(t), Email: email, Role: RoleStandard, Keys: keyMaterial(t)})
	require.NoError(t, err)
	return mustUUID(t, out.ID)
}

func (f vaultFixture) newVaultInputs(t *testing.T, owner pgtype.UUID) CreateVaultInputs {
	return CreateVaultInputs{
		Owner: owner, Tag: randomBytes(t, 16), EncVaultID: randomBytes(t, 36), EncName: randomBytes(t, 44),
		WrappedVKOwner: randomBytes(t, 60), ShareSalt: randomBytes(t, 16), Verifier: randomBytes(t, 32),
		WrappedVKShare: randomBytes(t, 60), EncPassword: randomBytes(t, 34),
	}
}

func (f vaultFixture) createVault(t *testing.T, owner pgtype.UUID) VaultDetail {
	t.Helper()
	out, err := f.vaults.Create(context.Background(), f.newVaultInputs(t, owner))
	require.NoError(t, err)
	return out
}

func (f vaultFixture) addItem(t *testing.T, owner pgtype.UUID, vault string, size int) ItemChange {
	t.Helper()
	id, err := newUUID()
	require.NoError(t, err)
	out, err := f.vaults.CreateItem(context.Background(), CreateItemInputs{Owner: owner, VaultID: mustUUID(t, vault), ItemID: id, EncPayload: randomBytes(t, size)})
	require.NoError(t, err)
	return out
}

func (f vaultFixture) setLimits(t *testing.T, change func(*Settings)) {
	t.Helper()
	s := DefaultSettings
	change(&s)
	_, err := f.settings.Update(context.Background(), f.adminID(t), s)
	require.NoError(t, err)
}

func (f vaultFixture) countVaults(t *testing.T, owner pgtype.UUID) int {
	t.Helper()
	var n int
	require.NoError(t, f.pool.QueryRow(context.Background(), "SELECT count(*) FROM vaults WHERE owner_id = $1", owner).Scan(&n))
	return n
}

// principalOf is the administrator's real session for the administrator, else a principal of id
// with that same (valid) session — enough to show ownership alone decides.
func (f vaultFixture) principalOf(t *testing.T, id pgtype.UUID) Principal {
	t.Helper()
	resolved, err := f.sessions.Resolve(context.Background(), f.admin.Session.Token)
	require.NoError(t, err)
	p := resolved.Principal
	p.UserID = id
	return p
}

func limitOf(t *testing.T, err error, kind string) int64 {
	t.Helper()
	var limit *LimitError
	require.ErrorAs(t, err, &limit)
	assert.Equal(t, kind, limit.Kind)
	return limit.Limit
}

func TestVaults_CreateStoresTheShareMaterialAndOnlyTheVerifiersHash(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	in := f.newVaultInputs(t, f.owner)
	created, err := f.vaults.Create(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.Seq)
	assert.Equal(t, int32(1), created.PwEpoch)
	assert.Empty(t, created.Items)

	var tag, verifierHash, wrappedShare, salt []byte
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT tag, verifier_hash, wrapped_vk_share, share_salt FROM vaults WHERE id = $1", created.ID).
		Scan(&tag, &verifierHash, &wrappedShare, &salt))
	sum := sha256.Sum256(in.Verifier)
	assert.Equal(t, in.Tag, tag)
	assert.Equal(t, sum[:], verifierHash, "the verifier itself is never stored")
	assert.NotEqual(t, in.Verifier, verifierHash)
	assert.Equal(t, in.WrappedVKShare, wrappedShare)
	assert.Equal(t, in.ShareSalt, salt)

	list, err := f.vaults.List(ctx, f.owner)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, in.EncName, list[0].EncName)
	assert.Equal(t, in.EncVaultID, list[0].EncVaultID)
}

func TestVaults_ATagCollisionIsAConflict(t *testing.T) {
	f := newVaultFixture(t)
	first := f.newVaultInputs(t, f.owner)
	_, err := f.vaults.Create(context.Background(), first)
	require.NoError(t, err)
	second := f.newVaultInputs(t, f.other)
	second.Tag = first.Tag
	_, err = f.vaults.Create(context.Background(), second)
	assert.ErrorIs(t, err, ErrTagTaken)
	assert.Equal(t, 0, f.countVaults(t, f.other))
}

func TestVaults_AnotherAccountIncludingASuperAdminCanNeitherReadNorChangeNorDelete(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	item := f.addItem(t, f.owner, vault.ID, 64)
	vid, iid := mustUUID(t, vault.ID), mustUUID(t, item.Item.ID)
	newItem, _ := newUUID()

	for _, stranger := range []pgtype.UUID{f.other, f.adminID(t)} {
		_, err := f.vaults.Get(ctx, stranger, vid)
		assert.ErrorIs(t, err, ErrNotFound)
		list, err := f.vaults.List(ctx, stranger)
		require.NoError(t, err)
		assert.Empty(t, list)
		_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: stranger, ID: vid, EncName: randomBytes(t, 40), ExpiresAt: time.Now().Add(time.Hour)})
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = f.vaults.GetItem(ctx, stranger, vid, iid)
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = f.vaults.CreateItem(ctx, CreateItemInputs{Owner: stranger, VaultID: vid, ItemID: newItem, EncPayload: randomBytes(t, 40)})
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: stranger, VaultID: vid, ItemID: iid, BaseRev: 1, EncPayload: randomBytes(t, 40)})
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = f.vaults.DeleteItem(ctx, stranger, vid, iid)
		assert.ErrorIs(t, err, ErrNotFound)
		_, err = f.vaults.ReorderItems(ctx, stranger, vid, []pgtype.UUID{iid})
		assert.ErrorIs(t, err, ErrNotFound)
		assert.ErrorIs(t, f.vaults.Delete(ctx, stranger, vid), ErrNotFound)
		_, err = f.vaults.StreamState(ctx, f.principalOf(t, stranger), vid)
		assert.ErrorIs(t, err, ErrNotFound)
	}

	after, err := f.vaults.Get(ctx, f.owner, vid)
	require.NoError(t, err)
	assert.Equal(t, vault.EncName, after.EncName)
	assert.Equal(t, int64(2), after.Seq, "only the owner's item changed the vault")
	require.Len(t, after.Items, 1)
	assert.Equal(t, item.Item.EncPayload, after.Items[0].EncPayload)
}

func TestVaults_ExpiryDefaultsTo5HoursAndNeverPassesTheCeiling(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	assert.InDelta(t, (5 * time.Hour).Seconds(), vault.ExpiresAt.Sub(vault.CreatedAt).Seconds(), 1)
	assert.InDelta(t, (168 * time.Hour).Seconds(), vault.MaxExpiresAt.Sub(vault.CreatedAt).Seconds(), 1)
	vid := mustUUID(t, vault.ID)

	for _, d := range []time.Duration{time.Hour, 72 * time.Hour, 30 * time.Minute, 167 * time.Hour} {
		out, err := f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: vault.EncName, ExpiresAt: vault.CreatedAt.Add(d)})
		require.NoError(t, err, d)
		assert.WithinDuration(t, vault.CreatedAt.Add(d), out.ExpiresAt, time.Millisecond)
	}
	out, err := f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: vault.EncName, ExpiresAt: vault.MaxExpiresAt})
	require.NoError(t, err, "exactly the ceiling is allowed")
	assert.Equal(t, int64(6), out.Seq)

	_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: vault.EncName, ExpiresAt: vault.MaxExpiresAt.Add(time.Minute)})
	assert.Equal(t, int64(168), limitOf(t, err, LimitLifetime))
	_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: vault.EncName, ExpiresAt: time.Now().Add(-time.Minute)})
	assert.ErrorIs(t, err, ErrExpiryInPast)

	tooLong := int64(169)
	in := f.newVaultInputs(t, f.owner)
	in.ExpiresInHours = &tooLong
	_, err = f.vaults.Create(ctx, in)
	assert.Equal(t, int64(168), limitOf(t, err, LimitLifetime))
}

func TestVaults_ALowerMaximumLifetimeAppliesToNewVaultsOnly(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	before := f.createVault(t, f.owner)
	f.setLimits(t, func(s *Settings) { s.DefaultLifetimeHours = 2; s.MaxLifetimeHours = 24 })

	after := f.createVault(t, f.owner)
	assert.InDelta(t, (2 * time.Hour).Seconds(), after.ExpiresAt.Sub(after.CreatedAt).Seconds(), 1)
	assert.InDelta(t, (24 * time.Hour).Seconds(), after.MaxExpiresAt.Sub(after.CreatedAt).Seconds(), 1)
	_, err := f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: mustUUID(t, after.ID), EncName: after.EncName, ExpiresAt: after.CreatedAt.Add(25 * time.Hour)})
	assert.Equal(t, int64(24), limitOf(t, err, LimitLifetime))

	_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: mustUUID(t, before.ID), EncName: before.EncName, ExpiresAt: before.CreatedAt.Add(100 * time.Hour)})
	assert.NoError(t, err, "lowering a limit does not touch existing vaults")
}

func TestVaults_AnExpiredVaultIsAbsentFromEveryRoute(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	item := f.addItem(t, f.owner, vault.ID, 64)
	_, err := f.pool.Exec(ctx, "UPDATE vaults SET expires_at = now() - interval '1 second' WHERE id = $1", vault.ID)
	require.NoError(t, err)
	vid, iid := mustUUID(t, vault.ID), mustUUID(t, item.Item.ID)

	list, err := f.vaults.List(ctx, f.owner)
	require.NoError(t, err)
	assert.Empty(t, list)
	_, err = f.vaults.Get(ctx, f.owner, vid)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = f.vaults.GetItem(ctx, f.owner, vid, iid)
	assert.ErrorIs(t, err, ErrNotFound)
	_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: vault.EncName, ExpiresAt: time.Now().Add(time.Hour)})
	assert.ErrorIs(t, err, ErrNotFound, "an expired vault cannot be revived")
	_, err = f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: iid, BaseRev: 1, EncPayload: randomBytes(t, 40)})
	assert.ErrorIs(t, err, ErrNotFound)
	assert.ErrorIs(t, f.vaults.Delete(ctx, f.owner, vid), ErrNotFound)
}

func TestVaults_TheTextLimitIsEnforcedOnCreateAndUpdate(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	vid := mustUUID(t, vault.ID)
	id, _ := newUUID()
	_, err := f.vaults.CreateItem(ctx, CreateItemInputs{Owner: f.owner, VaultID: vid, ItemID: id, EncPayload: make([]byte, 4*MiB+1)})
	assert.Equal(t, 4*MiB, limitOf(t, err, LimitTextItemBytes))
	item := f.addItem(t, f.owner, vault.ID, int(4*MiB))

	f.setLimits(t, func(s *Settings) { s.TextItemBytes = 1 * MiB })
	_, err = f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: mustUUID(t, item.Item.ID), BaseRev: 1, EncPayload: make([]byte, MiB+1)})
	assert.Equal(t, MiB, limitOf(t, err, LimitTextItemBytes))
	got, err := f.vaults.Get(ctx, f.owner, vid)
	require.NoError(t, err)
	assert.Equal(t, 4*MiB, got.Bytes, "the existing item was not touched")
}

func TestVaults_TheItemLimitHoldsUnderConcurrentCreations(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	f.setLimits(t, func(s *Settings) { s.ItemsPerVault = 5 })
	vault := f.createVault(t, f.owner)
	var wg sync.WaitGroup
	errs := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			id, _ := newUUID()
			_, err := f.vaults.CreateItem(ctx, CreateItemInputs{Owner: f.owner, VaultID: mustUUID(t, vault.ID), ItemID: id, EncPayload: randomBytes(t, 40)})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	ok, refused := 0, 0
	for err := range errs {
		if err == nil {
			ok++
			continue
		}
		assert.Equal(t, int64(5), limitOf(t, err, LimitItemsPerVault))
		refused++
	}
	assert.Equal(t, 5, ok)
	assert.Equal(t, 7, refused)
	got, err := f.vaults.Get(ctx, f.owner, mustUUID(t, vault.ID))
	require.NoError(t, err)
	assert.Len(t, got.Items, 5)
	assert.Equal(t, int64(6), got.Seq)
}

func TestVaults_TheVaultTotalIsEnforcedAndFollowsUpdatesAndDeletions(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	f.setLimits(t, func(s *Settings) { s.TextItemBytes = MiB; s.VaultBytes = MiB })
	vault := f.createVault(t, f.owner)
	vid := mustUUID(t, vault.ID)
	a := f.addItem(t, f.owner, vault.ID, 700<<10)
	id, _ := newUUID()
	_, err := f.vaults.CreateItem(ctx, CreateItemInputs{Owner: f.owner, VaultID: vid, ItemID: id, EncPayload: make([]byte, 400<<10)})
	assert.Equal(t, MiB, limitOf(t, err, LimitVaultBytes))
	b := f.addItem(t, f.owner, vault.ID, 300<<10)
	_, err = f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: mustUUID(t, b.Item.ID), BaseRev: 1, EncPayload: make([]byte, 400<<10)})
	assert.Equal(t, MiB, limitOf(t, err, LimitVaultBytes), "growing an item counts too")

	_, err = f.vaults.DeleteItem(ctx, f.owner, vid, mustUUID(t, a.Item.ID))
	require.NoError(t, err)
	got, err := f.vaults.Get(ctx, f.owner, vid)
	require.NoError(t, err)
	assert.Equal(t, int64(300<<10), got.Bytes)
}

func TestVaults_AnUpdateNeedsTheCurrentRevisionAndExactlyOneConcurrentWriterWins(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	item := f.addItem(t, f.owner, vault.ID, 40)
	vid, iid := mustUUID(t, vault.ID), mustUUID(t, item.Item.ID)

	out, err := f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: iid, BaseRev: 1, EncPayload: randomBytes(t, 50)})
	require.NoError(t, err)
	assert.Equal(t, int64(2), out.Item.Rev)
	assert.Equal(t, int64(3), out.Seq)
	_, err = f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: iid, BaseRev: 1, EncPayload: randomBytes(t, 50)})
	assert.ErrorIs(t, err, ErrRevisionConflict)

	var wg sync.WaitGroup
	results := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: iid, BaseRev: 2, EncPayload: randomBytes(t, 50)})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else {
			assert.ErrorIs(t, err, ErrRevisionConflict)
		}
	}
	assert.Equal(t, 1, wins)
}

func TestVaults_ReorderNeedsEveryItemExactlyOnce(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	vault := f.createVault(t, f.owner)
	a, b, c := f.addItem(t, f.owner, vault.ID, 40), f.addItem(t, f.owner, vault.ID, 40), f.addItem(t, f.owner, vault.ID, 40)
	vid := mustUUID(t, vault.ID)
	ids := func(items ...ItemChange) []pgtype.UUID {
		out := make([]pgtype.UUID, len(items))
		for i, it := range items {
			out[i] = mustUUID(t, it.Item.ID)
		}
		return out
	}
	_, err := f.vaults.ReorderItems(ctx, f.owner, vid, ids(c, a))
	assert.ErrorIs(t, err, ErrItemOrderMismatch)
	_, err = f.vaults.ReorderItems(ctx, f.owner, vid, ids(c, a, a))
	assert.ErrorIs(t, err, ErrItemOrderMismatch)

	seq, err := f.vaults.ReorderItems(ctx, f.owner, vid, ids(c, a, b))
	require.NoError(t, err)
	assert.Equal(t, int64(5), seq)
	got, err := f.vaults.Get(ctx, f.owner, vid)
	require.NoError(t, err)
	assert.Equal(t, []string{c.Item.ID, a.Item.ID, b.Item.ID}, []string{got.Items[0].ID, got.Items[1].ID, got.Items[2].ID})
}

// receive waits for the next event of sub.
func receive(t *testing.T, sub *Subscription) VaultEvent {
	t.Helper()
	for {
		select {
		case event := <-sub.Events():
			return event
		case <-sub.Resync():
			continue
		case <-time.After(5 * time.Second):
			t.Fatal("no event within 5 seconds")
			return VaultEvent{}
		}
	}
}

func startHub(t *testing.T, f vaultFixture) *EventHub {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hub := NewEventHub(f.pool, f.schema.Name, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	go hub.Run(ctx)
	select {
	case <-hub.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the hub did not start listening")
	}
	return hub
}

func TestVaultEvents_EveryChangeReachesEveryInstanceInSeqOrder(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	// Two hubs, each with its own listening connection: two instances of the API.
	first, second := startHub(t, f), startHub(t, f)
	vault := f.createVault(t, f.owner)
	vid := mustUUID(t, vault.ID)
	subA, subB := first.Subscribe(vault.ID), second.Subscribe(vault.ID)
	defer subA.Close()
	defer subB.Close()
	other := f.createVault(t, f.owner)
	otherSub := second.Subscribe(other.ID)
	defer otherSub.Close()

	item := f.addItem(t, f.owner, vault.ID, 40)
	_, err := f.vaults.UpdateItem(ctx, UpdateItemInputs{Owner: f.owner, VaultID: vid, ItemID: mustUUID(t, item.Item.ID), BaseRev: 1, EncPayload: randomBytes(t, 40)})
	require.NoError(t, err)
	_, err = f.vaults.Update(ctx, UpdateVaultInputs{Owner: f.owner, ID: vid, EncName: randomBytes(t, 40), ExpiresAt: time.Now().Add(2 * time.Hour)})
	require.NoError(t, err)
	_, err = f.vaults.ReorderItems(ctx, f.owner, vid, []pgtype.UUID{mustUUID(t, item.Item.ID)})
	require.NoError(t, err)
	_, err = f.vaults.DeleteItem(ctx, f.owner, vid, mustUUID(t, item.Item.ID))
	require.NoError(t, err)
	require.NoError(t, f.vaults.Delete(ctx, f.owner, vid))

	want := []VaultEvent{
		{VaultID: vault.ID, Seq: 2, Type: EventItemUpserted, ItemID: item.Item.ID},
		{VaultID: vault.ID, Seq: 3, Type: EventItemUpserted, ItemID: item.Item.ID},
		{VaultID: vault.ID, Seq: 4, Type: EventVaultUpdated},
		{VaultID: vault.ID, Seq: 5, Type: EventItemsReordered},
		{VaultID: vault.ID, Seq: 6, Type: EventItemDeleted, ItemID: item.Item.ID},
		{VaultID: vault.ID, Seq: 7, Type: EventVaultGone},
	}
	for _, sub := range []*Subscription{subA, subB} {
		for _, w := range want {
			assert.Equal(t, w, receive(t, sub))
		}
	}
	select {
	case event := <-otherSub.Events():
		t.Fatalf("another vault's stream received %v", event)
	default:
	}
}

func TestVaultEvents_ARolledBackChangeIsNeverAnnounced(t *testing.T) {
	f := newVaultFixture(t)
	hub := startHub(t, f)
	f.setLimits(t, func(s *Settings) { s.ItemsPerVault = 1 })
	vault := f.createVault(t, f.owner)
	sub := hub.Subscribe(vault.ID)
	defer sub.Close()
	f.addItem(t, f.owner, vault.ID, 40)
	id, _ := newUUID()
	_, err := f.vaults.CreateItem(context.Background(), CreateItemInputs{Owner: f.owner, VaultID: mustUUID(t, vault.ID), ItemID: id, EncPayload: randomBytes(t, 40)})
	require.Error(t, err)
	assert.Equal(t, int64(2), receive(t, sub).Seq)
	select {
	case event := <-sub.Events():
		t.Fatalf("unexpected %v", event)
	case <-time.After(300 * time.Millisecond):
	}
}

// Run note (a): deleting an account, or resetting its password, deletes its vaults.
func TestUserAdmin_DeletingOrResettingAnAccountDeletesItsVaults(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	hub := startHub(t, f)
	kept := f.createVault(t, f.other)
	for range 2 {
		f.addItem(t, f.owner, f.createVault(t, f.owner).ID, 40)
	}
	open := f.createVault(t, f.owner)
	sub := hub.Subscribe(open.ID)
	defer sub.Close()

	_, err := f.users.ResetPassword(ctx, ResetPasswordInputs{Actor: f.adminID(t), ID: f.owner, Keys: keyMaterial(t)})
	require.NoError(t, err)
	assert.Equal(t, 0, f.countVaults(t, f.owner))
	var items int
	require.NoError(t, f.pool.QueryRow(ctx, "SELECT count(*) FROM vault_items").Scan(&items))
	assert.Zero(t, items)
	assert.Equal(t, EventVaultGone, receive(t, sub).Type, "an open owner stream is told")

	f.createVault(t, f.owner)
	require.NoError(t, f.users.Delete(ctx, f.adminID(t), f.owner))
	assert.Equal(t, 0, f.countVaults(t, f.owner))

	_, err = f.vaults.Get(ctx, f.other, mustUUID(t, kept.ID))
	assert.NoError(t, err, "another account's vault is untouched")
	assert.False(t, errors.Is(err, ErrNotFound))
}

func TestVaultEvents_AStreamLivesWhileItsSessionAndVaultDo(t *testing.T) {
	f := newVaultFixture(t)
	ctx := context.Background()
	principal := f.principalOf(t, f.adminID(t))
	vault := f.createVault(t, f.adminID(t))
	vid := mustUUID(t, vault.ID)
	seq, err := f.vaults.StreamState(ctx, principal, vid)
	require.NoError(t, err)
	assert.Equal(t, int64(1), seq)
	f.addItem(t, f.adminID(t), vault.ID, 40)
	seq, err = f.vaults.StreamState(ctx, principal, vid)
	require.NoError(t, err)
	assert.Equal(t, int64(2), seq, "a reconnecting client compares this seq")

	require.NoError(t, f.sessions.End(ctx, principal.SessionID))
	_, err = f.vaults.StreamState(ctx, principal, vid)
	assert.ErrorIs(t, err, ErrNotFound, "a stream ends with its session")
}
