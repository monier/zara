package httpx

import "net/http"

// CSRFHeader must accompany every state-changing API request. A cross-site form cannot set a
// header, and a cross-site script cannot send one without a CORS preflight this API never grants;
// with SameSite=Lax session cookies this closes cross-site request forgery.
const CSRFHeader = "X-Zara-Csrf"

// RequireCSRFHeader refuses POST, PUT and DELETE requests that lack CSRFHeader with 403.
func RequireCSRFHeader(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost, http.MethodPut, http.MethodDelete:
			if r.Header.Get(CSRFHeader) != "1" {
				Failure(w, http.StatusForbidden, CodeForbidden, "This request is missing its anti-forgery header.")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
