// Command api is the Zara backend: the HTTP API, and the host of the built web app.
//
// Usage:
//
//	zara-api               serve (default)
//	zara-api migrate up    apply pending migrations, then exit
//	zara-api migrate reset drop the schema and re-apply the committed migrations (development)
//	zara-api healthcheck   exit 0 when the local instance is ready (container health check)
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"zara/api/internal/controllers"
	"zara/api/internal/framework/blobs"
	"zara/api/internal/framework/config"
	"zara/api/internal/framework/database"
	"zara/api/internal/framework/httpx"
	"zara/api/internal/framework/jobs"
	"zara/api/internal/framework/logging"
	"zara/api/internal/framework/security"
	"zara/api/internal/framework/validation"
	"zara/api/internal/services"
	"zara/api/migrations"
)

// version is stamped at build time from apps/api/VERSION (-ldflags "-X main.version=…").
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	cfg, err := config.Load(ctx, os.LookupEnv)
	if err != nil {
		// The configured level is unknown yet: report in the same JSON shape and refuse to start.
		logging.New(os.Stderr, slog.LevelInfo, version).Error("refusing to start", slog.String("error", err.Error()))
		return 1
	}
	logger := logging.New(os.Stdout, cfg.LogLevel, version)

	pool, err := database.NewPool(ctx, cfg.DatabaseURL, cfg.DBSchema)
	if err != nil {
		logger.Error("refusing to start", slog.String("error", err.Error()))
		return 1
	}
	defer pool.Close()
	migrator := database.NewMigrator(pool, cfg.DBSchema, migrations.FS, logger)

	switch {
	case len(args) == 0:
		return serve(ctx, cfg, pool, migrator, logger)
	case args[0] == "migrate":
		return migrate(ctx, migrator, args[1:], logger)
	default:
		logger.Error("unknown command", slog.String("command", args[0]))
		return 2
	}
}

