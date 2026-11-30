// Command oidc-simulator is a development-only OpenID Connect provider for Zara's local and e2e
// stacks. It is never part of a production image or Compose path.
//
// Usage:
//
//	oidc-simulator              serve (default)
//	oidc-simulator healthcheck  exit 0 when the local instance answers (container health check)
package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"zara/oidc-simulator/internal/simulator"
)

// version is stamped at build time from VERSION (-ldflags "-X main.version=…").
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil)).With(slog.String("app", "oidc-simulator"), slog.String("version", version))
	cfg, err := simulator.LoadConfig(os.LookupEnv)
	if err != nil {
		logger.Error("refusing to start", slog.String("error", err.Error()))
		os.Exit(1)
	}
	server, err := simulator.New(cfg)
	if err != nil {
		logger.Error("refusing to start", slog.String("error", err.Error()))
		os.Exit(1)
	}
	logger.Warn("OIDC SIMULATOR — development and e2e only, never deploy", slog.String("issuer", cfg.Issuer), slog.Int("port", cfg.Port))
	httpServer := &http.Server{
		Addr:              net.JoinHostPort("", strconv.Itoa(cfg.Port)),
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Error("server failed", slog.String("error", err.Error()))
		os.Exit(1)
	}
}

func healthcheck() int {
	port := os.Getenv("PORT")
	if _, err := strconv.Atoi(port); err != nil {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/health")
	if err != nil {
		fmt.Fprintln(os.Stderr, "not ready:", err)
		return 1
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}
