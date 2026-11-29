package httpx

import (
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClientAddress_UsesThePeerWhenNoProxyIsTrusted(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.10:5555"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")

	got := NewClientAddressResolver("", nil).Resolve(r)

	assert.Equal(t, "192.0.2.10", got.String())
}

func TestClientAddress_ReadsTheHeaderOfATrustedProxy(t *testing.T) {
	resolver := NewClientAddressResolver("X-Forwarded-For", []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.1.2.3:5555"
	r.Header.Set("X-Forwarded-For", "198.51.100.1, 203.0.113.9")

	assert.Equal(t, "203.0.113.9", resolver.Resolve(r).String())
}

func TestClientAddress_IgnoresTheHeaderOfAnUntrustedPeer(t *testing.T) {
	resolver := NewClientAddressResolver("X-Forwarded-For", []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "192.0.2.10:5555"
	r.Header.Set("X-Forwarded-For", "203.0.113.9")

	assert.Equal(t, "192.0.2.10", resolver.Resolve(r).String())
}

func TestClientAddress_FallsBackToThePeerOnAGarbledHeader(t *testing.T) {
	resolver := NewClientAddressResolver("X-Forwarded-For", []netip.Prefix{netip.MustParsePrefix("::/0"), netip.MustParsePrefix("0.0.0.0/0")})
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[::ffff:10.1.2.3]:5555"
	r.Header.Set("X-Forwarded-For", "not-an-address")

	assert.Equal(t, "10.1.2.3", resolver.Resolve(r).String())
}
