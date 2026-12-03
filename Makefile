.PHONY: init-env install build clean start update shutdown prune teardown urls test format lint check db-migrate db-reset e2e-run e2e-clean _stage-frontend _artifact-dirs _guard-simulator _guard-dev-flags scan

PROJECT     := zara
# oidc-simulator is a dev and e2e stand-in for an identity provider: built, linted and tested here,
# run by the local Compose files, never part of a deployable image (see _guard-simulator).
APPS        := api web oidc-simulator
# Subset of APPS that own a database.
DB_APPS     := api
# Auxiliary tool snapshots, each with its own Makefile.
TOOLS       := $(notdir $(wildcard tools/*))
# Containerised end-to-end test app.
E2E_APP     := e2e
# Browser-reachable apps, printed after `start`/`update` as "Label=PORT_ENV_VAR" pairs.
# The port is read from .env at runtime. List every app a developer opens in a browser.
APP_URLS    := Zara=API_HOST_PORT OIDC-simulator=OIDC_SIMULATOR_HOST_PORT Adminer=ADMINER_HOST_PORT Allure=ALLURE_HOST_PORT
# Container engine — detect Podman first, fall back to Docker. Every Compose/build/run recipe
# MUST go through $(DOCKER), never a hardcoded `docker`/`podman`, so the repo runs on whichever
# engine is installed.
DOCKER      := $(shell command -v podman 2>/dev/null || command -v docker 2>/dev/null)
# Classic Compose builder: Bake needs buildx, which a Podman engine does not provide.
export COMPOSE_BAKE := false
# The dev stack enables the `tools` profile (Adminer, Allure); the e2e stack never does.
COMPOSE     := $(DOCKER) compose -f infra/local/docker-compose.yaml --env-file .env --profile tools
# The e2e project name is set explicitly on every invocation, so a stray COMPOSE_PROJECT_NAME
# can never re-point a run at the dev project.
E2E_COMPOSE := $(DOCKER) compose -p $(PROJECT)-e2e -f infra/local/docker-compose.yaml -f infra/local/docker-compose.e2e.yaml --env-file .env

# Host directory receiving e2e run folders: the LOCAL_FOLDER target, resolved to an absolute path.
E2E_TARGET_TYPE := $(shell sed -n 's/^E2E_ARTIFACTS_TARGET_TYPE=//p' .env 2>/dev/null | tail -n1)
E2E_TARGET      := $(shell sed -n 's/^E2E_ARTIFACTS_TARGET=//p' .env 2>/dev/null | tail -n1)
export E2E_ARTIFACTS_HOST_DIR := $(abspath $(if $(filter LOCAL_FOLDER,$(E2E_TARGET_TYPE)),$(or $(E2E_TARGET),./e2e/artifacts),./e2e/artifacts))

# ── Frontend staging (Option B only) ────────────────────────────────────────────
# One pair per frontend, format <frontend_app_dir>:<backend_staging_dest> (no spaces around the
# colon). `start`/`update` and `e2e-run` depend on `_stage-frontend`.
STAGE_PAIRS := \
    apps/web:apps/api/web-dist

_stage-frontend:
	@set -e; for pair in $(STAGE_PAIRS); do \
	    src="$${pair%%:*}"; dst="$${pair##*:}"; \
	    echo "  staging $$src -> $$dst"; \
	    [ -d "$$src/node_modules" ] || $(MAKE) --no-print-directory -C "$$src" install; \
	    $(MAKE) --no-print-directory -C "$$src" build; \
	    rm -rf "$$dst"; \
	    cp -r "$$src/dist" "$$dst"; \
	done

# ── Environment ───────────────────────────────────────────────────────────────

init-env:
	@if [ ! -f .env ]; then \
	  cp .env.example .env && echo "Created .env from .env.example"; \
	else \
	  echo "Syncing .env with .env.example…"; \
	  if [ -s .env ] && [ "$$(tail -c1 .env | wc -l)" -eq 0 ]; then echo "" >> .env; fi; \
	  while IFS= read -r line; do \
	    key=$$(printf '%s' "$$line" | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p'); \
	    [ -z "$$key" ] && continue; \
	    if ! grep -q "^$$key=" .env; then echo "$$line" >> .env && echo "  + $$key"; fi; \
	  done < .env.example; \
	  while IFS= read -r line; do \
	    key=$$(printf '%s' "$$line" | sed -n 's/^\([A-Za-z_][A-Za-z0-9_]*\)=.*/\1/p'); \
	    [ -z "$$key" ] && continue; \
	    grep -q "^$$key=" .env.example || { tmp=$$(mktemp); grep -v "^$$key=" .env > "$$tmp" && mv "$$tmp" .env && echo "  - $$key"; }; \
	  done < .env; \
	  echo "Done"; \
	fi
	@sh infra/local/generate-secrets.sh .env

# ── Workspace ─────────────────────────────────────────────────────────────────

install:
	@for app in $(APPS); do echo "▶ $$app install" && $(MAKE) -C apps/$$app install || exit 1; done
	@echo "▶ $(E2E_APP) install" && $(MAKE) -C $(E2E_APP) install

build:
	@for app in $(APPS); do echo "▶ $$app build" && $(MAKE) -C apps/$$app build || exit 1; done
	@for tool in $(TOOLS); do echo "▶ tool $$tool build" && $(MAKE) -C tools/$$tool build || exit 1; done
	@echo "▶ $(E2E_APP) build" && $(MAKE) -C $(E2E_APP) build

clean:
	@for app in $(APPS); do echo "▶ $$app clean" && $(MAKE) -C apps/$$app clean || exit 1; done
	@echo "▶ $(E2E_APP) clean" && $(MAKE) -C $(E2E_APP) clean

test:
	@for app in $(APPS); do echo "▶ $$app test" && $(MAKE) -C apps/$$app test || exit 1; done

format:
	@for app in $(APPS); do echo "▶ $$app format" && $(MAKE) -C apps/$$app format || exit 1; done
	@echo "▶ $(E2E_APP) format" && $(MAKE) -C $(E2E_APP) format

lint: _guard-simulator _guard-dev-flags scan
	@for app in $(APPS); do echo "▶ $$app lint" && $(MAKE) -C apps/$$app lint || exit 1; done
	@echo "▶ $(E2E_APP) lint" && $(MAKE) -C $(E2E_APP) lint

check: clean install format lint build test

# The OIDC simulator must never reach a deployable artefact: no API Dockerfile or source names it.
_guard-simulator:
	@if grep -rIl -i 'oidc-simulator' apps/api/Dockerfile apps/api/Dockerfile.with-frontend apps/api/cmd apps/api/internal --include='*.go' --include='Dockerfile*' 2>/dev/null | grep -q .; then \
	  echo "the OIDC simulator is referenced by a deployable artefact of apps/api"; exit 1; \
	fi
	@echo "▶ guard: the OIDC simulator is in no deployable artefact"

# The e2e-only and dev-only switches never reach an image or the API's defaults: ZARA_E2E_TEST_CLOCK
# lives in docker-compose.e2e.yaml only, ZARA_DEV_OIDC_HTTP and ZARA_DEV_S3_HTTP in the infra/local
# Compose files only.
_guard-dev-flags:
	@if grep -n 'ZARA_E2E_TEST_CLOCK\|ZARA_DEV_OIDC_HTTP\|ZARA_DEV_S3_HTTP' apps/api/Dockerfile apps/api/Dockerfile.with-frontend .env.example; then \
	  echo "a dev/e2e-only switch is set in an image or the environment template"; exit 1; \
	fi
	@if grep -n 'ZARA_E2E_TEST_CLOCK' infra/local/docker-compose.yaml; then \
	  echo "the e2e test clock is enabled in the dev stack"; exit 1; \
	fi
	@echo "▶ guard: no dev/e2e-only switch in an image or the dev defaults"

# ── Security scans ────────────────────────────────────────────────────────────
# Code (Semgrep) and dependencies (osv-scanner), per the runner's standards/security.md. Each uses
# the host binary when installed, else its pinned image. Findings fail the build; a confirmed false
# positive is suppressed inline with a written reason (`nosemgrep: <rule> -- <reason>`) or in
# osv-scanner.toml — see .agents/context/standards/security.md. Semgrep runs named registry rulesets
# with metrics off (`--config auto` would require sending metrics).
SEMGREP_IMAGE     := docker.io/semgrep/semgrep:1.173.0
OSV_SCANNER_IMAGE := ghcr.io/google/osv-scanner:v2.5.0
SEMGREP_ARGS      := scan --metrics=off --error --quiet \
                     --config p/default --config p/golang --config p/typescript --config p/react \
                     --config p/secrets --config p/dockerfile
OSV_LOCKFILES     := apps/api/go.mod apps/oidc-simulator/go.mod apps/web/package-lock.json e2e/package-lock.json

scan:
	@echo "▶ scan: semgrep (code)"
	@if command -v semgrep >/dev/null 2>&1; then \
	  semgrep $(SEMGREP_ARGS) .; \
	else \
	  $(DOCKER) run --rm -v "$(CURDIR)":/src -w /src $(SEMGREP_IMAGE) semgrep $(SEMGREP_ARGS) .; \
	fi
	@echo "▶ scan: osv-scanner (dependencies)"
	@if command -v osv-scanner >/dev/null 2>&1; then \
	  osv-scanner scan source --config osv-scanner.toml $(addprefix --lockfile ,$(OSV_LOCKFILES)); \
	else \
	  $(DOCKER) run --rm -v "$(CURDIR)":/src -w /src $(OSV_SCANNER_IMAGE) scan source --config osv-scanner.toml $(addprefix --lockfile ,$(OSV_LOCKFILES)); \
	fi

# ── Database ──────────────────────────────────────────────────────────────────
# Delegate only to apps that own a database. Per-app db-add-migration,
# db-remove-migration, and db-build are run inside the owning app. The API image runs the
# migrations against the Compose database (PostgreSQL publishes no host port), so it is staged first.

db-migrate: _stage-frontend
	@for app in $(DB_APPS); do echo "▶ $$app db-migrate" && $(MAKE) -C apps/$$app db-migrate || exit 1; done

db-reset: _stage-frontend
	@for app in $(DB_APPS); do echo "▶ $$app db-reset" && $(MAKE) -C apps/$$app db-reset || exit 1; done

# ── Docker ────────────────────────────────────────────────────────────────────

# The Allure dashboard bind-mounts these; they must exist before the stack starts.
_artifact-dirs:
	@mkdir -p e2e/artifacts/allure-results e2e/artifacts/allure-report

# `start` and `update` perform the SAME operations (a single shared recipe). --ignore-buildable
# only pulls registry images; locally-built services (apps, tool images) have no registry to pull
# from — `up --build` (re)builds them. The API applies pending migrations itself at start.
start update: _stage-frontend _artifact-dirs
	$(COMPOSE) pull --ignore-buildable
	$(COMPOSE) up -d --build
	@$(MAKE) --no-print-directory urls

shutdown:
	$(COMPOSE) down

prune:
	$(COMPOSE) down --rmi local --remove-orphans

teardown:
	$(COMPOSE) down -v --rmi all --remove-orphans

# Print where the running stack is reachable. `start`/`update` call this so the developer
# always sees the app URLs; each port is read from .env at runtime (no hardcoded ports).
# ENFORCEMENT: every app in APP_URLS is ALWAYS listed. A missing port is never silently
# dropped — it is flagged loudly so a newly added app can't be hidden by a stale .env
# (the fix is `make init-env`, which syncs the new PORT key from the template).
urls:
	@printf '\n%s\n' "Apps are up:"; \
	missing=0; \
	for entry in $(APP_URLS); do \
	  label="$${entry%%=*}"; var="$${entry##*=}"; \
	  port="$$(sed -n "s/^$$var=//p" .env 2>/dev/null | tail -n1)"; \
	  if [ -n "$$port" ]; then \
	    printf "  %-22s http://localhost:%s\n" "$$label" "$$port"; \
	  else \
	    printf "  %-22s (!) %s not set in .env — run 'make init-env'\n" "$$label" "$$var"; \
	    missing=1; \
	  fi; \
	done; printf '\n'; \
	[ "$$missing" -eq 0 ] || printf '%s\n\n' "Some apps have no port in .env. Run 'make init-env' to sync, then re-run."

# ── End-to-end ────────────────────────────────────────────────────────────────
# The e2e app is installed, built, cleaned, and formatted by the standard recipes above. `e2e-run`
# is the SINGLE e2e recipe and drives the containerised suite via the layered Compose files, in an
# isolated, ephemeral Compose project (zara-e2e) fully disjoint from the dev instance. Playwright
# writes to ./e2e/artifacts/<E2E_RUN_ID> through the host bind mount. The stack is started first
# (`up --wait`, the runner scaled to zero), then the runner is run on its own (`run`), so scenarios can
# have an API instance really restarted underneath them: infra/local/e2e-control.sh runs on the host
# for the duration of the run and performs the allow-listed restarts and log captures the runner
# requests through files in <run>/control/ (no engine socket is ever mounted into a container). The
# stack's logs are saved to <run>/logs/containers/. On exit — pass, fail, or interrupt — the instance
# is fully disposed of (containers, locally built images, volumes, network); a leftover from an
# interrupted earlier run is disposed of first. The exit code is the suite's.

# The API image of the e2e stack: built once, shared by its four API instances, tagged (so
# `--rmi local` keeps it) and therefore removed explicitly on disposal.
E2E_API_IMAGE := localhost/zara-e2e/api:run
# Run folders kept (the .env value, else 2): earlier ones beyond it are pruned before a run starts.
E2E_RETENTION := $(or $(shell sed -n 's/^E2E_ARTIFACTS_RETENTION_COUNT=//p' .env 2>/dev/null | tail -n1),2)

e2e-run: _stage-frontend _artifact-dirs
	@$(E2E_COMPOSE) down -v --rmi local --remove-orphans >/dev/null 2>&1 || true
	@$(DOCKER) image rm -f $(E2E_API_IMAGE) >/dev/null 2>&1 || true
	@mkdir -p "$(E2E_ARTIFACTS_HOST_DIR)"
	@sh infra/local/e2e-prune-runs.sh "$(E2E_ARTIFACTS_HOST_DIR)" "$(E2E_RETENTION)"
	@E2E_RUN_ID=$$(date -u +%Y%m%dT%H%M%SZ); export E2E_RUN_ID; echo "▶ e2e run $$E2E_RUN_ID"; \
	  run="$(E2E_ARTIFACTS_HOST_DIR)/$$E2E_RUN_ID"; mkdir -p "$$run/control" "$$run/logs/containers"; \
	  E2E_COMPOSE_CMD='$(E2E_COMPOSE)' sh infra/local/e2e-control.sh "$$run" & control=$$!; \
	  dispose() { \
	    touch "$$run/control/.stop"; wait $$control 2>/dev/null; \
	    $(E2E_COMPOSE) logs --no-color > "$$run/logs/containers/stack.log" 2>&1 || true; \
	    $(E2E_COMPOSE) down -v --rmi local --remove-orphans; \
	    $(DOCKER) image rm -f $(E2E_API_IMAGE) >/dev/null 2>&1 || true; \
	  }; \
	  trap 'dispose; exit 130' INT TERM; \
	  if $(E2E_COMPOSE) build && $(E2E_COMPOSE) up -d --wait --scale $(E2E_APP)=0; then \
	    $(E2E_COMPOSE) run --rm -T --no-deps $(E2E_APP); code=$$?; \
	  else \
	    echo "▶ the e2e stack did not become healthy"; code=1; \
	  fi; \
	  trap - INT TERM; \
	  dispose; \
	  echo "▶ e2e run $$E2E_RUN_ID finished with exit code $$code (artifacts: $(E2E_ARTIFACTS_HOST_DIR)/$$E2E_RUN_ID)"; \
	  exit $$code

# Reset e2e execution results (run folders, saved auth, allure-results) between runs. Keeps the
# git-ignored artifacts/ folder and the bind-mounted allure-results/allure-report directory inodes.
e2e-clean:
	@echo "▶ $(E2E_APP) e2e-clean" && $(MAKE) -C $(E2E_APP) e2e-clean
