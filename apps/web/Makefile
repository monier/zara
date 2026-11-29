.PHONY: install build clean test format lint

# Node runs on the host (Node with npm). The production build is staged into apps/api by the root
# `make start` / `make e2e-run` (_stage-frontend) and served by the API (Option B).

install:
	npm ci || npm install

build:
	npm run build

# Build artefacts only.
clean:
	rm -rf node_modules dist

test:
	npm test

format:
	npm run format

lint:
	npm run lint
