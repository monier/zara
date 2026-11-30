# OIDC SIMULATOR — development and e2e only, never deployed. Built only by the infra/local Compose
# files; no production image or Compose path references it.
# Multi-stage: a Go builder produces one static binary (standard library only); the final stage is
# distroless — no shell, no package manager. Build context: apps/oidc-simulator.
FROM docker.io/library/golang:1.26.11-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY VERSION ./
COPY cmd ./cmd
COPY internal ./internal
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$(cat VERSION)" -o /out/oidc-simulator ./cmd/oidc-simulator

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/oidc-simulator /app/oidc-simulator
ENV PORT=8080
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/app/oidc-simulator"]
