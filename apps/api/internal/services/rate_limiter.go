package services

import (
	"context"
	"time"
)

// RateRule is one limit: at most Limit events of Kind per key within the sliding Window.
type RateRule struct {
	Kind   string
	Limit  int
	Window time.Duration
}

// The limits of plan sections 6.1 and 11, per client address.
var (
	// RegisterRule: 5 registrations per address per hour (plan section 1.3, Q1).
	RegisterRule = RateRule{Kind: "register", Limit: 5, Window: time.Hour}
	// SignInFailureRule: 10 failed sign-ins or key changes per address per 15 minutes.
	SignInFailureRule = RateRule{Kind: "sign-in-failure", Limit: 10, Window: 15 * time.Minute}
	// PreloginRule: 30 prelogin lookups per address per 10 minutes.
	PreloginRule = RateRule{Kind: "prelogin", Limit: 30, Window: 10 * time.Minute}
	// ViewerIssueRule: 30 new viewer identifiers per address per hour (plan section 6.2).
	ViewerIssueRule = RateRule{Kind: "viewer-issue", Limit: 30, Window: time.Hour}
	// ShareHelloRule: 120 hello requests per address per 10 minutes.
	ShareHelloRule = RateRule{Kind: "share-hello", Limit: 120, Window: 10 * time.Minute}
	// ShareUnlockRule: 60 unlock requests per address per 10 minutes (the attempt rules of plan
	// section 6.2 do the real counting, per viewer and per vault).
	ShareUnlockRule = RateRule{Kind: "share-unlock", Limit: 60, Window: 10 * time.Minute}
	// ShareMissRule: 20 unknown or expired tags per address per hour; past it, every hello and
	// unlock from the address is refused, known tag or not, so the refusal reveals nothing.
	ShareMissRule = RateRule{Kind: "share-miss", Limit: 20, Window: time.Hour}
	// SSOStartRule: 30 single sign-on starts per address per 10 minutes (each stores a handshake).
	SSOStartRule = RateRule{Kind: "sso-start", Limit: 30, Window: 10 * time.Minute}
)

// RateLimiter counts events in the database, so every instance shares one count and a restart
// loses nothing (plan section 10). Keys are keyed hashes, never raw addresses.
type RateLimiter interface {
	// Take counts one event when the key is under the limit and reports whether it was; an event
	// over the limit is refused and not counted. Concurrent calls for one key are serialised.
	Take(ctx context.Context, rule RateRule, key []byte) (bool, error)
	// Exceeded reports whether the key has reached the limit, without counting anything.
	Exceeded(ctx context.Context, rule RateRule, key []byte) (bool, error)
	// Record counts one event unconditionally (e.g. a failed sign-in).
	Record(ctx context.Context, rule RateRule, key []byte) error
}
