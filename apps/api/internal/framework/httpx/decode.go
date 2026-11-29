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

// DecodeJSON reads one JSON object into dst, refusing unknown fields, trailing data and bodies
// larger than MaxJSONBody.
func DecodeJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxJSONBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return fmt.Errorf("%w: %w", ErrBadJSON, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data", ErrBadJSON)
	}
	return nil
}
