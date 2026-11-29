// Package validation holds the boundary validator (go-playground/validator, one validator per
// endpoint expressed as struct tags on its …Request) and the reusable rules endpoints compose.
package validation

import (
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"
)

// Error names the first field that broke a rule, by its JSON name.
type Error struct {
	Field string
	Rule  string
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s is invalid (%s)", e.Field, e.Rule)
}

// Validator validates …Request structs.
type Validator struct {
	validate *validator.Validate
}

// New returns a validator with the shared rules registered:
//
//	b64url=N  base64url without padding (RFC 4648 §5) decoding to exactly N bytes
//	sealed=N  base64url of an AES-GCM sealed value: nonce 12 ‖ ciphertext ‖ tag 16, at most N bytes
func New() *Validator {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.RegisterTagNameFunc(func(field reflect.StructField) string {
		name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
		if name == "" || name == "-" {
			return field.Name
		}
		return name
	})
	if err := v.RegisterValidation("b64url", base64URLOfLength); err != nil {
		panic(err) // programmer error: the rule name is fixed
	}
	if err := v.RegisterValidation("sealed", sealedOfAtMost); err != nil {
		panic(err)
	}
	return &Validator{validate: v}
}

// Struct validates s and returns an *Error for the first broken rule.
func (v *Validator) Struct(s any) error {
	err := v.validate.Struct(s)
	if err == nil {
		return nil
	}
	var fieldErrors validator.ValidationErrors
	if errors.As(err, &fieldErrors) && len(fieldErrors) > 0 {
		first := fieldErrors[0]
		path := first.Namespace()
		if _, rest, ok := strings.Cut(path, "."); ok {
			path = rest
		}
		return &Error{Field: path, Rule: first.Tag()}
	}
	return err
}

// DecodeBase64URL decodes an unpadded base64url string (already validated with b64url).
func DecodeBase64URL(value string) ([]byte, error) {
	return base64.RawURLEncoding.Strict().DecodeString(value)
}

// EncodeBase64URL encodes bytes as unpadded base64url, the API's encoding for every byte value.
func EncodeBase64URL(value []byte) string {
	return base64.RawURLEncoding.EncodeToString(value)
}

func base64URLOfLength(fl validator.FieldLevel) bool {
	want, err := strconv.Atoi(fl.Param())
	if err != nil {
		return false
	}
	decoded, err := DecodeBase64URL(fl.Field().String())
	return err == nil && len(decoded) == want
}

// SealedOverhead is the size of an AES-GCM sealed value with an empty plaintext: nonce and tag.
const SealedOverhead = 12 + 16

func sealedOfAtMost(fl validator.FieldLevel) bool {
	most, err := strconv.Atoi(fl.Param())
	if err != nil {
		return false
	}
	decoded, err := DecodeBase64URL(fl.Field().String())
	return err == nil && len(decoded) >= SealedOverhead && len(decoded) <= most
}
