# web

The Zara single-page app: React 19, TypeScript (strict), Vite and Tailwind CSS. Today: sign in and
register (`/signin`, `/register`), "Waiting for approval" (`/pending`), the forced password change
(`/change-password`), the vault list (`/`) and the owner's vault page (`/vaults/<id>`, a lazily
loaded chunk with the Tiptap editor, live through the owner stream), and for `Global-ReadWrite` the
Users (`/users`) and Settings (`/settings`) pages. The viewer app (`/v`, its own lazy chunk) opens a
shared vault from the link's fragment or a typed vault ID, shows the password gate with the server's
attempt state, and the read-only vault live; the owner's vault page rotates the password in one
click (or by itself after 20 failures) and shows viewers, counters and warnings.

## Run

| Command        | What it does                                                                 |
| -------------- | ---------------------------------------------------------------------------- |
| `make install` | Install dependencies (`npm ci`)                                              |
| `make build`   | Type-check and build into `dist/`                                            |
| `make test`    | Unit tests (Vitest + React Testing Library)                                  |
| `make lint`    | ESLint (`react-hooks/exhaustive-deps` is an error) and Prettier check        |
| `make format`  | Prettier                                                                     |
| `npm run dev`  | Vite dev server on http://localhost:3600, proxying `/api` to the API on 5600 |

In the Compose stack the API serves the built app on http://localhost:5600; `make start` at the
repository root builds and stages it.

## Layout

```
src/
  main.tsx        entry — mounts <App />
  App.tsx         root component, route guard (allowedPath)
  pages/          one file per screen
  components/     app-local UI pieces (Button, TextField, AppHeader, Link, FormError, ConfirmDialog,
                  TextBlock — the Tiptap editor of one text block)
  hooks/          useAuth (auth context), usePath, useInstanceConfig, useNow, useVaultStream (SSE)
  services/
    api/          the one fetch client (envelope, X-Zara-Csrf, session-ended signal) and API calls
    account.ts    register, sign in, change password, sign out, restore session (crypto + API)
    admin.ts      create a user / reset a password with a temporary password made in this browser
    vaults.ts     create / open a vault, seal and open text blocks, rename, change expiry (crypto + API)
    textSaver.ts  the debounced encrypted save of one block (400 ms, flush on hide, revisions)
    navigation.ts History-API routing
    permissions.ts permission codes and hasPermission (mirrors the server)
    crypto/       browser cryptography (Argon2id, AES-GCM, HKDF, HMAC), key store — see index.ts
  strings.ts      every user-facing string (English only)
  utils/time.ts   countdown and date formatting
  index.css       Tailwind entry; system fonts only; editor styles (Tiptap CSS injection is off)
  test/setup.ts   test setup
  test/bytes.ts   byte helpers for tests
scripts/
  generate-crypto-vectors.mjs   regenerates src/services/crypto/vectors.ts with node:crypto
```
