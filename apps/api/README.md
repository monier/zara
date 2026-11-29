# api

The Zara backend, in Go: the HTTP API under `/api/v1`, and the host of the built web app (`apps/web`)
on the same origin. Today it serves health and readiness, applies database migrations at start,
sets the security headers on every response and serves the web app with an SPA fallback.

## Endpoints

| Route | Answer |
|---|---|
| `GET /api/v1/health` | Always `200`: `{app, version, state: Healthy\|Degraded, dependencies: [{name, available}]}` |
| `GET /api/v1/ready` | `200` once PostgreSQL answers and migrations are applied, otherwise `503 SERVICE_UNAVAILABLE` |
| any other `/api/*` | `404 NOT_FOUND` envelope (`405 METHOD_NOT_ALLOWED` for a wrong method) |
| everything else | the web app: a file from `WEB_DIR`, or `index.html` |

Every API answer uses the envelope `{status, code?, message, data}`.

## Commands

| Command | What it does |
|---|---|
| `make build` | Static binary in `bin/zara-api` (version stamped from `VERSION`) |
| `make test` | `go test -race ./...` |
| `make lint` | `go vet` and a `gofmt` check |
| `make db-add-migration NAME=<name>` | New goose SQL migration in `migrations/` |
| `make db-migrate` / `make db-reset` | Apply / reset migrations through the Compose stack |
| `make db-build` | Generate `internal/db` from `queries/*.sql` with sqlc (none yet) |

The binary's commands: `zara-api` (serve), `zara-api migrate up|reset`, `zara-api healthcheck`.
Configuration is described in `AGENTS.md`.

## Images

- `Dockerfile` — the API alone (distroless, non-root).
- `Dockerfile.with-frontend` — the API plus the web app staged in `web-dist/`; used by Compose.
