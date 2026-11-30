.PHONY: init-env install build clean start update shutdown prune teardown urls test format lint check db-migrate db-reset e2e-run e2e-clean _stage-frontend _artifact-dirs _guard-simulator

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

lint: _guard-simulator
	@for app in $(APPS); do echo "▶ $$app lint" && $(MAKE) -C apps/$$app lint || exit 1; done
	@echo "▶ $(E2E_APP) lint" && $(MAKE) -C $(E2E_APP) lint

check: clean install format lint build test

# The OIDC simulator must never reach a deployable artefact: no API Dockerfile or source names it.
_guard-simulator:
	@if grep -rIl -i 'oidc-simulator' apps/api/Dockerfile apps/api/Dockerfile.with-frontend apps/api/cmd apps/api/internal --include='*.go' --include='Dockerfile*' 2>/dev/null | grep -q .; then \
	  echo "the OIDC simulator is referenced by a deployable artefact of apps/api"; exit 1; \
	fi
	@echo "▶ guard: the OIDC simulator is in no deployable artefact"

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
# writes to ./e2e/artifacts/<E2E_RUN_ID> through the host bind mount. On exit — pass, fail, or
# interrupt — the instance is fully disposed of (containers, locally built images, volumes,
# network); a leftover from an interrupted earlier run is disposed of first.

e2e-run: _stage-frontend _artifact-dirs
	@$(E2E_COMPOSE) down -v --rmi local --remove-orphans >/dev/null 2>&1 || true
	@mkdir -p "$(E2E_ARTIFACTS_HOST_DIR)"
	@E2E_RUN_ID=$$(date -u +%Y%m%dT%H%M%SZ); export E2E_RUN_ID; echo "▶ e2e run $$E2E_RUN_ID"; \
	  dispose() { $(E2E_COMPOSE) down -v --rmi local --remove-orphans; }; \
	  trap 'dispose; exit 130' INT TERM; \
	  $(E2E_COMPOSE) up --build --abort-on-container-exit --exit-code-from $(E2E_APP); \
	  code=$$?; \
	  trap - INT TERM; \
	  dispose; \
	  echo "▶ e2e run $$E2E_RUN_ID finished with exit code $$code (artifacts: $(E2E_ARTIFACTS_HOST_DIR)/$$E2E_RUN_ID)"; \
	  exit $$code

# Reset e2e execution results (run folders, saved auth, allure-results) between runs. Keeps the
# git-ignored artifacts/ folder and the bind-mounted allure-results/allure-report directory inodes.
e2e-clean:
	@echo "▶ $(E2E_APP) e2e-clean" && $(MAKE) -C $(E2E_APP) e2e-clean
