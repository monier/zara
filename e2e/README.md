# e2e

The containerised Playwright suite covering the whole repository. It never runs on the host:
`make e2e-run` at the repository root builds it, starts an isolated, ephemeral Compose project
(`zara-e2e`: its own network with no route out, its own empty database, the API plus a peer
instance on the same database and a race instance on its own schema), runs the suite, writes the
run folder to `e2e/artifacts/<UTC timestamp>/`, then disposes of every container, image, volume
and network it created.

| Path | Holds |
|---|---|
| `tests/<slice>/` | Specs: `*.ui.spec.ts` (browser, video + step screenshots) and `*.api.spec.ts` (every call logged to `logs/api/`) |
| `pages/` | Page objects — no selector lives in a spec |
| `fixtures/test.ts` | `snap`, `api`, `newApi`, `clientAddress`, `expectAccessible` (axe) |
| `helpers/artifacts.ts` | Run folder, retention count, base URL |
| `helpers/accounts.ts` | `ADMIN` (created by Accounts 01), placeholder emails, random client addresses, API registrations, session cookies |
| `helpers/admin.ts` | A SuperAdmin session through the sign-in screen, the administration API (`AdminApi`), second browser actors, `DEFAULT_SETTINGS` |
| `helpers/vaults.ts` | Owners for the Vaults slice: through the screens (`browserOwner`, real keys) or the API (`apiOwner`, random keys, `OwnerApi`), random vault bodies, `settleTemporaryPassword` |
| `helpers/sharing.ts` | Viewers for the Sharing slice: `ApiViewer` (browserless viewer with its own address and cookies), `failFromNewViewers`, a browser vault's tag and counters from the database, stream readers, and the e2e-only share clock offset (`setShareClockOffset`) |
| `helpers/files.ts` | Files slice: the API chunk volume mounted at `E2E_BLOB_DIR` (what is stored, tampering), `FileApi` uploads of random ciphertext, `dropFiles`, the `FAKE_PICKER` / `WITHOUT_PICKER` init scripts for the download strategies |
| `helpers/jobs.ts` | Retention slice: `JobsApi` (pause, Run now, wait for a run), time moved by stored timestamps (`expireVault`, `shiftVaultBack`, `setInactiveFor`), a scheduled tick and a stranded run written as River would |
| `helpers/db.ts` | Database assertions and the one state no screen offers (a forced password change keeping the keys; e2e only) |
| `scripts/run.sh` | Container entry: forward, wait for readiness, run, rotate, refresh the shared Allure results |
| `artifacts/` | Run folders (2 kept) and the Allure dashboard's results/report (git-ignored) |

The persistent Allure dashboard (`make start`, http://localhost:2601) shows the latest run with
its trend. `make e2e-clean` resets execution results.
