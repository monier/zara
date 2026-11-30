# zara

Short-lived encrypted vaults for text and files, shared through a short link and a 6-character
password. The owner signs in; the viewer needs no account, sees changes live, and can only read and
download. Everything is encrypted in the browser — the server stores and relays ciphertext only.

> **Status:** accounts and administration. A Go API serving the React app; the browser
> cryptography; registration (the first account becomes the administrator, later ones wait for
> approval unless automatic approval is on), sign-in with server sessions and database-backed rate
> limits — the password never reaches the server; the Users and Settings pages for SuperAdmins
> (temporary passwords are generated in the administrator's browser); the owner's vaults — one
> click creates a vault with its short link and password, rich-text blocks encrypted in the
> browser and saved as you type, expiry up to 7 days after creation, live updates between the
> owner's tabs and devices through server-sent events fanned out by PostgreSQL `LISTEN/NOTIFY`;
> sharing — a viewer with no account opens `/v#xxxx-xxxx` (or types the ID), enters the password
> and reads the vault live; failed attempts are limited per viewer (3 per 24 h, 30 s apart), the
> owner is warned above 10, the password rotates automatically after 20 and manually in one click;
> files up to 2 GiB — encrypted in the browser in 4 MiB chunks, uploaded three at a time and
> resumable after a reload, a browser restart or an API restart, visible to the viewer live and
> downloadable as soon as they are complete, every chunk verified on the way down; retention —
> each vault is deleted the moment it expires by its own job, re-planned whenever its expiry
> changes, with an hourly sweep as a safety net (rows, chunks, and open pages told at once), accounts not
> signed in for 90 days (never a SuperAdmin) daily, with a Jobs page for SuperAdmins (schedule,
> pause, Run now, run history); single sign-on — OpenID Connect providers managed in Settings, one
> button each on the sign-in screen (authorisation code with PKCE, state and nonce kept in
> PostgreSQL, the ID token verified), the account identified by provider and subject, and a separate
> encryption passphrase that never leaves the browser (the identity provider cannot hold the keys).

---

## Repository Layout

| Path | Description |
|---|---|
| `apps/api/` | Go backend — the HTTP API under `/api/v1`, and the host of the built web app |
| `apps/web/` | React + TypeScript + Vite + Tailwind single-page app |
| `apps/oidc-simulator/` | **Development and e2e only, never deployed** — a stand-in OpenID Connect provider for single sign-on |
| `e2e/` | Containerised Playwright suite (`make e2e-run`) |
| `tools/` | Adminer and the Allure dashboard (ai-assist tool snapshots, dev stack only) |
| `docs/` | Architecture and database diagrams |
| `infra/local/` | Local Compose stacks (dev and ephemeral e2e) |
| `plans/` | AI-generated plans (git-ignored) |
| `temp/` | Skill input files (git-ignored) |
| `.agents/` | AI framework — skills, context, and adapters |

---

## Prerequisites

`git`, GNU `make`, Podman (or Docker) with Compose, Go 1.26, Node.js with npm. PostgreSQL runs in
Compose; nothing else is installed on the machine.

---

## Quick start

```bash
make init-env   # creates .env from .env.example and generates APP_SECRET
make install
make start      # builds the web app, stages it into the API image, starts the stack
```

Then open http://localhost:5600. `make shutdown` stops the stack.

| URL | What |
|---|---|
| http://localhost:5600 | Zara (the API serves the web app; the API itself is under `/api/v1`) |
| http://localhost:5601 | OIDC simulator (dev only): add it in Settings → Single sign-on with issuer `http://oidc-simulator:8080`, client id `zara-dev`, secret `dev-simulator-client-secret` |
| http://localhost:2600 | Adminer (database UI, auto-login) |
| http://localhost:2601 | Allure dashboard (latest e2e run and trend) |

For frontend work with hot reload: keep the stack running and run `npm run dev` in `apps/web`
(http://localhost:3600, `/api` proxied to 5600).

---

## Configuration

All configuration comes from the environment (`.env`, synced from `.env.example` by
`make init-env`). The API **refuses to start without `APP_SECRET`** and never generates secrets at
boot, so any number of instances share the same configuration. Single sign-on needs `PUBLIC_URL`
(the instance's own origin, e.g. `https://zara.example`), from which the redirect URI
`<PUBLIC_URL>/api/v1/auth/oidc/callback` is built; identity providers must use https. See
`apps/api/AGENTS.md` for every variable.

---

## Available Make targets

| Target | Description |
|---|---|
| `init-env` | Create or sync `.env` from `.env.example`; generate empty local secrets |
| `install` | Install all dependencies |
| `build` | Build all apps, tools, and the e2e app |
| `start` | Stage the web app, pull registry images, (re)build and (re)create app containers, then print the app URLs |
| `update` | Same as `start` (shared recipe) |
| `shutdown` | Stop the stack |
| `prune` | Remove the stack's containers, locally built images and networks (volumes kept) |
| `teardown` | Remove everything the stack created, volumes included |
| `urls` | Print where the running apps are reachable (read from `.env`) |
| `test` | Run all unit tests |
| `lint` | Lint all apps (`go vet`/`gofmt`, ESLint, Prettier) |
| `format` | Format all sources |
| `check` | Full quality gate (clean → install → format → lint → build → test) |
| `db-migrate` | Create the schema if absent and run pending migrations |
| `db-reset` | Reset the schema to match committed migrations |
| `e2e-run` | Build and run the containerised e2e suite in an ephemeral instance; artefacts land in a timestamped run folder under `E2E_ARTIFACTS_TARGET`, then the whole instance (containers, images, volumes, network) is disposed of |
| `e2e-clean` | Reset e2e execution results (run folders, saved auth, `allure-results`), keeping the git-ignored `e2e/artifacts/` folder and the bind-mounted Allure directories |

---

## Contributing

- Read `AGENTS.md` first.
- Keep `docs/database.md` and `docs/architecture.md` up to date with any model or app changes.
- Run `make check` and `make e2e-run` before pushing.
