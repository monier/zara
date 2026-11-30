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
changePassword, setPassphrase, unlock}`); it revalidates the account with `GET /auth/me` on start, so permissions are
  never a stale snapshot. The account key lives only in the key store (`ACCOUNT_KEY_ID`), put at
  sign-in or registration and cleared at sign-out or when a session call answers `401`
  (`setSessionEndedHandler`). A valid session without the key here signs a password account out
  ("sign in again to unlock"); a single sign-on account (`authMethod: "oidc"`) stays signed in with
  `locked: true` and the guard sends it to `/unlock` (`pages/PassphrasePage.tsx`): it sets its
  encryption passphrase once (`setPassphrase` — `newAccountKeys`, `PUT /auth/keys` without
  `currentAuthKey`) or unwraps the stored account key locally (`unlockWithPassphrase`; a wrong
  passphrase throws `WrongPassphraseError`, nothing is sent). Never store a password, a passphrase,
  a KEK or an auth key anywhere.
- Single sign-on: the sign-in screen shows one "Continue with …" button per `config.ssoProviders`
  entry; it is a full navigation to `ssoStartPath(id)` (`/api/v1/auth/oidc/{id}/start`), never a
  fetch. The callback comes back to `/` or to `/signin?sso=failed|limited` (shown once, then removed
  from the address). Settings → `components/SsoProvidersCard.tsx` (its own form, outside the
  settings form): providers with their switch, Edit, Remove (confirmation), the add/edit form (the
  client secret is write-only: empty on edit keeps it) and the redirect URI to copy.
- Routing is path-based on the History API (`services/navigation.ts`, `hooks/usePath.ts`); the
  guard `allowedPath` in `App.tsx` decides where each auth state may be. Gate UI on
  `hasPermission(account, code)` (`services/permissions.ts`), never on a role name.
- All `fetch` goes through `services/api/client.ts` (adds `X-Zara-Csrf: 1` on writes); the one
  exception is the live streams, an `EventSource` in `hooks/useEventStream.ts`.
- Vaults: the flows live in `services/vaults.ts` (create with the full share material, open with
  the account key, seal/open text blocks — AAD = canonical vault ID ‖ item id ‖ rev). The rich
  text editor is Tiptap (StarterKit with underline and link; `@tiptap/extensions` for the
  placeholder), only in the lazily loaded `pages/VaultPage.tsx` chunk, with `injectCSS: false`
  (the CSP forbids inline styles; editor styles are in `index.css`). Content is always a Tiptap
  JSON document, never HTML; links are limited to `http`, `https` and `mailto`. Saves go through
  `services/textSaver.ts` (400 ms debounce, flush on hide/close, revision conflicts re-based).
  Live events are applied in seq order; a gap or a differing `hello` reloads the vault.
- Viewer: `pages/ViewerPage.tsx` is its own lazy chunk (no toolbar, no upload code, no
  administration); text renders through `components/ReadOnlyText.tsx` (read-only Tiptap on the
  shared schema of `components/richText.ts`). The flows live in `services/viewer.ts`: the vault ID
  from the fragment (or typed, exactly as shared, then written back to the fragment with
  `history.replaceState`) is resolved to the tag and the link secret; only the tag and the verifier
  are sent; the unwrapped vault key is kept non-extractable in the key store under
  `vaultKeyId(tag)` and forgotten when the server refuses the session. The gate re-reads `hello`
  before each attempt and counts down from the server's relative seconds. `share.rotated` and a
  refused session send the viewer back to the gate; `vault.gone` to the unavailable screen.
- Owner sharing: `rotateSharePassword` in `services/vaults.ts` (new password and share material
  for the same vault key, link secret cached in memory per page life); the vault page rotates by
  itself when `rotationPending` is set (on load or on `rotation.required`), the vault list does the
  same for every pending vault when the owner opens the app. Streams go through
  `hooks/useEventStream.ts` (`useVaultStream` for the owner).
- Files: `services/fileUpload.ts` (owner only: `startFile` seals the manifest — with the file's
  `modified` time — and creates the item; `sendFile` runs `runUpload`, three chunks in flight,
  retries with backoff, sealing in the Web Worker `services/uploadWorker.ts`). Resume:
  `matchesUnfinished` (name, size, modification time) only selects a candidate; `resumeOrRestart`
  must prove the file is the same before reusing FK (`provenSameFile`): by the whole-file SHA-256
  that `startFile` seals in the manifest (`sha256`, computed by `sha256OfBlob` — hash-wasm's
  streaming SHA-256 over 4 MiB slices, one extra read pass), or, for a manifest sealed before the
  digest existed, by `verifySameFile` (re-seal the first, the last and random received chunks — up
  to 4 — and compare byte for byte; no recorded chunk = no proof). Any mismatch deletes that upload
  and starts afresh with a new FK. Never seal chunks under an existing FK from a file that was not verified. Downloads in
  `services/fileDownload.ts` (picker → origin-private temporary file → memory below 256 MiB →
  `DownloadUnsupported`; every chunk verified, nothing left behind on failure or cancel — the private temp file is created with the first verified chunk, and is removed through
  `removePrivateEntry`, which retries while the browser still holds an aborted file; saved
  blobs are `application/octet-stream`). UI: `components/FilesBlock.tsx` (owner, VaultPage chunk
  only), `components/SharedFiles.tsx` (viewer), `components/FileDownloadButton.tsx` (both). The
  viewer chunk must never import `fileUpload.ts`. Binary requests go through `apiPutBytes` /
  `apiGetBytes` in `services/api/client.ts`. `file.progress` events carry counters and never move
  the client's seq.
- Jobs (administration, Global-ReadWrite): `pages/JobsPage.tsx` (two job cards with the pause
  switch and Run now, then the run history; polls every 1.5 s while a run is active, else 10 s) and
  `pages/JobRunPage.tsx` (`/jobs/runs/{id}`); calls in `services/api/admin.ts`, formatting in
  `utils/jobs.ts`, the status pill in `components/StatusPill.tsx`. The Settings page's Retention
  card edits `vault.defaultLifetimeHours`, `vault.maxLifetimeHours`, `accounts.retentionDays`.
- Crypto unit tests run in the Vitest `node` environment (`// @vitest-environment node`): WebCrypto
  and `Blob` come from Node, IndexedDB from `fake-indexeddb`.

## Context

- `.agents/context/stacks/react.md`
- `.agents/context/standards/security.md`
