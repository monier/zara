# AGENTS.md — oidc-simulator

The root `AGENTS.md` applies in full. This file adds only what is specific to this app.

## Role

- **Simulator app — development and e2e only, never deployed** (runner
  `standards/target-repo-structure.md` → simulator apps). It stands in for an OpenID Connect
  identity provider so single sign-on runs with no vendor account in development or CI.
- Zara reaches it through configuration only: a provider added in Settings whose issuer is the
  simulator's (`http://oidc-simulator:8080`). The same API code runs against a real provider.
- Only the infra/local Compose files build or run it. No API Dockerfile, image or production path
  may reference it — the root `make lint` (`_guard-simulator`) fails if one does.
- Architecture: one Go package (`internal/simulator`) behind `cmd/oidc-simulator`; standard library
  only (no dependency to vet); entry layer = HTTP handlers.

## Behaviour

- Speaks the subset Zara uses: discovery, JWKS (RS256), authorisation code with PKCE (S256 only),
  `state` echoed, `nonce` in the ID token, client authentication by HTTP basic, form secret, or none
  for a public client. Claims: `iss`, `sub`, `aud`, `iat`, `exp`, `nonce`, `email`, `email_verified`.
- The authorisation page is its control panel: preset placeholder identities
  (`sso.user@example.test`, `sso.other@example.test`), or any subject and email typed in, and a
  "Token" behaviour that breaks the ID token on purpose — `wrong-nonce`, `wrong-audience`,
  `other-issuer`, `expired`, `bad-signature` (signed by a key it does not publish) — for the
  relying party's negative tests. Cancel answers `error=access_denied`.
- Its pages keep neutral metadata: `<title>OIDC simulator</title>`, `charset`, `viewport`, no
  styling, no script.
- State lives in the process (the signing key, created at start, and authorisation codes, single
  use, 2 minutes): acceptable for a single dev-only process; Zara fetches the keys on every sign-in.

## Configuration

| Variable | Default | Meaning |
|---|---|---|
| `PORT` | `8080` | Listen port inside the container |
| `SIMULATOR_ISSUER` | `http://localhost:8080` | Issuer, and base of the token and JWKS endpoints the API calls |
| `SIMULATOR_BROWSER_URL` | the issuer | Base of the authorisation page the browser opens (`http://localhost:5601` in the dev stack) |
| `SIMULATOR_CLIENTS` | `zara-dev` | Accepted clients: `id:secret` (confidential) or `id` (public), comma-separated — placeholders, never real secrets |

## Context

- `.agents/context/stacks/go.md`
