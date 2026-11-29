# web

The Zara single-page app: React 19, TypeScript (strict), Vite and Tailwind CSS. Today it is an empty
shell that renders the product name; the owner app, the viewer app (`/v`) and the administration
pages arrive with later work.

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
  App.tsx         root component
  pages/          one file per screen
  strings.ts      every user-facing string (English only)
  index.css       Tailwind entry; system fonts only
  test/setup.ts   test setup
```
