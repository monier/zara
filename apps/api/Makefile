.PHONY: install build clean test format lint db-build db-add-migration db-remove-migration db-migrate db-reset

# Go runs on the host (Go 1.26). Tools without a host install run pinned: goose through `go run`,
# sqlc in its official image. The database is reached through the Compose stack only — PostgreSQL
# publishes no host port — so db-migrate/db-reset run the API image's own `migrate` command.
DOCKER         := $(shell command -v podman 2>/dev/null || command -v docker 2>/dev/null)
REPO_ROOT      := $(abspath ../..)
COMPOSE        := $(DOCKER) compose -f $(REPO_ROOT)/infra/local/docker-compose.yaml --env-file $(REPO_ROOT)/.env
VERSION        := $(shell cat VERSION)
GOOSE          := go run github.com/pressly/goose/v3/cmd/goose@v3.30.2
SQLC_IMAGE     := docker.io/sqlc/sqlc:1.31.1
BIN            := bin/zara-api

install:
	go mod download

build: db-build
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/api

# Build artefacts only: the binary, the staged web app and generated query code.
clean:
	rm -rf bin web-dist internal/db

# Real-database tests use testcontainers-go. Under a running Podman machine (no default `bridge`
# network, so Ryuk cannot start) point DOCKER_HOST at its socket and disable Ryuk; each test binary
# terminates its own container. Docker, or a CI-provided DOCKER_HOST, keeps the defaults.
test: db-build
	@set -e; \
	if [ -z "$$DOCKER_HOST" ] && command -v podman >/dev/null 2>&1 && [ "$$(podman machine inspect --format '{{.State}}' 2>/dev/null | head -1)" = "running" ]; then \
	  sock=$$(podman machine inspect --format '{{.ConnectionInfo.PodmanSocket.Path}}' 2>/dev/null | head -1); \
	  export DOCKER_HOST="unix://$$sock" TESTCONTAINERS_RYUK_DISABLED=true; \
	  echo "testcontainers -> podman ($$DOCKER_HOST, ryuk disabled)"; \
	fi; \
	go test -race ./...

format:
	gofmt -w .

lint: db-build
	go vet ./...
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi

# Generates internal/db from queries/*.sql. Nothing to generate until the first query exists.
db-build:
	@if ls queries/*.sql >/dev/null 2>&1; then \
	  $(DOCKER) run --rm -v "$(CURDIR)":/src -w /src $(SQLC_IMAGE) generate; \
	else \
	  echo "db-build: no queries/*.sql yet, nothing to generate"; \
	fi

db-add-migration:
	@[ -n "$(NAME)" ] || { echo "usage: make db-add-migration NAME=<name>"; exit 1; }
	$(GOOSE) -dir migrations -s create $(NAME) sql

# Removes the most recent migration file, or NAME=<file stem>. Only for a migration not yet applied
# anywhere that matters (reset the local database afterwards with `make db-reset`).
db-remove-migration:
	@file="$$(if [ -n "$(NAME)" ]; then ls migrations/*_$(NAME).sql 2>/dev/null; else ls migrations/*.sql | sort | tail -n1; fi)"; \
	[ -n "$$file" ] || { echo "no migration found"; exit 1; }; \
	echo "removing $$file"; rm -f "$$file"

# Creates the schema if absent and applies pending migrations (the API also does this at start).
db-migrate:
	$(COMPOSE) run --rm api migrate up

# Drops the schema and re-applies only the committed migrations.
db-reset:
	$(COMPOSE) run --rm api migrate reset
