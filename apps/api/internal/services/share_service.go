package services

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

// The share-password rules of plan section 6.2.
const (
	// MaxViewerFailures is how many failed attempts one viewer may make on one vault in
	// ViewerFailureWindow; after the last, the viewer is locked until the oldest is that old.
	MaxViewerFailures = 3
	// ViewerFailureWindow is the rolling window of MaxViewerFailures.
	ViewerFailureWindow = 24 * time.Hour
	// ViewerRetryWait is the wait after each failure before the next attempt is accepted.
	ViewerRetryWait = 30 * time.Second
	// WarningThreshold: the owner is warned when failed_total − failed_ack exceeds it.
	WarningThreshold = 10
	// AutoRotateFailures: at this many failures on one password, the vault waits for its owner's
	// browser to rotate it.
	AutoRotateFailures = 20
	// ViewerStreamFreshness: a viewer stream row older than this no longer counts as viewing
	// (its instance stopped refreshing it).
	ViewerStreamFreshness = 50 * time.Second
)

// Share errors.
var (
	// ErrViewerRequired is an unlock without a known viewer identifier (hello first).
	ErrViewerRequired = errors.New("viewer identifier required")
	// ErrSharePaused is an attempt while the vault waits for its automatic rotation: refused and
	// not counted.
	ErrSharePaused = errors.New("share paused until the password is rotated")
	// ErrRotationConflict is a rotation of a password generation that is no longer the current one.
	ErrRotationConflict = errors.New("password generation changed meanwhile")
)

// AttemptState is a viewer's standing on one vault, from the server's counters.
type AttemptState struct {
	// AttemptsLeft is how many failed attempts the viewer may still make in the window.
	AttemptsLeft int
	// RetryAt is when the next attempt is accepted, while the 30-second wait runs.
	RetryAt *time.Time
	// LockedUntil is when the oldest of three failures leaves the window, while locked.
	LockedUntil *time.Time
	// Now is the share clock's time the state was computed at (for relative countdowns).
	Now time.Time
}

// Attempt refusals and failures.
const (
	AttemptWrong  = "wrong"  // counted: wrong password, wrong epoch or malformed verifier alike
	AttemptWait   = "wait"   // refused, not counted: inside the 30-second wait
	AttemptLocked = "locked" // refused, not counted: three failures in the window
)

// AttemptError is an unlock that did not open the vault, with the viewer's state afterwards.
type AttemptError struct {
	Kind  string
	State AttemptState
}

func (e *AttemptError) Error() string { return "share attempt " + e.Kind }

// HelloInputs is POST /share/{tag}/hello.
type HelloInputs struct {
	Tag []byte
	// ViewerID is the identifier from the signed cookie; invalid when absent or unknown.
	ViewerID      pgtype.UUID
	ClientAddress string
}

// HelloOutputs is what a viewer needs before the gate.
type HelloOutputs struct {
	// ViewerID is the viewer's identifier; Issued when it was created by this call.
	ViewerID pgtype.UUID
	Issued   bool
	// Found is false for an unknown or expired tag (the same answer for both).
	Found     bool
	ShareSalt []byte
	PwEpoch   int32
	// Paused: the vault waits for its automatic rotation and accepts no attempt.
	Paused bool
	State  AttemptState
}

// UnlockInputs is POST /share/{tag}/unlock.
type UnlockInputs struct {
	Tag           []byte
	ViewerID      pgtype.UUID
	PwEpoch       int32
	Verifier      []byte
	ClientAddress string
}

// UnlockOutputs opens the vault: a viewer session and the share copy of the vault key.
type UnlockOutputs struct {
	Token          string
	ExpiresAt      time.Time
	WrappedVKShare []byte
	ShareSalt      []byte
	PwEpoch        int32
}

// ViewerSession is a resolved viewer session.
type ViewerSession struct {
	SessionID pgtype.UUID
	ViewerID  pgtype.UUID
	VaultID   pgtype.UUID
}

// SharedVault is what a viewer reads: ciphertext only.
type SharedVault struct {
	EncName   []byte
	ExpiresAt time.Time
	Seq       int64
	PwEpoch   int32
	Items     []VaultItem
}

// ShareService is the viewer side (plan sections 5, 6.2 and 7): no account, addressed by tag. It
// never sees the vault ID or the password — only the tag, the verifier (it stores its SHA-256) and
// ciphertext. It has no route that changes content.
type ShareService interface {
	// Hello issues a viewer identifier when the caller has none and returns the share salt, the
	// password generation and the viewer's attempt state. Unknown and expired tags answer
	// Found=false alike; they are counted per address (ErrRateLimited past the limit).
	Hello(ctx context.Context, in HelloInputs) (HelloOutputs, error)
	// Unlock checks a verifier under the attempt rules, in one transaction holding the vault's row
	// lock: an *AttemptError, ErrSharePaused, ErrViewerRequired, ErrNotFound or ErrRateLimited.
	Unlock(ctx context.Context, in UnlockInputs) (UnlockOutputs, error)
	// ResolveSession returns the viewer session of token on the vault of tag: ErrUnauthenticated
	// when it is unknown, expired, revoked or of an older password generation; ErrNotFound when
	// the vault is gone.
	ResolveSession(ctx context.Context, tag []byte, token string) (ViewerSession, error)
	// Read returns the vault's ciphertext and items.
	Read(ctx context.Context, session ViewerSession) (SharedVault, error)
	// ReadItem returns one item.
	ReadItem(ctx context.Context, session ViewerSession, itemID pgtype.UUID) (VaultItem, error)
	// StreamState is the vault's seq while the session is valid; ErrNotFound otherwise.
	StreamState(ctx context.Context, session ViewerSession) (int64, error)
	// VaultLive reports whether the vault still exists and has not expired.
	VaultLive(ctx context.Context, vaultID pgtype.UUID) (bool, error)
	// OpenStream records an open viewer stream ("Viewing now") and tells the owner stream.
	OpenStream(ctx context.Context, session ViewerSession) (pgtype.UUID, error)
	// TouchStream keeps the stream counted.
	TouchStream(ctx context.Context, streamID pgtype.UUID) error
	// CloseStream removes the stream and tells the owner stream.
	CloseStream(ctx context.Context, session ViewerSession, streamID pgtype.UUID) error
}
