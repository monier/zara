// Package simulator is a development-only OpenID Connect provider: discovery, keys, an
// authorisation page that lets a developer or a test pick the identity that signs in, and a token
// endpoint with PKCE. It is never deployed; Zara reaches it through configuration only (a provider
// whose issuer is this simulator), so the same code runs against a real provider in production.
package simulator

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Config is the simulator's configuration, read from the environment.
type Config struct {
	// Port is the HTTP listen port inside the container.
	Port int
	// Issuer is the issuer identifier and the base of the endpoints the relying party's server
	// calls (token, keys): reachable by the API, e.g. http://oidc-simulator:8080.
	Issuer string
	// BrowserURL is the base of the authorisation endpoint, the page a browser opens: e.g.
	// http://localhost:5601 on a developer machine. Defaults to Issuer.
	BrowserURL string
	// Clients maps each accepted client id to its secret; an empty secret is a public client
	// (PKCE only).
	Clients map[string]string
}

// LoadConfig reads PORT, SIMULATOR_ISSUER, SIMULATOR_BROWSER_URL and SIMULATOR_CLIENTS
// ("id:secret,public-id").
func LoadConfig(lookup func(string) (string, bool)) (Config, error) {
	get := func(key, fallback string) string {
		if value, ok := lookup(key); ok && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
		return fallback
	}
	port, err := strconv.Atoi(get("PORT", "8080"))
	if err != nil || port < 1 || port > 65535 {
		return Config{}, errors.New("PORT must be a number between 1 and 65535")
	}
	issuer := strings.TrimRight(get("SIMULATOR_ISSUER", "http://localhost:8080"), "/")
	browser := strings.TrimRight(get("SIMULATOR_BROWSER_URL", issuer), "/")
	for name, value := range map[string]string{"SIMULATOR_ISSUER": issuer, "SIMULATOR_BROWSER_URL": browser} {
		u, err := url.Parse(value)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" {
			return Config{}, fmt.Errorf("%s must be an absolute http(s) URL", name)
		}
	}
	clients := map[string]string{}
	for _, part := range strings.Split(get("SIMULATOR_CLIENTS", "zara-dev"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		id, secret, _ := strings.Cut(part, ":")
		if id == "" {
			return Config{}, errors.New("SIMULATOR_CLIENTS: empty client id")
		}
		clients[id] = secret
	}
	return Config{Port: port, Issuer: issuer, BrowserURL: browser, Clients: clients}, nil
}
