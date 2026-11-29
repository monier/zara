# Architecture Overview

<!-- Update this file when an app is added, removed, renamed, or when app interactions change. -->

## Chosen architecture per app

| App | Architecture | CQRS | Entry layer |
|---|---|---|---|
| api | Layered | without | controllers |
| web | Layered | n/a | n/a |

## Apps and interactions

```mermaid
graph TD
    Browser["Browser — web app (React SPA)<br/>owner app /, viewer app /v<br/>all encryption happens here"]
    API["api (Go)<br/>/api/v1/* + serves the built web app<br/>port 5600"]
    DB[("PostgreSQL<br/>schema zara<br/>goose + River tables")]
    Adminer["Adminer :2600<br/>(dev tool)"]
    Allure["Allure dashboard :2601<br/>(dev tool)"]
    E2E["e2e runner (Playwright)<br/>ephemeral zara-e2e project"]

    Browser -- "same origin: HTML, assets, JSON" --> API
    API -- "pgx pool, search_path=zara" --> DB
    Adminer --> DB
    E2E -- "localhost:5600 → api:8080" --> API
    E2E -. "assertions only (zara_e2e)" .-> DB
    E2E -. "allure-results (bind mount)" .-> Allure
```

## Data flow

- One origin. The browser loads the web app from the API (`/`, `/v`, hashed `assets/*`) and calls
  the API under `/api/v1`. The API never answers `/api/*` with the web app.
- The API applies its migrations at start (goose, then River), in the background with retries;
  `/api/v1/ready` answers `503` until they are done and PostgreSQL answers.
- Every response carries the security headers of `.agents/context/standards/security.md`.
- Browser cryptography lives in `apps/web/src/services/crypto/` (pure functions, no React):
  Argon2id (`hash-wasm`, loaded on demand as its own chunk) for the passphrase and the vault ID;
  WebCrypto AES-256-GCM, HKDF-SHA-256 and HMAC-SHA-256 for everything else; non-extractable keys
  kept across reloads in the IndexedDB database `zara-keys`. The layouts (labels, nonces, AAD,
  wrapped-key format) are documented at the top of each file there. Nothing it produces reaches
  the server except ciphertext, the auth key, the tag, the verifier and public salts.
- Accounts: the browser derives `MK`, the auth key and `KEK` from the password (Argon2id + HKDF),
  creates or unwraps the account key, and keeps it as a non-extractable key in IndexedDB until
  sign-out or until the server answers `401` to a session call. The API receives the auth key and
  stores only its own Argon2id of it, plus the KDF salt, parameters and the wrapped account key.
- Sessions are rows in PostgreSQL (`sessions`), carried by the `zara_session` cookie (`HttpOnly`,
  `Secure`, `SameSite=Lax`, `Path=/api`, 7 days sliding). Every write needs the `X-Zara-Csrf: 1`
  header. One middleware resolves the session, computes the effective permissions with the single
  `ListEffectivePermissions` query, and guards routes (`Global-ReadWrite` passes every check).
- Administration (`/api/v1/admin/*`, `Global-ReadWrite` at the route, anti-forgery header on
  writes): users (list, create, change email/role/status, approve, delete or reject, reset
  password) and settings. Creating an account or resetting a password happens in the
  administrator's browser: it generates a 16-character temporary password, derives the account's
  key material exactly as a registration would, sends only that material, and shows the password
  once. No administration answer carries key material. Settings live in the `settings` table and
  are read through one typed accessor on every request (automatic approval drives registration
  directly; the limits are enforced by the vault routes as they arrive). The header shows Users
  (with the pending count) and Settings only to `Global-ReadWrite`.
- Rate limits (register 5/hour, failed sign-ins 10/15 min, prelogin 30/10 min, per client address)
  are counted in `rate_events`. The client address is the connection peer, or the right-most entry
  of `TRUSTED_PROXY_HEADER` when the peer is inside `TRUSTED_PROXY_CIDRS`.
- The e2e project runs two extra API instances: `api-peer` (same database, proves nothing is held
  in process memory — settings included) and `api-race` (its own empty schema, for the
  first-account race). Scenarios that change instance-wide state (automatic approval, limits, the
  last SuperAdmin) run last and alone, in the Playwright project `instance-wide`.
- Planned (later drafts): ciphertext-only vault storage in PostgreSQL and a shared blob volume
  (`BLOB_DIR`); server-sent events fanned out through PostgreSQL `LISTEN/NOTIFY`; River periodic
  retention jobs; an `oidc-simulator` app (port 5601) for single sign-on in development and e2e.
