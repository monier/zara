# api

The Zara backend, in Go: the HTTP API under `/api/v1`, and the host of the built web app (`apps/web`)
on the same origin. It serves health and readiness, registration, sign-in and server sessions,
applies database migrations at start, sets the security headers on every response and serves the
web app with an SPA fallback.

## Endpoints

| Route | Answer |
|---|---|
| `GET /api/v1/health` | Always `200`: `{app, version, state: Healthy\|Degraded, dependencies: [{name, available}]}` |
| `GET /api/v1/ready` | `200` once PostgreSQL answers and migrations are applied, otherwise `503 SERVICE_UNAVAILABLE` |
| `GET /api/v1/config` | Public: `{instanceSalt, kdfParams, ssoProviders, hasAccounts, autoApprove}` |
| `POST /api/v1/auth/prelogin` | `{email}` → `{kdfSalt, kdfParams}` (a stable fake for an unknown email); 30 per address per 10 min |
| `POST /api/v1/auth/register` | `{email, authKey, kdfSalt, kdfParams, wrappedAccountKey}` → `201 {account}` + session cookie; first account = active SuperAdmin, later = pending Standard; 5 per address per hour (`429`); `409` for a taken email |
| `POST /api/v1/auth/login` | `{email, authKey}` → `{account}` + session cookie; wrong key, unknown email and disabled account = one `401 INVALID_CREDENTIALS`; 10 failures per address per 15 min |
| `POST /api/v1/auth/logout` | Ends the session, clears the cookie (idempotent) |
| `GET /api/v1/auth/me` | Session: `{account}` with fresh permissions and the caller's wrapped key material |
| `PUT /api/v1/auth/keys` | Session: `{currentAuthKey, authKey, kdfSalt, kdfParams, wrappedAccountKey}` — password change; ends other sessions; `422 CURRENT_PASSWORD_INCORRECT` |
| `GET /api/v1/admin/users` | `Global-ReadWrite`: `?status=&skip=&take=`, pending first, paged |
| any other `/api/*` | `404 NOT_FOUND` envelope (`405 METHOD_NOT_ALLOWED` for a wrong method) |
| everything else | the web app: a file from `WEB_DIR`, or `index.html` |

Every API answer uses the envelope `{status, code?, message, data}`. Every write needs the header
`X-Zara-Csrf: 1` (`403` otherwise). A route needing a session answers `401` without one and `403`
when the caller lacks the permission.

## Commands

| Command | What it does |
|---|---|
| `make build` | Static binary in `bin/zara-api` (version stamped from `VERSION`) |
| `make test` | `go test -race ./...`; service tests run against a real PostgreSQL (testcontainers-go, Podman or Docker) |
| `make lint` | `go vet` and a `gofmt` check |
| `make db-add-migration NAME=<name>` | New goose SQL migration in `migrations/` |
| `make db-migrate` / `make db-reset` | Apply / reset migrations through the Compose stack |
| `make db-build` | Generate `internal/db` from `queries/*.sql` with sqlc (also run by `build`, `lint`, `test` and inside the images) |

The binary's commands: `zara-api` (serve), `zara-api migrate up|reset`, `zara-api healthcheck`.
Configuration is described in `AGENTS.md`.

## Images

- `Dockerfile` — the API alone (distroless, non-root).
- `Dockerfile.with-frontend` — the API plus the web app staged in `web-dist/`; used by Compose.
