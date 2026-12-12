// Command scheduler enqueues periodic maintenance tasks. Run one replica;
// tasks are also enqueued as unique, so an accidental second replica doesn't
// double the work.
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/hibiken/asynq"

	"github.com/nexusos/nexusos/server/internal/platform/config"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/platform/logger"
)

const serviceName = "nexusos-scheduler"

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

	redisOpt, err := jobs.RedisOpt(cfg.RedisURL)
	if err != nil {
		return err
	}

	s := asynq.NewScheduler(redisOpt, &asynq.SchedulerOpts{
		Location: time.UTC,
		LogLevel: asynq.WarnLevel,
		PostEnqueueFunc: func(info *asynq.TaskInfo, err error) {
			if err != nil && err != asynq.ErrDuplicateTask {
				log.Error("enqueue periodic task", "error", err)
			}
		},
	})
	periodic := []struct {
		spec   string
		task   string
		unique time.Duration
	}{
		{"@every 1h", jobs.TypeMaintenanceAuthCleanup, 30 * time.Minute},
		{"@every 24h", jobs.TypeMaintenanceAuditParts, 30 * time.Minute},
		{"@every 5m", jobs.TypeOrdersReservationExpiry, 4 * time.Minute},
		{"@every 15m", jobs.TypeQuotationsExpiry, 10 * time.Minute},
		{"@every 15s", jobs.TypeOutboxDispatch, 10 * time.Second},
	}
	for _, p := range periodic {
		if _, err := s.Register(p.spec, asynq.NewTask(p.task, nil),
			asynq.Queue(jobs.QueueBulk), asynq.Unique(p.unique), asynq.MaxRetry(3)); err != nil {
			return fmt.Errorf("register %s: %w", p.task, err)
		}
	}

	// Ensure audit partitions now rather than up to a day after a deploy.
	client := asynq.NewClient(redisOpt)
	if _, err := client.Enqueue(asynq.NewTask(jobs.TypeMaintenanceAuditParts, nil),
		asynq.Queue(jobs.QueueBulk), asynq.Unique(30*time.Minute)); err != nil && err != asynq.ErrDuplicateTask {
		log.Warn("initial audit partition task", "error", err)
	}
	_ = client.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	log.Info("starting", "tasks", len(periodic))
	if err := s.Start(); err != nil {
		return err
	}
	<-ctx.Done()
	s.Shutdown()
	log.Info("stopped")
	return nil
}
