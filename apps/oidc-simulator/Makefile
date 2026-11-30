.PHONY: install build clean test format lint

# OIDC simulator — development and e2e only (never deployed). Go runs on the host (Go 1.26); the
# module uses the standard library only.
VERSION := $(shell cat VERSION)
BIN     := bin/oidc-simulator

install:
	go mod download

build:
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(VERSION)" -o $(BIN) ./cmd/oidc-simulator

# Build artefacts only: the binary.
clean:
	rm -rf bin

test:
	go test -race ./...

format:
	gofmt -w .

lint:
	go vet ./...
	@unformatted="$$(gofmt -l .)"; if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
