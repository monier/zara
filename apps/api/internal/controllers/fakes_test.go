package controllers

import (
	"context"
	"io"
	"strings"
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
func (f *fakeAccounts) SignInWithIdentity(_ context.Context, in services.IdentityInputs) (services.SignInOutputs, error) {
	f.lastEmail = in.Email
	return f.result()
}

// fakeVaults returns err when set, else fixed values; it records what reached it.
type fakeVaults struct {
	err     error
	calls   int
	created services.CreateVaultInputs
	item    services.CreateItemInputs
	rotated *services.RotateInputs
	acked   string
}

var fakeVault = services.VaultDetail{VaultSummary: services.VaultSummary{ID: "v1", EncVaultID: make([]byte, 36), EncName: make([]byte, 40),
	WrappedVKOwner: make([]byte, 60), CreatedAt: time.Unix(0, 0), ExpiresAt: time.Unix(3600, 0), MaxExpiresAt: time.Unix(7200, 0), Seq: 1}}

func (f *fakeVaults) List(context.Context, pgtype.UUID) ([]services.VaultSummary, error) {
	f.calls++
	return []services.VaultSummary{fakeVault.VaultSummary}, f.err
}
func (f *fakeVaults) Create(_ context.Context, in services.CreateVaultInputs) (services.VaultDetail, error) {
	f.calls++
	f.created = in
	return fakeVault, f.err
}
func (f *fakeVaults) Get(context.Context, pgtype.UUID, pgtype.UUID) (services.VaultDetail, error) {
	f.calls++
	return fakeVault, f.err
}
func (f *fakeVaults) Update(context.Context, services.UpdateVaultInputs) (services.VaultDetail, error) {
	f.calls++
	return fakeVault, f.err
}
func (f *fakeVaults) Delete(context.Context, pgtype.UUID, pgtype.UUID) error { f.calls++; return f.err }
func (f *fakeVaults) GetItem(context.Context, pgtype.UUID, pgtype.UUID, pgtype.UUID) (services.VaultItem, error) {
	f.calls++
	return services.VaultItem{ID: "i1", Type: "text", Rev: 1}, f.err
}
func (f *fakeVaults) CreateItem(_ context.Context, in services.CreateItemInputs) (services.ItemChange, error) {
	f.calls++
	f.item = in
	return services.ItemChange{Item: services.VaultItem{ID: "i1", Type: "text", Rev: 1}, Seq: 2}, f.err
}
func (f *fakeVaults) UpdateItem(context.Context, services.UpdateItemInputs) (services.ItemChange, error) {
	f.calls++
	return services.ItemChange{Item: services.VaultItem{ID: "i1", Type: "text", Rev: 2}, Seq: 3}, f.err
}
func (f *fakeVaults) DeleteItem(context.Context, pgtype.UUID, pgtype.UUID, pgtype.UUID) (int64, error) {
	f.calls++
	return 4, f.err
}
func (f *fakeVaults) ReorderItems(context.Context, pgtype.UUID, pgtype.UUID, []pgtype.UUID) (int64, error) {
	f.calls++
	return 5, f.err
}
func (f *fakeVaults) StreamState(context.Context, services.Principal, pgtype.UUID) (int64, error) {
	return 1, f.err
}

func (f *fakeVaults) Rotate(_ context.Context, in services.RotateInputs) (services.VaultDetail, error) {
	f.rotated = &in
	return services.VaultDetail{VaultSummary: services.VaultSummary{ID: "v1"}, PwEpoch: in.BasePwEpoch + 1}, f.err
}

func (f *fakeVaults) Ack(_ context.Context, _, _ pgtype.UUID, kind string) (services.VaultDetail, error) {
	f.acked = kind
	return services.VaultDetail{VaultSummary: services.VaultSummary{ID: "v1"}}, f.err
}

func (f *fakeVaults) ShareCounters(context.Context, services.Principal, pgtype.UUID) (services.ShareCounters, int64, error) {
	return services.ShareCounters{}, 1, f.err
}

// fakeShares is a ShareService with fixed answers; it records what reached it.
type fakeShares struct {
	err       error
	helloIn   *services.HelloInputs
	unlockIn  *services.UnlockInputs
	hello     services.HelloOutputs
	unlock    services.UnlockOutputs
	session   services.ViewerSession
	sessionOK bool
	token     string
}

func (f *fakeShares) Hello(_ context.Context, in services.HelloInputs) (services.HelloOutputs, error) {
	f.helloIn = &in
	return f.hello, f.err
}

func (f *fakeShares) Unlock(_ context.Context, in services.UnlockInputs) (services.UnlockOutputs, error) {
	f.unlockIn = &in
	return f.unlock, f.err
}

func (f *fakeShares) ResolveSession(_ context.Context, _ []byte, token string) (services.ViewerSession, error) {
	f.token = token
	if !f.sessionOK {
		return services.ViewerSession{}, services.ErrUnauthenticated
	}
	return f.session, nil
}

func (f *fakeShares) Read(context.Context, services.ViewerSession) (services.SharedVault, error) {
	return services.SharedVault{Seq: 3, PwEpoch: 1}, f.err
}

func (f *fakeShares) ReadItem(context.Context, services.ViewerSession, pgtype.UUID) (services.VaultItem, error) {
	return services.VaultItem{ID: "i1", Type: "text", Rev: 2}, f.err
}

func (f *fakeShares) StreamState(context.Context, services.ViewerSession) (int64, error) {
	return 3, f.err
}

func (f *fakeShares) VaultLive(context.Context, pgtype.UUID) (bool, error) { return true, nil }

func (f *fakeShares) OpenStream(context.Context, services.ViewerSession) (pgtype.UUID, error) {
	return pgtype.UUID{Valid: true}, nil
}

func (f *fakeShares) TouchStream(context.Context, pgtype.UUID) error { return nil }

func (f *fakeShares) CloseStream(context.Context, services.ViewerSession, pgtype.UUID) error {
	return nil
}

// fakeFiles is a FileService with fixed answers; calls count on the vault fake ("nothing reached
// the service" covers both).
type fakeFiles struct {
	vaults  *fakeVaults
	created services.CreateFileInputs
	stored  []byte
}

func (f *fakeFiles) CreateFile(_ context.Context, in services.CreateFileInputs) (services.ItemChange, error) {
	f.vaults.calls++
	f.created = in
	return services.ItemChange{Item: services.VaultItem{ID: "i1", Type: "file", Rev: 1, State: "uploading", ChunkCount: int32(in.ChunkCount)}, Seq: 2}, f.vaults.err
}

func (f *fakeFiles) PrepareChunk(_ context.Context, owner, vaultID, itemID pgtype.UUID, index int) (services.ChunkSlot, error) {
	f.vaults.calls++
	return services.ChunkSlot{Owner: owner, VaultID: vaultID, ItemID: itemID, Index: index, Size: 26}, f.vaults.err
}

func (f *fakeFiles) StoreChunk(_ context.Context, slot services.ChunkSlot, body io.Reader) (services.UploadState, error) {
	b, err := io.ReadAll(body)
	if err != nil || int64(len(b)) != slot.Size {
		return services.UploadState{}, services.ErrChunkSize
	}
	f.stored = b
	return services.UploadState{ItemID: "i1", State: "uploading", ChunkCount: 1, Received: []int32{0}}, nil
}

func (f *fakeFiles) Upload(context.Context, pgtype.UUID, pgtype.UUID, pgtype.UUID) (services.UploadState, error) {
	f.vaults.calls++
	return services.UploadState{ItemID: "i1", State: "uploading", ChunkCount: 1}, f.vaults.err
}

func (f *fakeFiles) Complete(context.Context, pgtype.UUID, pgtype.UUID, pgtype.UUID) (services.ItemChange, error) {
	f.vaults.calls++
	return services.ItemChange{Item: services.VaultItem{ID: "i1", Type: "file", Rev: 1, State: "ready"}, Seq: 3}, f.vaults.err
}

func (f *fakeFiles) OpenOwnerChunk(context.Context, pgtype.UUID, pgtype.UUID, pgtype.UUID, int) (io.ReadCloser, int64, error) {
	f.vaults.calls++
	if f.vaults.err != nil {
		return nil, 0, f.vaults.err
	}
	return io.NopCloser(strings.NewReader("ciphertext")), 10, nil
}

func (f *fakeFiles) OpenViewerChunk(context.Context, services.ViewerSession, pgtype.UUID, int) (io.ReadCloser, int64, error) {
	return io.NopCloser(strings.NewReader("ciphertext")), 10, nil
}
