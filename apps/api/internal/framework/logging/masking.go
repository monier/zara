package logging

import (
	"context"
	"log/slog"
	"math"
	"strings"
)

// The masking pipeline of the runner's standards/observability.md → Data masking, realised as a
// wrapping slog.Handler (its Go hook). Call sites log raw values under canonical attribute names;
// this handler — registered once in New, in front of every sink — decides what is emitted.

const maskedTail = "***"

// maskKind is one per row of the standard's field table that this app needs.
type maskKind int

const (
	maskEmailKind maskKind = iota
	maskNameKind
	maskSecretKind
)

// maskByKey is THE app's single masking configuration: canonical attribute names (matched
// case-insensitively) and how each is masked. Masking is name-keyed: a value logged under a name
// that is not listed here is emitted as it is, so new sensitive values are logged under one of these
// names, or the name is added here — never masked by hand at the call site.
//
// Zara's zero-knowledge rule (root AGENTS.md rule 2) adds its own secrets to the standard's: the
// lookup tag of a vault, the share verifier, auth keys, wrapped keys and every sealed value. They
// are fully redacted. `vaultId` is NOT listed: in server logs it is the server's row id (a UUID);
// the short vault ID of a share link never reaches the server at all.
var maskByKey = map[string]maskKind{
	"email": maskEmailKind,
	// No person name is logged by this app (the email is its only personal field); "name" in its
	// logs is a job run's descriptive name and stays readable.

	// Credentials and secrets of the standard.
	"password":      maskSecretKind,
	"passphrase":    maskSecretKind,
	"token":         maskSecretKind,
	"sessiontoken":  maskSecretKind,
	"sessionid":     maskSecretKind,
	"cookie":        maskSecretKind,
	"authorization": maskSecretKind,
	"secret":        maskSecretKind,
	"clientsecret":  maskSecretKind,
	"apikey":        maskSecretKind,
	// The chunk storage's credentials (never logged; the net under that rule).
	"secretaccesskey": maskSecretKind,
	"accesskeyid":     maskSecretKind,

	// Zara's zero-knowledge values.
	"authkey":           maskSecretKind,
	"currentauthkey":    maskSecretKind,
	"authhash":          maskSecretKind,
	"verifier":          maskSecretKind,
	"verifierhash":      maskSecretKind,
	"tag":               maskSecretKind,
	"sharesalt":         maskSecretKind,
	"wrappedaccountkey": maskSecretKind,
	"wrappedvkowner":    maskSecretKind,
	"wrappedvkshare":    maskSecretKind,
	"encpassword":       maskSecretKind,
	"encvaultid":        maskSecretKind,
	"encname":           maskSecretKind,
	"encpayload":        maskSecretKind,
	"fragment":          maskSecretKind,

	// Single sign-on handshake values.
	"code":         maskSecretKind,
	"state":        maskSecretKind,
	"nonce":        maskSecretKind,
	"pkceverifier": maskSecretKind,
	"idtoken":      maskSecretKind,
}

// kindOf returns the masking of a canonical attribute name (case-insensitive).
func kindOf(key string) (maskKind, bool) {
	kind, ok := maskByKey[strings.ToLower(key)]
	return kind, ok
}

// applyMask is the 40/60 rule and full redaction — pure, testable without a logger.
func applyMask(value string, kind maskKind) string {
	if kind == maskSecretKind {
		// The marker even for an empty value: the log never reveals whether a secret was present.
		return maskedTail
	}
	if value == "" {
		return ""
	}
	if kind == maskEmailKind {
		return maskEmail(value)
	}
	return keepLeading40Percent(value)
}

// maskEmail keeps ⌈40%⌉ of the local part and masks the rest and the whole domain:
// jane.doe@example.com → jane***@***. A malformed value falls back to the name rule.
func maskEmail(value string) string {
	at := strings.IndexByte(value, '@')
	if at <= 0 {
		return keepLeading40Percent(value)
	}
	local := []rune(value[:at])
	return string(local[:keepCount(local)]) + maskedTail + "@" + maskedTail
}

// keepLeading40Percent keeps ⌈40%⌉ of the runes (at least one) and masks the rest, one '*' each.
func keepLeading40Percent(value string) string {
	runes := []rune(value)
	kept := keepCount(runes)
	return string(runes[:kept]) + strings.Repeat("*", len(runes)-kept)
}

func keepCount(runes []rune) int {
	keep := int(math.Ceil(float64(len(runes)) * 0.4))
	return max(1, min(keep, len(runes)))
}

// maskingHandler rewrites every masked attribute before the wrapped handler sees it — in Handle for
// the entry's own attributes AND in WithAttrs for attributes bound ahead (logger.With), which slog
// keeps on the handler and never replays through Handle.
type maskingHandler struct {
	inner slog.Handler
}

func newMaskingHandler(inner slog.Handler) slog.Handler { return maskingHandler{inner: inner} }

func (h maskingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.inner.Enabled(ctx, level)
}

func (h maskingHandler) Handle(ctx context.Context, record slog.Record) error {
	masked := slog.NewRecord(record.Time, record.Level, record.Message, record.PC)
	record.Attrs(func(a slog.Attr) bool {
		masked.AddAttrs(maskAttr(a))
		return true
	})
	return h.inner.Handle(ctx, masked)
}

func (h maskingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	masked := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		masked[i] = maskAttr(a)
	}
	return maskingHandler{inner: h.inner.WithAttrs(masked)}
}

func (h maskingHandler) WithGroup(name string) slog.Handler {
	return maskingHandler{inner: h.inner.WithGroup(name)}
}

// maskAttr masks one attribute, recursing into groups so a nested context is masked field by field.
func maskAttr(a slog.Attr) slog.Attr {
	a.Value = a.Value.Resolve() // a LogValuer cannot slip past unresolved
	if a.Value.Kind() == slog.KindGroup {
		group := a.Value.Group()
		out := make([]slog.Attr, len(group))
		for i, ga := range group {
			out[i] = maskAttr(ga)
		}
		return slog.Attr{Key: a.Key, Value: slog.GroupValue(out...)}
	}
	if kind, ok := kindOf(a.Key); ok {
		return slog.String(a.Key, applyMask(a.Value.String(), kind))
	}
	return a
}
