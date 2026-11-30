# Context: Stack — Go (apps/api)

The runner's `stacks/go.md` applies in full; this file adds the repository's specifics. App rules
(configuration, migrations, statelessness) are in `apps/api/AGENTS.md`.

| Concern | Choice |
|---|---|
| Go | 1.26 (`go 1.26.11` in both modules — an older host toolchain downloads it) and the build image `golang:1.26.11-alpine`; module `zara/api`. Keep the patch level current: `govulncheck` reports standard-library fixes |
| Router | `chi` v5 — `/api` sub-router with `NoStore`, envelope `NOT_FOUND` / `METHOD_NOT_ALLOWED` handlers |
| Database | `pgx` v5 pool, `search_path` = `DB_SCHEMA`; `sqlc` (image `sqlc/sqlc:1.31.1`) generates `internal/db` from `queries/*.sql` — on the host (`make db-build`) and in a stage of both Dockerfiles |
| Migrations | `goose` v3 provider over embedded `migrations/*.sql`, version table `<DB_SCHEMA>.goose_db_version`; then `rivermigrate` |
| Jobs | `River` v0.51 — periodic retention jobs (vault sweep hourly, accounts daily), workers on every instance, leader-only scheduling, unique (kind) insertions; one `vault-expiry` job per vault planned transactionally (`InsertTx`, replaced with `JobDeleteManyTx` + `InsertTx`, unique by args, `JobSnooze` when early); durable in PostgreSQL (`apps/api/AGENTS.md` → Retention jobs, Per-vault expiry job) |
| Logging | `log/slog` JSON on stdout, level from `LOG_LEVEL`, behind the masking handler of `internal/framework/logging`; request telemetry = the request log (route template, status, duration, correlation id); no OpenTelemetry exporter (stdio only, draft 10 decision) |
| Tests | `testing` + `testify`, `go test -race`; real-database tests with `testcontainers-go` v0.44 (`internal/framework/database/dbtest`, Podman wiring in `apps/api/Makefile` → `test`) |
| Validation | `go-playground/validator` v10 struct tags on each `…Request`; shared rules in `internal/framework/validation` |
| Server crypto | `golang.org/x/crypto/argon2` (auth-key hash), `crypto/hmac` (keyed hashes) — `internal/framework/security` |
| Single sign-on | `github.com/coreos/go-oidc/v3` v3.21 (discovery, ID-token verification over JWKS) and `golang.org/x/oauth2` v0.38 (code exchange with PKCE); the client is created per flow, nothing cached |
| OIDC simulator | `apps/oidc-simulator`: Go 1.26, standard library only, module `zara/oidc-simulator`; dev and e2e only |
| Image | Multi-stage build, final stage `gcr.io/distroless/static-debian12:nonroot`; health check = `zara-api healthcheck` |

Version: `apps/api/VERSION`, stamped with `-ldflags "-X main.version=…"` and returned by
`GET /api/v1/health`.
