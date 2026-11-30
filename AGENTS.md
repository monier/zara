# AGENTS.md

This file is the single source of truth for this repository.
All AI tools, agents, and contributors must read and follow these rules.
No other file may restate, reinterpret, or extend what is written here.

---

## Repository purpose

`zara` lets a signed-in user put text and files in a short-lived vault and share it through a short
link plus a 6-character password. A viewer needs no account, sees changes live, and can only read
and download. Everything is encrypted in the browser; the server stores and relays ciphertext only.
What the product does, and where its full specification lives, is in
`.agents/context/domain/product.md`.

This repository is driven by the ai-assist skills runner (`CLAUDE.local.md`, local only). The
runner's standards apply except where this file records a deviation.

---

## Structure

```
apps/
  api/             Go backend — HTTP API under /api/v1, SSE, retention jobs; serves the built web app
  web/             React SPA — owner app (/), viewer app (/v), administration, all cryptography
  oidc-simulator/  dev-only OpenID Connect provider for local sign-on and e2e, never deployed
e2e/               containerised Playwright suite
tools/             adminer/, allure/ — ai-assist tool snapshots (dev stack only)
infra/local/       docker-compose.yaml (dev), docker-compose.e2e.yaml (ephemeral e2e), e2e-proxy/ (Caddy,
                   e2e only), e2e-control.sh (host-side restarts for e2e), generate-secrets.sh
docs/              architecture.md, database.md
```

---

## Rules

1. **Mono-tenant.** One deployment, one tenant. No tenant model, tenant switcher or tenant column.
2. **Zero knowledge.** Plaintext, vault keys, account passwords and passphrases, the share password
   and the vault ID never reach the server, its logs or its database. The server sees ciphertext,
   sizes, timestamps and counters only. A SuperAdmin cannot read anyone's vault.
3. **Stateless.** Nothing that matters lives only in a process or a tab. Sessions, counters, rate
   limits, settings, jobs and live-update sequence numbers live in PostgreSQL; file ciphertext lives
   in a volume shared by every instance. Configuration comes from the environment only, and server
   secrets are never generated at boot: the API refuses to start without `APP_SECRET`. Any instance
   must be able to serve any request, across restarts, redeploys and several instances.
4. **Neutral site metadata.** The only metadata is `<title>Zara</title>` plus the technical
   `charset` and `viewport` tags. No description, keywords, Open Graph, Twitter, `application-name`,
   web-manifest description or structured data; nothing user-facing hints at what the product is for.
   The favicon is a neutral letter mark. This README and the AI context may describe the product to
   developers; user-facing surfaces (pages, response headers, metadata) may not.
5. **Light UI.** React + Tailwind + a few direct dependencies. No component library.
6. **One origin, one container.** The API serves the built web app (Option B). Routes: `/` (owner app
   and administration), `/v` (viewer app), `/api/*` (the API — never shadowed by the web app).
7. **No third-party request from the browser** — no fonts, analytics, CDNs or error reporters — and
   the security headers of `.agents/context/standards/security.md` on every response.
8. **No personal data** in code, fixtures, tests, docs or commits: placeholders only
   (`jane.doe@example.com`, `admin@example.test`).
9. **Ports use repository digit `Y = 6`** (7 is taken by todika; 5, 6 and 8 were free on
   2026-11-29). Scheme per the runner's `standards/port-conventions.md`:

   | Port | Service | Status |
   |---|---|---|
   | `5600` | `api` — the API and the web app it serves (`API_HOST_PORT`) | in use |
   | `5601` | `oidc-simulator` — dev only (`OIDC_SIMULATOR_HOST_PORT`) | in use |
   | `3600` | Vite dev server of `apps/web` (host-run, proxies `/api` to 5600) | in use |
   | `2600` | Adminer (`ADMINER_HOST_PORT`, `tools` profile) | in use |
   | `2601` | Allure dashboard (`ALLURE_HOST_PORT`, `tools` profile) | in use |
   | `5432` | PostgreSQL — **internal to Compose, not published on the host** | in use |

