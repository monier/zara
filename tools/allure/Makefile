.PHONY: build

# Detect Podman first, fall back to Docker (same rule as the root Makefile).
DOCKER := $(shell command -v podman 2>/dev/null || command -v docker 2>/dev/null)
IMAGE  := zara/allure

# Persistent Allure history/trends dashboard (ai-assist tool snapshot `allure`, see SNAPSHOT_VERSION).
build:
	$(DOCKER) build -t $(IMAGE) .
