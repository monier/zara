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
- Client IP addresses are stored only as a keyed hash (HMAC under `APP_SECRET`) and never logged.
  The address is the connection peer unless the peer is a trusted proxy (`TRUSTED_PROXY_HEADER`,
  `TRUSTED_PROXY_CIDRS`).
- Rate limits are counted in the database: register 5 per address per hour, failed sign-ins and key
  changes 10 per 15 minutes, prelogin 30 per 10 minutes (hello and unlock come with sharing).
- An account flagged "must change password" is refused by the server (`403
  PASSWORD_CHANGE_REQUIRED`) everywhere except `GET /auth/me`, `PUT /auth/keys` and `POST
  /auth/logout` — not only by the web app's route guard.
- Vaults: the server receives the tag (never the vault ID), the SHA-256 it stores of the share
  verifier, wrapped keys and ciphertext. Owner routes answer another person's vault — a
  SuperAdmin's request included — and an expired one with `404`. Live events carry ids and seq
  only.
- Sharing: the server receives the tag and the verifier only; the request log shows viewer routes
  as `/api/v1/share/{tag}/…`. Password attempts follow plan section 6.2 under the vault's row lock
  (failed attempts only; 3 per viewer per rolling 24 h; 30 s between; refused attempts are neither
  compared nor counted; wrong password, wrong epoch and malformed verifier are one `401`, compared
  in constant time; 20 on one password pause the vault until the owner's browser rotates it).
  Unknown, expired and deleted tags answer the same `404`. Viewer cookies: `zara_viewer` (signed
  identifier, `Path=/api/v1/share`, 400 days) and `zara_share` (session token, only its keyed hash
  is stored, `Path=/api/v1/share/<tag>`, until the vault's ceiling); both `HttpOnly`, `Secure`,
  `SameSite=Lax`. Every rotation deletes the vault's viewer sessions. The e2e-only clock seam
  (`ZARA_E2E_TEST_CLOCK=enabled`) exists only in the e2e Compose file.
- Files: the server sees a file's declared size and chunk count only (name, type and file key are
  in the manifest sealed under the vault key) and stores opaque chunk ciphertext on the `BLOB_DIR`
  volume (files 0600, directories 0700, canonical UUID paths only). Chunk downloads are served only
  for complete files: to the owner, or to a viewer session of that vault. Decrypted files are saved
  as `application/octet-stream` downloads, never opened in the app's origin. The request log never
  records chunk bodies.
- Sessions: random token in the `zara_session` cookie (`HttpOnly`, `Secure`, `SameSite=Lax`,
  `Path=/api`, 7 days sliding); only its keyed hash is stored. Every write needs `X-Zara-Csrf: 1`.
- Accounts: the server stores Argon2id of the auth key, never the password; wrong password, unknown
  email and disabled account answer the same `401 INVALID_CREDENTIALS`, and an unknown email costs
  the same Argon2id time. Prelogin answers an unknown email with a stable fake salt.
- OIDC: issuer discovery over HTTPS only (`http` only with `ZARA_DEV_OIDC_HTTP=enabled`, set by the
  infra/local Compose files for the dev-only simulator), `state`, `nonce`, PKCE (S256), exact
  redirect URI (`PUBLIC_URL` + `/api/v1/auth/oidc/callback`, never from a request header), ID-token
  signature (provider's JWKS), issuer, audience and expiry checked. `state`, `nonce` and the browser
  binding are stored as keyed hashes in `oidc_states` (single use, 10 minutes, consumed by one
  `DELETE … RETURNING`, any instance); the PKCE verifier and providers' client secrets are sealed
  with AES-256-GCM under keys derived from `APP_SECRET` and never returned. The binding cookie
  `zara_sso` (`HttpOnly`, `Secure`, `SameSite=Lax`, `Path=/api/v1/auth/oidc`, 10 minutes) makes a
  callback from another browser fail (login forgery). After the callback the browser goes to `/` or
  `/signin?sso=…` — never to a URL from the request. The identity is `(provider, subject)`; the
  email never links accounts. An SSO account's encryption passphrase never leaves the browser.
