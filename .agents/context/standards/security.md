# Context: Security — Zara

Repository-specific security facts. The rules themselves are in the root `AGENTS.md`; the runner's
`standards/security.md` (osv-scanner, semgrep) applies in full.

## Response headers (every response)

Set by `apps/api/internal/framework/httpx/security_headers.go` and asserted by the e2e scenario
"Every answer carries the protective headers":

| Header | Value |
|---|---|
| `Content-Security-Policy` | `default-src 'self'; script-src 'self' 'wasm-unsafe-eval'; style-src 'self'; img-src 'self' blob:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'` |
| `Referrer-Policy` | `no-referrer` |
| `X-Content-Type-Options` | `nosniff` |
| `Cross-Origin-Opener-Policy` | `same-origin` |
| `Strict-Transport-Security` | `max-age=63072000; includeSubDomains` |
| `X-Robots-Tag` | `noindex` |
| `Cache-Control` | `no-store` on every `/api/*` response; `no-cache` on `index.html`; one year, immutable, on hashed `assets/*` |

No `Server` header and no header naming or describing the product.

## Browser

- Same origin only: no font, analytics, CDN or error reporter. The e2e scenario "Opening Zara loads
  nothing from another origin" runs on an e2e network with no route out.
- No inline script or style (the CSP forbids them); `'wasm-unsafe-eval'` exists only for the
  on-demand Argon2id module.
- Nothing decrypted is ever rendered as HTML or opened in the app's origin. Rich-text links:
  `http`, `https`, `mailto` only, with `rel="noopener noreferrer nofollow"`.

## Server and logs

- The request log records method, path, status, size, duration and a correlation id
  (`X-Correlation-Id`) — never the query string, a body, a fragment, a verifier, an auth key or a tag.
- Client IP addresses are stored and logged only as a keyed hash (from the rate-limit work on).
- Rate limits (prelogin, login, register, hello, unlock) are counted in the database.
- OIDC: issuer discovery over HTTPS only, `state`, `nonce`, PKCE, exact redirect URI, ID-token
  signature, issuer, audience and expiry checked.
