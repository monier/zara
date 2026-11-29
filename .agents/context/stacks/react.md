# Context: Stack — React (apps/web)

The runner's `stacks/react.md` applies, minus the deviations in the root `AGENTS.md` (D-1 no
tokoui, D-6 no i18next). Repository specifics:

| Concern | Choice |
|---|---|
| Toolchain | React 19, TypeScript 6 (strict), Vite 8, Tailwind CSS 4 (`@tailwindcss/vite`) |
| Architecture | Layered: `src/pages`, `src/components`, `src/hooks`, `src/services`, `src/utils` as they become needed |
| Strings | English only, all in `src/strings.ts`; components never hard-code user-facing text |
| Styling | Tailwind utilities, system font stack, light and dark from `prefers-color-scheme`, `prefers-reduced-motion` honoured |
| Crypto | `src/services/crypto/` — pure functions, no React import; WebCrypto plus `hash-wasm` (Argon2id) loaded on demand |
| Lint | ESLint flat config with `typescript-eslint` strict and `react-hooks/exhaustive-deps` as an error; Prettier |
| Tests | Vitest + React Testing Library (jsdom); crypto tests in the `node` environment with `fake-indexeddb` and the fixed vectors of `src/services/crypto/vectors.ts` |
| Build | `dist/` with hashed asset names, no inline asset; staged into `apps/api/web-dist` by the root Makefile |

`index.html` stays as it is: `charset`, `viewport`, the neutral favicon link and
`<title>Zara</title>` — nothing else in `<head>` (root rule 4).
