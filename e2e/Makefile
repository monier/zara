.PHONY: install build clean test format lint e2e-clean

# The suite runs in containers through the root `make e2e-run`, never on the host. These recipes
# prepare and check the sources (type-check, format) with the host's Node.

install:
	npm ci || npm install

build:
	npm run typecheck

# Build artefacts only — never artifacts/ (execution results are reset by e2e-clean).
clean:
	rm -rf node_modules

test:
	@echo "The e2e suite runs in containers: use 'make e2e-run' from the repository root."

format:
	npm run format

lint:
	npm run format:check

# Reset execution results, keeping artifacts/ and the bind-mounted Allure directory inodes.
# Run folders are matched with a glob, never find -regex (GNU and BSD find disagree on it).
e2e-clean:
	@find artifacts -maxdepth 1 -type d -name '[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z' -exec rm -rf {} + 2>/dev/null || true
	@rm -rf artifacts/.auth
	@find artifacts/allure-results -mindepth 1 -maxdepth 1 -exec rm -rf {} + 2>/dev/null || true
	@echo "e2e execution results reset"
