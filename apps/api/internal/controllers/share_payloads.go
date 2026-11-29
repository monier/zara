package controllers

import (
	"math"
	"time"

	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
)

// UnlockRequest is the body of POST /api/v1/share/{tag}/unlock. The verifier is HMAC(HKDF(LS,
// "zara/share-auth"), shareSalt ‖ password): the password itself never leaves the browser.
type UnlockRequest struct {
	// PwEpoch is the password generation the verifier was computed for (from hello).
	PwEpoch int32 `json:"pwEpoch" validate:"required,min=1"`
	// Verifier is base64url of 32 bytes; anything else counts as a wrong password.
	Verifier string `json:"verifier" validate:"required,max=128"`
}

// AttemptStatePayload is a viewer's standing on a vault, all from server values. The relative
// seconds let the page count down whatever its own clock says.
type AttemptStatePayload struct {
	AttemptsLeft     int     `json:"attemptsLeft"`
	RetryAt          *string `json:"retryAt"`
	RetryInSeconds   int     `json:"retryInSeconds"`
	LockedUntil      *string `json:"lockedUntil"`
	LockedForSeconds int     `json:"lockedForSeconds"`
}

// HelloResponse is the data of POST /api/v1/share/{tag}/hello.
type HelloResponse struct {
	ShareSalt string `json:"shareSalt"`
	PwEpoch   int32  `json:"pwEpoch"`
	// Paused: the vault accepts no attempt until its owner's browser rotates the password.
	Paused bool `json:"paused"`
	AttemptStatePayload
}

// UnlockResponse is the data of a successful unlock: the share copy of the vault key.
type UnlockResponse struct {
	WrappedVKShare string `json:"wrappedVkShare"`
	ShareSalt      string `json:"shareSalt"`
	PwEpoch        int32  `json:"pwEpoch"`
}

// SharedVaultPayload is what a viewer reads: ciphertext, expiry, seq, items.
type SharedVaultPayload struct {
	EncName   string        `json:"encName"`
	ExpiresAt string        `json:"expiresAt"`
	Seq       int64         `json:"seq"`
	PwEpoch   int32         `json:"pwEpoch"`
	Items     []ItemPayload `json:"items"`
}

// SharedVaultResponse is the data of GET /api/v1/share/{tag}.
type SharedVaultResponse struct {
	Vault SharedVaultPayload `json:"vault"`
}

func secondsUntil(t time.Time, now time.Time) int {
	return max(0, int(math.Ceil(t.Sub(now).Seconds())))
}

func toAttemptStatePayload(state services.AttemptState) AttemptStatePayload {
	out := AttemptStatePayload{AttemptsLeft: state.AttemptsLeft}
	if state.RetryAt != nil {
		s := formatTime(*state.RetryAt)
		out.RetryAt, out.RetryInSeconds = &s, secondsUntil(*state.RetryAt, state.Now)
	}
	if state.LockedUntil != nil {
		s := formatTime(*state.LockedUntil)
		out.LockedUntil, out.LockedForSeconds = &s, secondsUntil(*state.LockedUntil, state.Now)
	}
	return out
}

func toSharedVaultPayload(v services.SharedVault) SharedVaultPayload {
	items := make([]ItemPayload, 0, len(v.Items))
	for _, item := range v.Items {
		items = append(items, toItemPayload(item))
	}
	return SharedVaultPayload{
		EncName: validation.EncodeBase64URL(v.EncName), ExpiresAt: formatTime(v.ExpiresAt), Seq: v.Seq,
		PwEpoch: v.PwEpoch, Items: items,
	}
}
