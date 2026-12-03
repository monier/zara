# e2e

The containerised Playwright suite covering the whole repository. It never runs on the host:
`make e2e-run` at the repository root builds it, starts an isolated, ephemeral Compose project
(`zara-e2e`: its own network with no route out, its own empty database, the API plus a peer
instance on the same database, two instances on empty schemas, the OIDC simulator and a round-robin
proxy over the API and its peer), starts the runner on its own once the stack is healthy, runs the
suite, writes the run folder to `e2e/artifacts/<UTC timestamp>/`, then disposes of every container,
image, volume and network it created. While the suite runs, `infra/local/e2e-control.sh` waits on
the host for the restarts and log captures the Resilience scenarios request through files in the
run folder (`control/`); the runner has no access to the container engine. The stack's logs are
saved under `logs/containers/`, the security watch's per-test lines under `security/`.

| Path | Holds |
|---|---|
| `tests/<slice>/` | Specs: `*.ui.spec.ts` (browser, video + step screenshots) and `*.api.spec.ts` (every call logged to `logs/api/`) |
| `pages/` | Page objects — no selector lives in a spec |
| `fixtures/test.ts` | `snap`, `api`, `newApi`, `clientAddress`, `expectAccessible` (axe), and the automatic `securityWatch` (no CSP violation, no request to another origin, in every browser context) |
| `helpers/securityWatch.ts` | The security watch itself, the app's browser origins (`localhost:5600` api, `:5610` api-peer, `:5620` proxy) |
| `helpers/control.ts` | Real restarts and log capture through the host-side control loop (`restartInstances`, `stopInstances`, `startInstances`, `apiLogs`) — `resilience` project only |
| `helpers/artifacts.ts` | Run folder, retention count, base URL |
| `helpers/accounts.ts` | `ADMIN` (created by Accounts 01), placeholder emails, random client addresses, API registrations, session cookies |
| `helpers/admin.ts` | A SuperAdmin session through the sign-in screen, the administration API (`AdminApi`), second browser actors, `DEFAULT_SETTINGS` |
| `helpers/vaults.ts` | Owners for the Vaults slice: through the screens (`browserOwner`, real keys) or the API (`apiOwner`, random keys, `OwnerApi`), random vault bodies, `settleTemporaryPassword` |
| `helpers/sharing.ts` | Viewers for the Sharing slice: `ApiViewer` (browserless viewer with its own address and cookies), `failFromNewViewers`, a browser vault's tag and counters from the database, stream readers, and the e2e-only share clock offset (`setShareClockOffset`) |
| `helpers/files.ts` | Files slice: what is stored and tampering, through `helpers/storage.ts` (the chunk bucket over the S3 API at `E2E_S3_ENDPOINT`), `FileApi` uploads of random ciphertext, `dropFiles`, the `FAKE_PICKER` / `WITHOUT_PICKER` init scripts for the download strategies |
| `helpers/jobs.ts` | Retention slice: `JobsApi` (pause, Run now, wait for a run), time moved by stored timestamps (`expireVault`, `shiftVaultBack`, `setInactiveFor`), a scheduled tick and a stranded run written as River would |
| `helpers/db.ts` | Database assertions and the one state no screen offers (a forced password change keeping the keys; e2e only) |
| `scripts/run.sh` | Container entry: forward (`scripts/forward.mjs`), wait for readiness, run, rotate, refresh the shared Allure results |
| `artifacts/` | Run folders (2 kept) and the Allure dashboard's results/report (git-ignored) |

The persistent Allure dashboard (`make start`, http://localhost:2601) shows the latest run with
its trend. `make e2e-clean` resets execution results.
