# Runtime image of the Zara API alone (no web app). Multi-stage: a Go builder produces one static
# binary; the final stage is distroless — no shell, no package manager. Build context: apps/api.
# The image used by the Compose stacks is Dockerfile.with-frontend, which also packages the web app.
# sqlc generates internal/db from the migrations and queries (git-ignored, never committed).
FROM docker.io/sqlc/sqlc:1.31.1 AS sqlc
WORKDIR /src
COPY sqlc.yaml ./
COPY migrations ./migrations
COPY queries ./queries
RUN ["/workspace/sqlc", "generate"]

FROM docker.io/library/golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY VERSION ./
COPY cmd ./cmd
COPY internal ./internal
COPY --from=sqlc /src/internal/db ./internal/db
COPY migrations ./migrations
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(cat VERSION)" -o /out/zara-api ./cmd/api
# The chunk directory (BLOB_DIR), owned by the runtime user: a new named volume mounted there takes
# this ownership, so the non-root API can write file chunks.
RUN mkdir -p /out/data/blobs && chmod 0700 /out/data/blobs

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/zara-api /app/zara-api
COPY --from=build --chown=65532:65532 /out/data /data
ENV PORT=8080 BLOB_DIR=/data/blobs
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/zara-api"]