10. **Container engine:** every recipe goes through `$(DOCKER)` (Podman first, Docker otherwise).

---

## Deviations from the runner's standards

Decided with the developer; later skills and the `align-structure` sweep treat them as decided,
not as gaps.

| # | Standard | Deviation | Reason |
|---|---|---|---|
| D-1 | `stacks/tokoui.md` (component mandate) | Not used; Tailwind and app-local components, including the administration pages and the job view | Explicit developer instruction |
| D-2 | `standards/app-baseline.md` | Reduced to a header with four links. No account area, notification centre, theme picker, tenant pages, session monitor or audit pages. Administration = Users, Settings, Jobs | "As light as possible" |
| D-3 | `standards/iam-model.md` | Kept: permission naming and hierarchy (`Global-ReadWrite` supersedes everything), seeded roles, registration queue, server sessions, OIDC. Dropped: tenants and tenant-scoped roles, MFA, the setup wizard (the first account becomes SuperAdmin instead), billing country, audit pages. Changed: the password never reaches the server | Mono-tenant; zero knowledge |
| D-4 | `standards/subscription.md`, `standards/data-export.md` | Not applicable — no plans; vault content lives at most 7 days and is unreadable by the server | Out of scope |
| D-5 | `standards/jobs.md` permission codes | Jobs are managed by `Global-ReadWrite` only; no `<Operation>Job-*` codes are seeded | Two roles only |
| D-6 | `stacks/react.md` (i18next) | English only, no i18next; every user-facing string lives in `apps/web/src/strings.ts` | Bundle size; revisit when a second language is wanted |

Further, smaller choices (the `/api` path prefix, the schema-qualified goose table, library-owned
tables without audit columns) are recorded where they apply: `apps/api/AGENTS.md` and
`docs/database.md`.

---

## DO NOT

- Do not add metadata, response headers or copy that describes what the product is for (rule 4).
- Do not hold state that matters in process memory: no in-process cache of truth, limiter, session
  map or generated-at-boot secret (rule 3).
- Do not send, log or store plaintext, keys, passwords, vault IDs, tags, verifiers or URL fragments.
- Do not load anything from another origin in the browser, or add inline script or style.
- Do not add a tenant concept, a component library, or i18next without a recorded decision.
- Do not commit `.env`, secrets, or the contents of `plans/` and `temp/`.
- Do not skip, disable or weaken a test to make `make check` or `make e2e-run` pass.

---

## Definition of done

A change is done when:

1. `make check` passes (clean, install, format, lint, build, test).
2. `make e2e-run` passes, with the change covered by e2e scenarios
   (`.agents/context/stacks/e2e.md`), and no assertion was weakened to get there.
3. `docs/architecture.md` and `docs/database.md` reflect the change.
4. The `VERSION` of every changed app is incremented (minor by default).
5. The AI context and READMEs are realigned in the same commit.

---

## Context

| File | Contents |
|---|---|
| `.agents/context/domain/product.md` | What Zara does, its users and roles, and where the full specification lives |
| `.agents/context/standards/security.md` | Security headers, browser and logging rules, scanning, what the server may see |
| `.agents/context/standards/git-workflow.md` | Branches, commits and pushes in this repository |
| `.agents/context/stacks/go.md` | Go specifics of `apps/api` (versions, layout, migrations, jobs) |
| `.agents/context/stacks/react.md` | React specifics of `apps/web` (Tailwind, no tokoui, no i18next, strings) |
| `.agents/context/stacks/e2e.md` | e2e specifics: slices, numbering, the Scenarios behaviour, the offline stack |

Per-app rules: `apps/api/AGENTS.md`, `apps/web/AGENTS.md`, `apps/oidc-simulator/AGENTS.md`.

---

## Scoping

- This file applies to the entire repository.
- The closest `AGENTS.md` to the code takes precedence for what it adds.