func serve(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, migrator *database.Migrator, logger *slog.Logger) int {
	// Migrations run in the background with retries: the host serves (and reports not-ready) while
	// PostgreSQL is still starting, instead of crashing on a cold start.
	go migrator.UpUntilDone(ctx)

	if err := httpx.CheckWebApp(cfg.WebDir); err != nil {
		logger.Warn("web app not found; only the API is served", slog.String("webDir", cfg.WebDir))
	}

	// File chunks: one private bucket of an S3-compatible service shared by every instance
	// (temp/s3-storage/plan.md). An instance that cannot write there within 30 s refuses to start
	// rather than take uploads it cannot keep; afterwards the bucket is a readiness dependency.
	if cfg.Storage.AllowHTTP {
		logger.Warn("ZARA_DEV_S3_HTTP is enabled: the chunk storage endpoint is plain http (development and e2e only)")
	}
	blobStore, err := blobs.NewS3Store(ctx, blobs.S3Options{
		Endpoint: cfg.Storage.Endpoint, Region: cfg.Storage.Region, Bucket: cfg.Storage.Bucket, Prefix: cfg.Storage.Prefix,
		AccessKeyID: cfg.Storage.AccessKeyID, SecretAccessKey: cfg.Storage.SecretAccessKey, ForcePathStyle: cfg.Storage.ForcePathStyle,
	}, logger)
	if err != nil {
		logger.Error("refusing to start", slog.String("error", err.Error()))
		return 1
	}
	logger.Info("chunk storage ready", slog.String("storage", cfg.Storage.String()))

	health := services.NewHealthService([]services.DependencyProbe{database.NewProbe(pool), blobStore}, migrator, logger)
	hasher := security.NewKeyedHasher(cfg.AppSecret)
	// The one typed settings accessor; it also answers automatic approval (registration.autoApprove).
	settings := services.NewSettingsService(pool)
	policy := settings
	files := services.NewFileService(pool, settings, blobStore, logger)

	// Retention jobs (plan section 9.2): River workers and periodic jobs, durable in PostgreSQL.
	// Every instance works runs; the elected leader alone inserts the scheduled ones. Each vault
	// also has its own expiry job, planned in the transaction that creates or changes the vault.
	expiryPlanner := services.NewVaultExpiryPlanner()
	retention := services.NewRetentionService(pool, settings, blobStore, logger).WithExpiry(expiryPlanner)
	jobService := services.NewJobService(pool, settings, services.DefaultJobSchedules, logger)
	jobClient, err := jobs.NewClient(pool, cfg.DBSchema, logger, jobs.Options{
		Workers:      controllers.NewRetentionWorkers(retention, retention, logger),
		PeriodicJobs: jobService.PeriodicJobs(),
		Queues:       map[string]int{services.JobQueue: 2},
		JobTimeout:   services.RetentionJobTimeout,
		RescueAfter:  services.RetentionJobRescueAfter,
	})
	if err != nil {
		logger.Error("refusing to start", slog.String("error", err.Error()))
		return 1
	}
	jobService.WithClient(jobClient)
	expiryPlanner.WithClient(jobClient)
	// River's tables come from the migrations: start working once they are applied. Then give
	// every vault without an expiry job one (vaults created before per-vault jobs) — idempotent,
	// and harmless when several instances do it at once.
	go func() {
		select {
		case <-migrator.Done():
		case <-ctx.Done():
			return
		}
		if err := jobClient.Start(ctx); err != nil {
			logger.Error("jobs not started", slog.String("error", err.Error()))
			return
		}
		inserted, err := services.BackfillVaultExpiry(ctx, pool, jobClient)
		if err != nil {
			logger.Error("vault expiry backfill failed", slog.String("error", err.Error()))
			return
		}
		logger.Info("vault expiry backfill complete", slog.Int("planned", inserted))
	}()

	validator := validation.New()
	sessions := services.NewSessionService(pool, hasher)
	accounts := services.NewAccountService(pool, sessions, services.NewPostgresRateLimiter(pool), policy, hasher, logger)
	addresses := httpx.NewClientAddressResolver(cfg.TrustedProxyHeader, cfg.TrustedProxies)
	// Live updates: this instance's listener on the schema's NOTIFY channel (plan section 7).
	hub := services.NewEventHub(pool, cfg.DBSchema, logger)
	go hub.Run(ctx)

	// The share-password clock: the database clock, or — e2e only — the database clock plus an
	// offset the suite controls.
	var shareClock services.ShareClock = services.DatabaseClock{}
	if cfg.TestClock {
		logger.Warn("ZARA_E2E_TEST_CLOCK is enabled: the share-password clock follows test.clockOffsetSeconds (e2e only)")
		shareClock = services.TestOffsetClock{}
	}
	shares := services.NewShareService(pool, services.NewPostgresRateLimiter(pool), hasher, shareClock, logger)

	// Single sign-on (plan sections 5 and 6.1): providers' client secrets and the handshakes' PKCE
	// verifiers are sealed under keys derived from APP_SECRET; PUBLIC_URL fixes the redirect URI.
	box := security.NewSecretBox(cfg.AppSecret)
	providers := services.NewOIDCProviderService(pool, box, cfg.OIDCAllowHTTP, logger)
	sso := services.NewSSOService(pool, providers, accounts, services.NewPostgresRateLimiter(pool), hasher, box, cfg.PublicURL, cfg.OIDCAllowHTTP, logger)
	instance := services.NewInstanceService(pool, policy)
	if cfg.PublicURL != "" {
		instance.WithSSO(providers)
	} else {
		logger.Info("PUBLIC_URL is not set: single sign-on is unavailable")
	}
	if cfg.OIDCAllowHTTP {
		logger.Warn("ZARA_DEV_OIDC_HTTP is enabled: http identity providers are accepted (development and e2e only)")
	}

	router := controllers.NewRouter(controllers.RouterDeps{
		Logger:             logger,
		Health:             controllers.NewHealthController(health, version),
		Auth:               controllers.NewAuthMiddleware(sessions, logger),
		Config:             controllers.NewConfigController(instance, logger),
		SSO:                controllers.NewSSOController(sso, addresses, logger),
		AdminOIDCProviders: controllers.NewAdminOIDCProvidersController(providers, sso.RedirectURI(), validator, logger),
		Account:            controllers.NewAuthController(accounts, validator, addresses, logger),
		AdminUsers:         controllers.NewAdminUsersController(services.NewUserAdminService(pool, logger).WithBlobs(blobStore).WithExpiry(expiryPlanner), validator, logger),
		AdminSettings:      controllers.NewAdminSettingsController(settings, validator, logger),
		AdminJobs:          controllers.NewAdminJobsController(jobService, validator, logger),
		Vaults:             controllers.NewVaultsController(services.NewVaultService(pool, settings, logger).WithBlobs(blobStore).WithExpiry(expiryPlanner), settings, hub, validator, logger).WithFiles(files),
		Share:              controllers.NewShareController(shares, hub, hasher, addresses, validator, logger).WithFiles(files),
		WebApp:             httpx.WebApp(cfg.WebDir),
	})

	server := &http.Server{
		Addr:              net.JoinHostPort("", strconv.Itoa(cfg.Port)),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	failed := make(chan error, 1)
	go func() {
		logger.Info("listening", slog.Int("port", cfg.Port))
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			failed <- err
		}
	}()

	select {
	case err := <-failed:
		logger.Error("server failed", slog.String("error", err.Error()))
		return 1
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", slog.String("error", err.Error()))
		return 1
	}
	// A run still going is cancelled; River records it as failed and another instance retries it.
	select {
	case <-migrator.Done():
		if err := jobClient.StopAndCancel(shutdownCtx); err != nil {
			logger.Warn("jobs not stopped cleanly", slog.String("error", err.Error()))
		}
	default:
	}
	return 0
}

func migrate(ctx context.Context, migrator *database.Migrator, args []string, logger *slog.Logger) int {
	action := "up"
	if len(args) > 0 {
		action = args[0]
	}
	var err error
	switch action {
	case "up":
		err = migrator.Up(ctx)
	case "reset":
		err = migrator.Reset(ctx)
	default:
		logger.Error("unknown migrate action (use up or reset)", slog.String("action", action))
		return 2
	}
	if err != nil {
		logger.Error("migration failed", slog.String("action", action), slog.String("error", err.Error()))
		return 1
	}
	logger.Info("migrations complete", slog.String("action", action))
	return 0
}

// healthcheck asks the local instance whether it is ready. The runtime image has no shell or curl.
func healthcheck() int {
	port := os.Getenv("PORT")
	if _, err := strconv.Atoi(port); err != nil {
		port = "8080"
	}
	client := &http.Client{Timeout: 3 * time.Second}
	response, err := client.Get("http://" + net.JoinHostPort("127.0.0.1", port) + "/api/v1/ready")
	if err != nil {
		fmt.Fprintln(os.Stderr, "not ready:", err)
		return 1
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "not ready: status", response.StatusCode)
		return 1
	}
	return 0
}
