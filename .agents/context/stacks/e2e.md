# Context: Stack — e2e

The runner's `stacks/e2e.md` applies in full; this file adds the repository's specifics.

- **Base URL.** The runner reaches the app at `http://localhost:5600` inside the e2e container:
  `scripts/forward.mjs` forwards it to `api:8080`, so the browser runs in a secure context
  (WebCrypto) exactly as on a developer machine.
- **Offline stack.** The e2e Compose network is `internal: true`: nothing can leave it, which is
  also what proves the page makes no request to another origin.
- **Fresh database.** `zara_e2e` on an anonymous volume; the API migrates it at start and the
  runner waits for `GET /api/v1/ready`.
- **Projects.** `first-account` runs `tests/accounts/first-account.ui.spec.ts` alone, first, while the
  main instance is empty: it creates the administrator (`helpers/accounts.ts` → `ADMIN`). `api`
  (`*.api.spec.ts`) and `chromium` (the other `*.ui.spec.ts`) depend on it and run in parallel.
  `instance-wide` (`*.serial.spec.ts`, serial mode) runs after both, alone: any scenario that
  changes instance-wide state (settings, "only one SuperAdmin left") goes there and restores what
  it changed (`DEFAULT_SETTINGS`). That project runs with one worker, so two serial files never
  overlap. Parallel scenarios only touch accounts they create. `resilience` (`*.restart.spec.ts`,
  one worker) depends on `instance-wide` and runs last: its scenarios really restart `api` and
  `api-peer`, read the API's logs, and sum up the run's security watch.
- **Real restarts without engine access.** `make e2e-run` starts the stack with `up --wait` (the
  runner scaled to zero), then `run`s the runner, and keeps `infra/local/e2e-control.sh` running on
  the host for the run. `helpers/control.ts` (`restartInstances`, `stopInstances`,
  `startInstances`, `waitReady`, `answers`, `apiLogs`) writes a request into `<run>/control/` and
  waits for the host's answer; only `restart|stop|start` of `api`/`api-peer` and `logs` exist.
  Never mount the engine socket into a container; never call these helpers from a parallel project.
- **Security watch.** `helpers/securityWatch.ts` watches every browser context — the `page`
  fixture's (via the `context` override in `fixtures/test.ts`), `newActor`/`browserSessionCookie`'s,
  and persistent contexts (it wraps `chromium.launchPersistentContext`) — for CSP violations (a
  `securitypolicyviolation` listener reporting through a binding, plus Chromium's CSP console
  errors) and for requests to another origin (allowed: the three app origins; the OIDC simulator for
  top-level documents only). The automatic `securityWatch` fixture fails a test with a finding and
  appends a line per test to `<run>/security/tests.jsonl`. A new hand-made context must go through
  `watchContext`. `takeSecurityFindings` exists only for the scenario that provokes a violation on
  purpose (Resilience 06).
- **Instances.** `api` (main), `api-peer` (same database: "another instance / a restart"),
  `api-race` (own empty schema `<DB_SCHEMA>_race`), `api-empty` (own empty schema
  `<DB_SCHEMA>_sso`), reached as `E2E_PEER_URL` / `E2E_RACE_URL` / `E2E_EMPTY_URL` — all four from one
  image built once (`localhost/zara-e2e/api:run`); plus `oidc-simulator`, and `proxy` (Caddy,
  `infra/local/e2e-proxy/Caddyfile`): round robin over `api` and `api-peer`, passing the test's own
  `X-Forwarded-For` through, no access log. The browser reaches `api-peer` at
  `E2E_PEER_BROWSER_URL` (`localhost:5610`) and the proxy at `E2E_PROXY_BROWSER_URL`
  (`localhost:5620`), both forwarded by `scripts/forward.mjs`.
- **Client addresses.** Every test gets its own random `X-Forwarded-For` (`clientAddress` fixture,
  trusted only on the e2e network), so per-address limits never couple tests. `newApi()` makes
  another logged API client (other address or instance).
