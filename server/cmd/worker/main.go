// Command worker processes background tasks (email, maintenance, imports,
// exports).
//
// It connects to Postgres twice: as a role in nexus_platform (DATABASE_URL)
// for maintenance, and as a role in nexus_app (TENANT_DATABASE_URL) for
// tenant data jobs, which then run under row-level security exactly like the
// API, as the user who requested them.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/modules/catalog"
	"github.com/nexusos/nexusos/server/internal/modules/customers"
	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/modules/finance"
	"github.com/nexusos/nexusos/server/internal/modules/notifications"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/modules/reports"
	"github.com/nexusos/nexusos/server/internal/platform/config"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/events"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/logger"
	"github.com/nexusos/nexusos/server/internal/platform/mailer"
	"github.com/nexusos/nexusos/server/internal/platform/metrics"
	"github.com/nexusos/nexusos/server/internal/platform/redisx"
	"github.com/nexusos/nexusos/server/internal/platform/storage"
)

const serviceName = "nexusos-worker"

func main() {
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

	pool, err := database.Connect(ctx, cfg.DatabaseURL, 4, serviceName, log)
	if err != nil {
		return err
	}
	defer pool.Close()
	metrics.Default.SetService(serviceName)
	metrics.RegisterPool(func() metrics.PoolStats { return pool.Stat() })
	metrics.Serve(ctx, cfg.MetricsAddr, log)

	redisOpt, err := jobs.RedisOpt(cfg.RedisURL)
	if err != nil {
		return err
	}
	rdb, err := redisx.Connect(ctx, cfg.RedisURL, log)
	if err != nil {
		return err
	}
	defer func() { _ = rdb.Close() }()

	var sender mailer.Sender
	switch cfg.Mail.Driver {
	case "log":
		sender = mailer.LogSender{Log: log}
	default:
		sender = mailer.SMTPSender{Host: cfg.Mail.SMTPHost, Port: cfg.Mail.SMTPPort,
			Username: cfg.Mail.SMTPUsername, Password: cfg.Mail.SMTPPassword, From: cfg.Mail.From}
	}

	srv := asynq.NewServer(redisOpt, asynq.Config{
		Concurrency: 10,
		Queues:      map[string]int{jobs.QueueCritical: 6, jobs.QueueDefault: 3, jobs.QueueBulk: 1},
		LogLevel:    asynq.WarnLevel,
		ErrorHandler: asynq.ErrorHandlerFunc(func(ctx context.Context, t *asynq.Task, err error) {
			log.ErrorContext(ctx, "task failed", "type", t.Type(), "error", err)
			metrics.JobFailed(t.Type())
		}),
	})

	mux := asynq.NewServeMux()
	mux.HandleFunc(jobs.TypeEmailSend, func(ctx context.Context, t *asynq.Task) error {
		var e jobs.Email
		if err := json.Unmarshal(t.Payload(), &e); err != nil {
			return fmt.Errorf("decode payload: %w: %w", err, asynq.SkipRetry)
		}
		msg, err := mailer.Render(e.Template, e.To, e.Data)
		if err != nil {
			return fmt.Errorf("%w: %w", err, asynq.SkipRetry)
		}
		return sender.Send(ctx, msg)
	})
	mux.HandleFunc(jobs.TypeMaintenanceAuthCleanup, func(ctx context.Context, _ *asynq.Task) error {
		return authCleanup(ctx, pool, log)
	})
	mux.HandleFunc(jobs.TypeMaintenanceAuditParts, func(ctx context.Context, _ *asynq.Task) error {
		var created int
		if err := pool.QueryRow(ctx, `SELECT audit_logs_ensure_partitions(3)`).Scan(&created); err != nil {
			return err
		}
		log.InfoContext(ctx, "audit partitions ensured", "created", created)
		return nil
	})

	mux.HandleFunc(jobs.TypeOrdersReservationExpiry, func(ctx context.Context, _ *asynq.Task) error {
		return runExpiryJob(ctx, pool, log, `SELECT expire_stock_reservations(1000)`, "stock reservations expired")
	})
	mux.HandleFunc(jobs.TypeQuotationsExpiry, func(ctx context.Context, _ *asynq.Task) error {
		return runExpiryJob(ctx, pool, log, `SELECT expire_quotations(1000)`, "quotations expired")
	})

	if err := registerDataTasks(ctx, cfg, pool, rdb, mux, log); err != nil {
		return err
	}

	log.Info("starting", "mail_driver", cfg.Mail.Driver)
	if err := srv.Start(mux); err != nil {
		return err
	}
	<-ctx.Done()
	srv.Shutdown()
	log.Info("stopped")
	return nil
}

