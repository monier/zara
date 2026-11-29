# Context: Stack — e2e

The runner's `stacks/e2e.md` applies in full; this file adds the repository's specifics.

- **Base URL.** The runner reaches the app at `http://localhost:5600` inside the e2e container:
  `scripts/forward.mjs` forwards it to `api:8080`, so the browser runs in a secure context
  (WebCrypto) exactly as on a developer machine.
- **Offline stack.** The e2e Compose network is `internal: true`: nothing can leave it, which is
  also what proves the page makes no request to another origin.
- **Fresh database.** `zara_e2e` on an anonymous volume; the API migrates it at start and the
  runner waits for `GET /api/v1/ready`.
- **Projects.** `api` runs `*.api.spec.ts`; `chromium` runs `*.ui.spec.ts`.
- **Grouping.** Each draft's scenarios sit under Allure epic `Scenarios`, feature = the draft's
  slice (`Foundation`, `Accounts`, `Administration`, `Vaults`, `Sharing`, `Files`, `Retention`,
  `Single sign-on`, `Resilience`), in `tests/<slice>/`. Numbering is continuous across the slice's
  spec files (`Foundation`: 01–04 `@ui`, 05–08 `@api`). The artifact-storage contract sits under
  `Operations` › `Test artifacts`.
- **Fixtures.** `fixtures/test.ts`: `snap` (step screenshot into the run folder), `api` (request
  context logging every call to `logs/api/`), `expectAccessible` (axe, WCAG 2.2 AA).
- **Versions.** `@playwright/test` and the image `mcr.microsoft.com/playwright:v1.65.0-noble` move
  together; `playwright-core` is pinned by an npm override so `@axe-core/playwright` shares it.
