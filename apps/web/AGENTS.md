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
- Auth: `hooks/useAuth.tsx` is the one auth context (`{state, register, signIn, signOut,
changePassword}`); it revalidates the account with `GET /auth/me` on start, so permissions are
  never a stale snapshot. The account key lives only in the key store (`ACCOUNT_KEY_ID`), put at
  sign-in or registration and cleared at sign-out or when a session call answers `401`
  (`setSessionEndedHandler`). A valid session without the key here signs out ("sign in again to
  unlock"). Never store a password, a KEK or an auth key anywhere.
- Routing is path-based on the History API (`services/navigation.ts`, `hooks/usePath.ts`); the
  guard `allowedPath` in `App.tsx` decides where each auth state may be. Gate UI on
  `hasPermission(account, code)` (`services/permissions.ts`), never on a role name.
- All `fetch` goes through `services/api/client.ts` (adds `X-Zara-Csrf: 1` on writes); the one
  exception is the owner stream, an `EventSource` in `hooks/useVaultStream.ts`.
- Vaults: the flows live in `services/vaults.ts` (create with the full share material, open with
  the account key, seal/open text blocks — AAD = canonical vault ID ‖ item id ‖ rev). The rich
  text editor is Tiptap (StarterKit with underline and link; `@tiptap/extensions` for the
  placeholder), only in the lazily loaded `pages/VaultPage.tsx` chunk, with `injectCSS: false`
  (the CSP forbids inline styles; editor styles are in `index.css`). Content is always a Tiptap
  JSON document, never HTML; links are limited to `http`, `https` and `mailto`. Saves go through
  `services/textSaver.ts` (400 ms debounce, flush on hide/close, revision conflicts re-based).
  Live events are applied in seq order; a gap or a differing `hello` reloads the vault.
- Crypto unit tests run in the Vitest `node` environment (`// @vitest-environment node`): WebCrypto
  and `Blob` come from Node, IndexedDB from `fake-indexeddb`.

## Context

- `.agents/context/stacks/react.md`
- `.agents/context/standards/security.md`
