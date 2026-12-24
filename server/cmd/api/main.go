// Command api runs the NexusOS HTTP API.
//
//	api              run the server
//	api healthcheck  exit 0 if the local server answers /healthz (for container
//	                 health checks in images without curl)
package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata" // branch time zones must validate on hosts without zoneinfo

	"github.com/hibiken/asynq"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/auth"
	"github.com/nexusos/nexusos/server/internal/middleware"
	"github.com/nexusos/nexusos/server/internal/modules/auditlog"
	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/catalog"
	"github.com/nexusos/nexusos/server/internal/modules/customers"
	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/modules/finance"
	"github.com/nexusos/nexusos/server/internal/modules/identity"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/modules/notifications"
	"github.com/nexusos/nexusos/server/internal/modules/onboarding"
	"github.com/nexusos/nexusos/server/internal/modules/orders"
	"github.com/nexusos/nexusos/server/internal/modules/org"
	"github.com/nexusos/nexusos/server/internal/modules/platform"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/modules/printing"
	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/modules/reports"
	"github.com/nexusos/nexusos/server/internal/modules/search"
	"github.com/nexusos/nexusos/server/internal/modules/system"
	"github.com/nexusos/nexusos/server/internal/modules/taxes"
	"github.com/nexusos/nexusos/server/internal/modules/team"
	"github.com/nexusos/nexusos/server/internal/platform/buildinfo"
	"github.com/nexusos/nexusos/server/internal/platform/config"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/platform/httpserver"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/logger"
	"github.com/nexusos/nexusos/server/internal/platform/metrics"
	"github.com/nexusos/nexusos/server/internal/platform/redisx"
	"github.com/nexusos/nexusos/server/internal/platform/storage"
	"github.com/nexusos/nexusos/server/migrations"
)

const serviceName = "nexusos-api"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fatal:", err)
		os.Exit(1)
	}
}

