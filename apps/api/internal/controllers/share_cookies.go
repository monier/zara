package controllers

import (
	"crypto/hmac"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"zara/api/internal/framework/security"
	"zara/api/internal/framework/validation"
)

// Viewer cookies (plan section 6.2). Neither carries a vault ID, a password or a verifier.
const (
	// ViewerCookieName holds the server-issued viewer identifier, signed under APP_SECRET.
	ViewerCookieName = "zara_viewer"
	// ViewerCookieLifetime is 400 days.
	ViewerCookieLifetime = 400 * 24 * time.Hour
	// ShareSessionCookieName holds a viewer session token. Its Path is the vault's own share
	// routes (/api/v1/share/<tag>), so a browser holds one per vault and sends it nowhere else.
	ShareSessionCookieName = "zara_share"
	sharePathPrefix        = "/api/v1/share"
)

// signViewerID returns the cookie value of a viewer identifier: id ‖ "." ‖ HMAC(id).
func signViewerID(hasher *security.KeyedHasher, id pgtype.UUID) string {
	mac := hasher.Hash(security.PurposeViewerID, id.Bytes[:])
	return validation.EncodeBase64URL(id.Bytes[:]) + "." + validation.EncodeBase64URL(mac)
}

// viewerIDFrom returns the identifier of a well-signed viewer cookie; an invalid UUID otherwise.
func viewerIDFrom(hasher *security.KeyedHasher, r *http.Request) pgtype.UUID {
	cookie, err := r.Cookie(ViewerCookieName)
	if err != nil || len(cookie.Value) > 128 {
		return pgtype.UUID{}
	}
	idPart, macPart, ok := strings.Cut(cookie.Value, ".")
	if !ok {
		return pgtype.UUID{}
	}
	id, err := validation.DecodeBase64URL(idPart)
	if err != nil || len(id) != 16 {
		return pgtype.UUID{}
	}
	mac, err := validation.DecodeBase64URL(macPart)
	if err != nil || !hmac.Equal(mac, hasher.Hash(security.PurposeViewerID, id)) {
		return pgtype.UUID{}
	}
	var out pgtype.UUID
	copy(out.Bytes[:], id)
	out.Valid = true
	return out
}

func setViewerCookie(w http.ResponseWriter, hasher *security.KeyedHasher, id pgtype.UUID) {
	http.SetCookie(w, &http.Cookie{
		Name: ViewerCookieName, Value: signViewerID(hasher, id), Path: sharePathPrefix,
		MaxAge: int(ViewerCookieLifetime.Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func shareSessionPath(tagText string) string { return sharePathPrefix + "/" + tagText }

// setShareSessionCookie is persistent until the vault's latest possible expiry, so a browser
// restart keeps the vault open (plan section 10).
func setShareSessionCookie(w http.ResponseWriter, tagText, token string, expires time.Time) {
	maxAge := max(1, int(time.Until(expires).Seconds()))
	http.SetCookie(w, &http.Cookie{
		Name: ShareSessionCookieName, Value: token, Path: shareSessionPath(tagText),
		MaxAge: maxAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

func clearShareSessionCookie(w http.ResponseWriter, tagText string) {
	http.SetCookie(w, &http.Cookie{
		Name: ShareSessionCookieName, Value: "", Path: shareSessionPath(tagText),
		MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}
