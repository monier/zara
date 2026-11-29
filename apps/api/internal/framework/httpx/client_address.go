package httpx

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientAddressResolver finds the address a request came from. Behind a trusted reverse proxy it
// reads the proxy's header (the right-most valid entry of a list, the one the proxy itself added);
// from any other peer it uses the connection's address, so a client cannot choose its own.
type ClientAddressResolver struct {
	header  string
	trusted []netip.Prefix
}

// NewClientAddressResolver returns a resolver. An empty header trusts no proxy.
func NewClientAddressResolver(header string, trusted []netip.Prefix) *ClientAddressResolver {
	return &ClientAddressResolver{header: header, trusted: trusted}
}

// Resolve returns the client address, or the zero Addr when none can be read.
func (c *ClientAddressResolver) Resolve(r *http.Request) netip.Addr {
	peer := peerAddress(r.RemoteAddr)
	if c.header == "" || !peer.IsValid() || !c.isTrusted(peer) {
		return peer
	}
	values := r.Header.Values(c.header)
	for i := len(values) - 1; i >= 0; i-- {
		entries := strings.Split(values[i], ",")
		for j := len(entries) - 1; j >= 0; j-- {
			if addr, err := netip.ParseAddr(strings.TrimSpace(entries[j])); err == nil {
				return addr.Unmap()
			}
		}
	}
	return peer
}

func (c *ClientAddressResolver) isTrusted(addr netip.Addr) bool {
	for _, prefix := range c.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func peerAddress(remote string) netip.Addr {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}
	}
	return addr.Unmap()
}
