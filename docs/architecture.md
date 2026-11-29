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
- Planned (later drafts): ciphertext-only vault storage in PostgreSQL and a shared blob volume
  (`BLOB_DIR`); server-sent events fanned out through PostgreSQL `LISTEN/NOTIFY`; River periodic
  retention jobs; an `oidc-simulator` app (port 5601) for single sign-on in development and e2e.
