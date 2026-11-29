package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// MaxJSONBody bounds every JSON request body; account payloads are a few hundred bytes.
const MaxJSONBody = 16 << 10

// ErrBadJSON reports a body that is not one JSON object of the expected shape.
var ErrBadJSON = errors.New("malformed request body")

// ErrBodyTooLarge reports a body over the route's size cap (it also matches ErrBadJSON).
var ErrBodyTooLarge = errors.New("request body too large")

// DecodeJSON reads one JSON object into dst, refusing unknown fields, trailing data and bodies
// larger than MaxJSONBody.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	return DecodeJSONLimit(w, r, dst, MaxJSONBody)
}

// DecodeJSONLimit is DecodeJSON with the route's own size cap (routes carrying ciphertext);
// a body over it fails with ErrBodyTooLarge.
func DecodeJSONLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			return fmt.Errorf("%w: %w", ErrBadJSON, ErrBodyTooLarge)
		}
		return fmt.Errorf("%w: %w", ErrBadJSON, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data", ErrBadJSON)
	}
	return nil
}
