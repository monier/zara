# oidc-simulator

**Development and e2e only — never deployed.** A stand-in OpenID Connect provider for Zara's single
sign-on: discovery, keys, an authorisation page to choose the identity (and, for tests, a token that
is wrong on purpose), and a token endpoint with PKCE. Standard library Go, port 5601 on the host.

In the dev stack (`make start`), add it in Settings → Single sign-on (OIDC):

| Field | Value |
|---|---|
| Issuer URL | `http://oidc-simulator:8080` |
| Client ID | `zara-dev` |
| Client secret | `dev-simulator-client-secret` |

The API calls it on the Compose network; the browser opens its sign-in page at
http://localhost:5601. Test identities are placeholders (`sso.user@example.test`,
`sso.other@example.test`), or type any subject and email.

Targets: `make install | build | test | format | lint | clean` (Go on the host).