- **Administration helper.** `helpers/admin.ts`: `adminApi(browser, api)` signs `ADMIN` in through
  the real sign-in screen in a throw-away context and returns an `AdminApi` (approve, update,
  create, users, settings, raw `call`); `apiSignIn` signs an API-created account in with its auth
  key; `newActor` opens a second browser context with its own address and video. Approve, disable
  or create accounts through it (or through the Users page when that is the scenario's intent),
  never through the database.
- **Vault helper.** `helpers/vaults.ts`: `browserOwner` (registered through the screens, approved,
  real keys — vaults open in that browser), `apiOwner` / `OwnerApi` (random key material, for
  server rules and the live stream; the stream is read with Node's `fetch`, also against
  `E2E_PEER_URL`), `settleTemporaryPassword` (an account created by the SuperAdmin must replace
  its temporary password before the server serves it anything else).
- **Sharing helper.** `helpers/sharing.ts`: `ApiViewer` (a browserless viewer on its own address:
  `greet`/`hello`, `unlock`, `fail`, `read`, cookies sent explicitly), `failFromNewViewers`,
  `vaultTag` (a browser vault's tag, from the database), `shareRow` (counters), `openSse` /
  `openViewerStream`, and `setShareClockOffset` — the e2e-only clock seam (the API honours the
  `settings` row `test.clockOffsetSeconds` because the e2e Compose file sets
  `ZARA_E2E_TEST_CLOCK=enabled`). Scenarios that move the clock run in `instance-wide` and reset it
  to 0. `pages/ViewerPage.ts` is the viewer's page object.
- **Files helper.** `helpers/files.ts`: the e2e runner reads and writes the chunk bucket over the
  S3 API (`helpers/storage.ts`, `E2E_S3_*`) to assert what is stored and to alter or swap chunks in
  storage; the storage outage scenarios stop and start the `s3` service through the control loop
  (`stopStorage` / `startStorage`), so they live in `*.restart.spec.ts` files (the `resilience`
  project: last, alone);
  `FileApi` (API uploads of random ciphertext of the right lengths, chunk calls through Node's
  `fetch` so 4 MiB bodies stay out of the API log), `dropFiles` (a deterministic file built in the
  page, dropped again identically for resume), `FAKE_PICKER` / `WITHOUT_PICKER` init scripts (the
  save picker writes to the origin-private file system, or is absent so the private-file fallback
  and a real browser download run). Test files are small plus a few three-chunk files; the 2 GiB
  path is proven by Go and unit tests, not in e2e.
- **Database helper.** `helpers/db.ts` (`E2E_DATABASE_URL`): assertions on what the server stores
  (`columnsContaining`) and states no screen can set (`setAccountState`, used only for a forced
  password change that keeps the keys). Register through the UI (`pages/AuthPage.ts`) when the
  account must be opened in the browser; `apiRegistration()` (random key material) only for
  server-side behaviour.
- **Jobs helper.** `helpers/jobs.ts`: `JobsApi` (definitions, pause/resume, `runNow`, `waitRun`,
  `waitIdle`, `runToEnd`, `sweepLeftovers`, `withVaultJobPaused` — scenarios that count what a run
  removed pause the vault job's schedule so no scheduled run takes their rows, and sweep first: the
  sweep is hourly, so expired vaults other slices leave behind would otherwise be counted), time moved by stored timestamps only
  (`expireVault`, `shiftVaultBack`, `setInactiveFor`), and two River rows written as River would:
  `insertScheduledTick` (what the leader inserts at a tick, to show a paused job does nothing on
  schedule) and `insertStrandedRun` (a run left "running" by a dead instance, which the leader's
  rescuer hands to a live one within about 30 s). Per-vault expiry jobs: `expiryJobs` (a vault's
  `river_job` rows), `storedExpiry`, `waitExpiryJobDone`, and two ways to make a vault's own job
  run without waiting hours — set its expiry a few seconds ahead through the API (the real path:
  the job is re-planned at that time), or `makeExpiryDue` (the vault expired a second ago and its
  waiting job scheduled at that stored time). No production hook. `pages/JobsPage.ts`. The `api-race` instance has
  its own `S3_PREFIX` (`race/`) so its orphan sweeps never see the main schema's chunks.
- **Single sign-on helper.** `helpers/sso.ts`: the dev-only OIDC simulator is reached at
  `E2E_SIMULATOR_URL` (`http://oidc-simulator:8080`, also the provider's issuer — the e2e browser
  opens its page on the e2e network), client `zara-e2e` with `E2E_SIMULATOR_CLIENT_SECRET`, public
  client `zara-public`. `addSimulatorProvider` (unique `providerName`, so parallel tests click their
  own button; `disableProvider` at the end — a provider with accounts is never removed),
  `simulatedIdentity` (unique subject and email), `signInAtSimulator` (its page as a person uses
  it), and the browserless flow `beginNodeSignOn` (start → the simulator's form, with a token
  `behaviour`: `wrong-nonce`, `wrong-audience`, `other-issuer`, `expired`, `bad-signature`) +
  `completeNodeSignOn` (the callback on any instance, with the `zara_sso` binding cookie, optionally
  altered). `api-empty` (`E2E_EMPTY_URL`, schema `E2E_EMPTY_SCHEMA`, own `S3_PREFIX`) is an empty
  instance for "the first SSO sign-in becomes SuperAdmin": its provider row is written to the
  database (no administrator exists to add it). `pages/PassphrasePage.ts`; `AuthPage.ssoButton`;
  `SettingsPage.sso*`.
- **Grouping.** Each draft's scenarios sit under Allure epic `Scenarios`, feature = the draft's
  slice (`Foundation`, `Accounts`, `Administration`, `Vaults`, `Sharing`, `Files`, `Retention`,
  `Single sign-on`, `Resilience`), in `tests/<slice>/`. Numbering is continuous across the slice's
  spec files (`Foundation`: 01–04 `@ui`, 05–08 `@api`; `Accounts`: 01–07 `@ui`, 08–10 `@api`;
  `Administration`: 01–08 `@ui`, 09–10 `@api`, 11–13 `instance-wide`; `Vaults`: 01–07 `@ui`,
  08–14 `@api`, 15 `instance-wide`; `Sharing`: 01–13 `@ui`, 14–19 `@api`, 20–21 `instance-wide`;
  `Files`: 01–07 and 14 `@ui`, 08–12 `@api`, 13 `instance-wide`; `Retention`: 01 and 14 `@ui`, 02–03
  and 12–13 `@api`, 04–11 and 15 `instance-wide`; `Single sign-on`: 01–03 and 09 `@ui`, 04–08 `@api`; `Resilience`: 02 and 04 `@ui`, 01, 03, 05 and 06
  in `resilience`). The
  artifact-storage contract sits under
  `Operations` › `Test artifacts`.
- **Fixtures.** `fixtures/test.ts`: `snap` (step screenshot into the run folder), `api` / `newApi`
  (request contexts logging every call to `logs/api/`), `clientAddress`, `expectAccessible` (axe,
  WCAG 2.2 AA); `snapPage` for pages outside the `page` fixture (persistent contexts).
- **Versions.** `@playwright/test` and the image `mcr.microsoft.com/playwright:v1.65.0-noble` move
  together; `playwright-core` is pinned by an npm override so `@axe-core/playwright` shares it.
