package httpx

import (
	"io"
	"net/http"
	"strings"
)

// DrainUnreadBody reads and discards, after the handler, what is left of a request body of at most
// limit bytes, so a refusal sent before the body was read (a chunk of the wrong length, a missing
// session, a full vault) reaches the client as its status on a connection that stays open.
//
// Without it, Go's server reads at most 256 KiB of an unread body after the handler; past that it
// answers "Connection: close" and closes while the client is still sending, the kernel resets the
// connection, and the client (a browser, Node's fetch) reports a network error instead of the
// refusal. Browsers never send "Expect: 100-continue", so refusing before the body is sent is not
// available to them; reading the rest, bounded, is the only answer that always arrives.
//
// The bound keeps a large body from tying up the server: a body declared longer than limit is not
// read (Go closes the connection, as before), and a body of unknown length is read up to limit.
// A client that asked "Expect: 100-continue" and was refused never sends its body: nothing to read.
// The handler's response is still buffered when this runs (error envelopes are far below the
// writer's buffer), so Go decides the connection's fate only after the body was consumed.
func DrainUnreadBody(limit int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r)
			if r.Body == nil || r.Body == http.NoBody || r.ContentLength == 0 || r.ContentLength > limit {
				return
			}
			if strings.EqualFold(r.Header.Get("Expect"), "100-continue") {
				return
			}
			_, _ = io.CopyN(io.Discard, r.Body, limit)
		})
	}
}