func run() error {
	// API timestamps are UTC (contract); pgx and time.Now otherwise use the host zone.
	time.Local = time.UTC

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := logger.New(os.Stdout, cfg.LogFormat, cfg.LogLevel).With("service", serviceName)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, cfg.DatabaseURL, cfg.DBMaxConns, serviceName, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	metrics.Default.SetService(serviceName)
	metrics.RegisterPool(func() metrics.PoolStats { return pool.Stat() })
	metrics.Serve(ctx, cfg.MetricsAddr, log)

	rdb, err := redisx.Connect(ctx, cfg.RedisURL, log)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	schemaVersion, err := migrations.LatestVersion()
	if err != nil {
		return fmt.Errorf("read embedded migrations: %w", err)
	}

	sys := system.NewHandler(
		system.Info{Name: "NexusOS", Version: buildinfo.Version, Environment: string(cfg.Env)},
		log,
		system.PostgresCheck(pool),
		system.RedisCheck(rdb),
		system.MigrationsCheck(pool, schemaVersion),
	)

	if cfg.Auth.Ephemeral {
		log.Warn("AUTH_JWT_SEED / AUTH_OTP_SECRET not set: using generated secrets; sessions and codes won't survive a restart")
	}
	tokens, err := auth.NewTokenIssuer(cfg.Auth.JWTSeed, cfg.Auth.JWTKeyID, cfg.Auth.AccessTTL)
	if err != nil {
		return err
	}
	if cfg.Auth.JWTPreviousSeed != nil {
		if err := tokens.AcceptPrevious(cfg.Auth.JWTPreviousSeed, cfg.Auth.JWTPreviousKeyID); err != nil {
			return err
		}
		log.Info("accepting access tokens of the previous signing key", "key_id", cfg.Auth.JWTPreviousKeyID)
	}
	otp, err := auth.NewOTPHasher(cfg.Auth.OTPSecret)
	if err != nil {
		return err
	}
	redisOpt, err := jobs.RedisOpt(cfg.RedisURL)
	if err != nil {
		return fmt.Errorf("REDIS_URL for jobs: %w", err)
	}
	queue := asynq.NewClient(redisOpt)
	defer func() { _ = queue.Close() }()
	inspector := asynq.NewInspector(redisOpt)
	defer func() { _ = inspector.Close() }()

	if cfg.Storage.Ephemeral {
		log.Warn("STORAGE_SIGNING_KEY not set: using a generated key; file links won't survive a restart")
	}
	store, err := storage.NewLocal(cfg.Storage.Dir)
	if err != nil {
		return err
	}

	txm := database.NewTxManager(pool)
	filesSvc := files.NewService(txm, store, storage.NewSigner(cfg.Storage.SigningKey))
	catalogSvc := catalog.NewService(txm).WithLinker(filesSvc)
	customersSvc := customers.NewService(txm)
	pricingSvc := pricing.NewService(txm)
	dataSvc := dataio.NewService(txm, filesSvc, catalogSvc, customersSvc, pricingSvc,
		dataio.QueueFrom(jobs.AsynqEnqueuer{Client: queue}))
	reportsSvc := reports.NewService(txm, dataSvc)
	dataSvc.SetReportExporter(reportsSvc)
	notifSvc := notifications.NewService(txm, nil, events.NewRedisBus(rdb), log)
	accessLoader := access.NewLoader(txm, rdb)
	identitySvc := identity.NewService(identity.Deps{Tx: txm, Redis: rdb, Tokens: tokens, OTP: otp,
		Jobs: jobs.AsynqEnqueuer{Client: queue}, Log: log, Policy: identity.DefaultPolicy(), Access: accessLoader})

	requirePerm := func(key string) func(http.Handler) http.Handler { return middleware.RequirePermission(key, log) }
	// R8: only signed-off GST rules run in production.
	taxesSvc := taxes.NewService(txm, cfg.Env == config.EnvProduction)
	billingSvc := billing.NewService(txm, taxesSvc, pricingSvc)
	platformHandler := platform.NewHandler(platform.NewService(platform.Deps{
		Tx: txm, Pool: pool, Redis: rdb, Inspector: inspector, Log: log, StartedAt: time.Now().UTC(),
	}), log, requirePerm)
	router := httpserver.NewRouter(httpserver.Deps{
		Log:            log,
		AllowedOrigins: cfg.CORSAllowedOrigins,
		TrustedProxies: cfg.TrustedProxies,
		RequestTimeout: cfg.RequestTimeout,
		System:         sys,
		Pool:           pool,
		Tokens:         tokens,
		Revoked: func(ctx context.Context, c auth.AccessClaims) (bool, error) {
			return identitySvc.IsSessionRevoked(ctx, c.SessionID)
		},
		Access:   accessLoader,
		Identity: identity.NewHandler(identitySvc, log, cfg.Auth.CookieSecure),
		Tenant: []httpserver.TenantModule{
			org.NewHandler(org.NewService(txm), log, requirePerm),
			onboarding.NewHandler(onboarding.NewService(txm, accessLoader), log, requirePerm),
			team.NewHandler(team.NewService(team.Deps{Tx: txm, Access: accessLoader, Jobs: jobs.AsynqEnqueuer{Client: queue},
				Log: log, AppBaseURL: cfg.AppBaseURL, Policy: team.DefaultPolicy()}), log, requirePerm),
			catalog.NewHandler(catalogSvc, log, requirePerm),
			customers.NewHandler(customersSvc, log, requirePerm),
			pricing.NewHandler(pricingSvc, log, requirePerm),
			inventory.NewHandler(inventory.NewService(txm), log, requirePerm),
			files.NewHandler(filesSvc, log),
			dataio.NewHandler(dataSvc, log),
			taxes.NewHandler(taxesSvc, log, requirePerm),
			billing.NewHandler(billingSvc, log, requirePerm,
				middleware.Idempotency(pool, 24*time.Hour, log)),
			orders.NewHandler(orders.NewService(txm, billingSvc), log, requirePerm,
				middleware.Idempotency(pool, 24*time.Hour, log)),
			receivables.NewHandler(receivables.NewService(txm), log, requirePerm),
			finance.NewHandler(finance.NewService(txm, jobs.AsynqEnqueuer{Client: queue}), log, requirePerm),
			reports.NewHandler(reportsSvc, log, requirePerm),
			notifications.NewHandler(notifSvc, log),
			search.NewHandler(search.NewService(txm), log),
			printing.NewHandler(printing.NewService(txm), log, requirePerm),
			auditlog.NewHandler(auditlog.NewService(txm), log, requirePerm),
			platformHandler,
		},
		Platform: []httpserver.PlatformModule{platformHandler},
	})

	log.Info("starting", "version", buildinfo.Version, "commit", buildinfo.Commit,
		"env", cfg.Env, "expected_schema_version", schemaVersion)

	serveErr := httpserver.Run(ctx, cfg.HTTPAddr, router, cfg.ShutdownTimeout, log)

	log.Info("stopped")
	return serveErr
}

func healthcheck() int {
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	}
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get("http://" + addr + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}
