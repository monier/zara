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
- All cryptography will live in `src/services/crypto/` as pure functions with no React import.

## Context

- `.agents/context/stacks/react.md`
- `.agents/context/standards/security.md`
