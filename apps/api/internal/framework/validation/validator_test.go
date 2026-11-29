package validation

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sample struct {
	Email string `json:"email" validate:"required,email,max=254"`
	Key   string `json:"authKey" validate:"required,b64url=4"`
	Inner inner  `json:"kdfParams"`
}

type inner struct {
	Memory int `json:"memoryKiB" validate:"min=10"`
}

func TestValidator_AcceptsAValidStruct(t *testing.T) {
	err := New().Struct(sample{Email: "jane.doe@example.com", Key: "AQIDBA", Inner: inner{Memory: 10}})
	require.NoError(t, err)
}

func TestValidator_NamesTheFieldByItsJSONName(t *testing.T) {
	cases := map[string]struct {
		in    sample
		field string
		rule  string
	}{
		"missing email":     {sample{Key: "AQIDBA", Inner: inner{10}}, "email", "required"},
		"bad email":         {sample{Email: "nope", Key: "AQIDBA", Inner: inner{10}}, "email", "email"},
		"long email":        {sample{Email: strings.Repeat("a", 250) + "@example.com", Key: "AQIDBA", Inner: inner{10}}, "email", "max"},
		"short key":         {sample{Email: "a@example.com", Key: "AQID", Inner: inner{10}}, "authKey", "b64url"},
		"padded key":        {sample{Email: "a@example.com", Key: "AQIDBA==", Inner: inner{10}}, "authKey", "b64url"},
		"standard alphabet": {sample{Email: "a@example.com", Key: "+/+/+w", Inner: inner{10}}, "authKey", "b64url"},
		"nested":            {sample{Email: "a@example.com", Key: "AQIDBA", Inner: inner{1}}, "kdfParams.memoryKiB", "min"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := New().Struct(tc.in)
			var verr *Error
			require.ErrorAs(t, err, &verr)
			assert.Equal(t, tc.field, verr.Field)
			assert.Equal(t, tc.rule, verr.Rule)
		})
	}
}

func TestBase64URL_RoundTrips(t *testing.T) {
	out, err := DecodeBase64URL(EncodeBase64URL([]byte{0xfb, 0xff, 0x01}))
	require.NoError(t, err)
	assert.Equal(t, []byte{0xfb, 0xff, 0x01}, out)
	assert.Equal(t, "-_8B", EncodeBase64URL([]byte{0xfb, 0xff, 0x01}))
}
