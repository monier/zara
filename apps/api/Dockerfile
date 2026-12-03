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

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/zara-api /app/zara-api
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/zara-api"]
