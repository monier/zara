# AGENTS.md — web

The root `AGENTS.md` applies in full. This file adds only what is specific to this app.

## Role

- The single-page app: owner app and administration at `/`, viewer app at `/v`. Built by Vite and
  served by `apps/api` (Option B) — never by its own container.
- Architecture: **Layered** (`.agents/context/stacks/react.md` of the runner, flat
  `components/ pages/ services/ …`); add a folder only when it carries a distinct concern.
- UI: React + Tailwind + app-local components. **No tokoui, no component library** (deviation D-1),
  **no i18next** — every user-facing string lives in `src/strings.ts` (deviation D-6).
- `index.html` `<head>` holds only `charset`, `viewport`, `<title>Zara</title>` and asset links
  (root rule: neutral metadata). Never add a description, keywords, manifest, Open Graph or Twitter tag.
- No request to another origin, no inline script or style: the API's CSP forbids both.
- All cryptography lives in `src/services/crypto/` as pure functions with no React import; import
  it through `src/services/crypto/index.ts`. Never add a crypto dependency beyond `hash-wasm`
  (Argon2id), never write a primitive by hand, and never change a label, nonce or AAD layout
  without regenerating `vectors.ts` with `scripts/generate-crypto-vectors.mjs` (vaults already
  stored would no longer open).
- Crypto unit tests run in the Vitest `node` environment (`// @vitest-environment node`): WebCrypto
  and `Blob` come from Node, IndexedDB from `fake-indexeddb`.

## Context

- `.agents/context/stacks/react.md`
- `.agents/context/standards/security.md`