// runExpiryJob drains a PL/pgSQL expiry batch function up to 50×1000 rows per run.
func runExpiryJob(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger, query, label string) error {
	total := 0
	for range 50 {
		var n int
		if err := pool.QueryRow(ctx, query).Scan(&n); err != nil {
			return err
		}
		total += n
		if n < 1000 {
			break
		}
	}
	if total > 0 {
		log.InfoContext(ctx, label, "count", total)
	}
	return nil
}

// authCleanup deletes expired authentication rows. Used refresh tokens are
// kept for a week so reuse of a stolen token is still detected.
func authCleanup(ctx context.Context, pool *pgxpool.Pool, log *slog.Logger) error {
	statements := []struct{ name, sql string }{
		{"pending_registrations", `DELETE FROM pending_registrations
			WHERE expires_at < now() - interval '1 day' OR consumed_at < now() - interval '1 day'`},
		{"otp_codes", `DELETE FROM otp_codes WHERE expires_at < now() - interval '1 day'`},
		{"refresh_tokens", `DELETE FROM refresh_tokens
			WHERE expires_at < now() OR used_at < now() - interval '7 days'`},
		{"sessions", `DELETE FROM sessions
			WHERE absolute_expires_at < now() OR revoked_at < now() - interval '30 days'`},
		{"idempotency_keys", `DELETE FROM idempotency_keys WHERE expires_at < now()`},
	}
	var errs []error
	for _, s := range statements {
		tag, err := pool.Exec(ctx, s.sql)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.name, err))
			continue
		}
		if n := tag.RowsAffected(); n > 0 {
			log.InfoContext(ctx, "auth cleanup", "table", s.name, "deleted", n)
		}
	}
	return errors.Join(errs...)
}

// registerDataTasks wires import/export tasks. TENANT_DATABASE_URL is
// required: an unhandled task would be retried and archived, leaving its job
// stuck.
func registerDataTasks(ctx context.Context, cfg config.Config, platformPool *pgxpool.Pool, rdb *redis.Client, mux *asynq.ServeMux, log *slog.Logger) error {
	if cfg.TenantDatabaseURL == "" {
		return errors.New("TENANT_DATABASE_URL is required: a login role in nexus_app for import and export jobs")
	}
	pool, err := database.Connect(ctx, cfg.TenantDatabaseURL, 4, serviceName+"-tenant", log)
	if err != nil {
		return err
	}
	// The pool lives as long as the process.
	store, err := storage.NewLocal(cfg.Storage.Dir)
	if err != nil {
		return err
	}
	txm := database.NewTxManager(pool)
	filesSvc := files.NewService(txm, store, storage.NewSigner(cfg.Storage.SigningKey))
	svc := dataio.NewService(txm, filesSvc, catalog.NewService(txm), customers.NewService(txm),
		pricing.NewService(txm), nil)
	svc.SetReportExporter(reports.NewService(txm, svc))
	svc.Register(mux, log)
	finance.NewService(txm, nil).Register(mux, log)

	var pushSender notifications.PushSender = notifications.NoopPushSender{}
	if cfg.FCM.CredentialsFile != "" {
		raw, err := os.ReadFile(cfg.FCM.CredentialsFile)
		if err != nil {
			return fmt.Errorf("read FCM credentials: %w", err)
		}
		sa, key, err := notifications.ParseServiceAccount(raw)
		if err != nil {
			return err
		}
		project := cfg.FCM.ProjectID
		if project == "" {
			project = sa.ProjectID
		}
		tokens := &notifications.ServiceAccountTokens{Account: sa, Key: key}
		pushSender = &notifications.FCMSender{ProjectID: project, Endpoint: cfg.FCM.Endpoint, AccessToken: tokens.Token}
		log.Info("push delivery enabled", "project", project)
	} else if cfg.FCM.ProjectID != "" || cfg.FCM.Endpoint != "" {
		tok := cfg.FCM.AccessToken
		pushSender = &notifications.FCMSender{
			ProjectID:   cfg.FCM.ProjectID,
			Endpoint:    cfg.FCM.Endpoint,
			AccessToken: func(context.Context) (string, error) { return tok, nil },
		}
		log.Warn("push uses a fixed FCM_ACCESS_TOKEN; set FCM_CREDENTIALS_FILE for real delivery")
	}
	notifSvc := notifications.NewService(txm, platformPool, events.NewRedisBus(rdb), log,
		notifications.WithPushSender(pushSender))
	mux.HandleFunc(jobs.TypeOutboxDispatch, func(ctx context.Context, _ *asynq.Task) error {
		n, err := notifSvc.DispatchOutbox(ctx, 100)
		if n > 0 {
			log.InfoContext(ctx, "outbox dispatched", "count", n)
		}
		return err
	})
	log.Info("data tasks enabled", "storage_dir", store.Dir)
	return nil
}
