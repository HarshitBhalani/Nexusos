package platform

import (
	"context"
	"errors"
	"runtime"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type HealthCheck struct {
	Status    string         `json:"status"`
	LatencyMS int64          `json:"latency_ms"`
	Details   map[string]any `json:"details,omitempty"`
}

type QueueStat struct {
	Queue     string `json:"queue"`
	Pending   int    `json:"pending"`
	Active    int    `json:"active"`
	Scheduled int    `json:"scheduled"`
	Retry     int    `json:"retry"`
	Archived  int    `json:"archived"`
	Paused    bool   `json:"paused"`
}

type HealthReport struct {
	Status        string         `json:"status"`
	CheckedAt     time.Time      `json:"checked_at"`
	UptimeSeconds int64          `json:"uptime_seconds"`
	Database      HealthCheck    `json:"database"`
	Redis         HealthCheck    `json:"redis"`
	Queues        []QueueStat    `json:"queues,omitempty"`
	Runtime       map[string]any `json:"runtime"`
}

// Health inspects Postgres, Redis, optional Asynq queue depths, and Go runtime stats.
func (s *Service) Health(ctx context.Context) HealthReport {
	now := time.Now().UTC()
	report := HealthReport{
		Status:        "healthy",
		CheckedAt:     now,
		UptimeSeconds: max(int64(now.Sub(s.startedAt).Seconds()), 0),
	}

	// Database probe
	dbStart := time.Now()
	dbDetails := map[string]any{}
	if s.pool == nil {
		report.Database = HealthCheck{Status: "unavailable"}
		report.Status = "degraded"
	} else {
		pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		var one int
		err := s.pool.QueryRow(pctx, `SELECT 1`).Scan(&one)
		lat := time.Since(dbStart).Milliseconds()
		if err != nil {
			report.Database = HealthCheck{Status: "unavailable", LatencyMS: lat}
			report.Status = "degraded"
		} else {
			var ver int64
			var dirty bool
			if err := s.pool.QueryRow(pctx, `SELECT version, dirty FROM schema_migrations`).Scan(&ver, &dirty); err == nil {
				dbDetails["schema_version"] = ver
				dbDetails["schema_dirty"] = dirty
			}
			// Counts run in the admin's platform scope: on the bare pool RLS
			// hides every tenant and grant, which read as a silent 0.
			var tenantsTotal, tenantsSuspended, activeGrants int64
			countErr := errors.New("no platform admin in context")
			if userID, err := callerUserID(ctx); err == nil {
				countErr = s.tx.WithScopeTx(pctx, uuid.Nil, userID, func(tx pgx.Tx) error {
					if err := tx.QueryRow(pctx, `SELECT count(*), count(*) FILTER (WHERE status = 'suspended') FROM tenants`).
						Scan(&tenantsTotal, &tenantsSuspended); err != nil {
						return err
					}
					return tx.QueryRow(pctx, `SELECT count(*) FROM support_access_grants
						WHERE status = 'approved' AND revoked_at IS NULL AND expires_at > now()`).Scan(&activeGrants)
				})
			}
			if countErr != nil {
				s.log.Error("platform health counts", "error", countErr)
				dbDetails["counts_error"] = "Tenant and support-grant counts are unavailable."
				report.Status = "degraded"
			}
			st := s.pool.Stat()
			dbDetails["pool_total_conns"] = st.TotalConns()
			dbDetails["pool_idle_conns"] = st.IdleConns()
			dbDetails["pool_acquired_conns"] = st.AcquiredConns()
			dbDetails["tenants_total"] = tenantsTotal
			dbDetails["tenants_suspended"] = tenantsSuspended
			dbDetails["active_support_grants"] = activeGrants
			report.Database = HealthCheck{Status: "ok", LatencyMS: lat, Details: dbDetails}
		}
	}

	// Redis probe
	rStart := time.Now()
	if s.rdb == nil {
		report.Redis = HealthCheck{Status: "unavailable"}
		report.Status = "degraded"
	} else {
		rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		err := s.rdb.Ping(rctx).Err()
		lat := time.Since(rStart).Milliseconds()
		if err != nil {
			report.Redis = HealthCheck{Status: "unavailable", LatencyMS: lat}
			report.Status = "degraded"
		} else {
			details := map[string]any{}
			if dbSize, err := s.rdb.DBSize(rctx).Result(); err == nil {
				details["db_size"] = dbSize
			}
			report.Redis = HealthCheck{Status: "ok", LatencyMS: lat, Details: details}
		}
	}

	// Asynq queue metrics (optional if wired)
	if s.inspector != nil {
		if qNames, err := s.inspector.Queues(); err == nil {
			for _, q := range qNames {
				if info, err := s.inspector.GetQueueInfo(q); err == nil {
					report.Queues = append(report.Queues, QueueStat{
						Queue:     info.Queue,
						Pending:   info.Pending,
						Active:    info.Active,
						Scheduled: info.Scheduled,
						Retry:     info.Retry,
						Archived:  info.Archived,
						Paused:    info.Paused,
					})
				}
			}
		}
	}

	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	report.Runtime = map[string]any{
		"goroutines":       runtime.NumGoroutine(),
		"heap_alloc_bytes": mem.HeapAlloc,
		"sys_bytes":        mem.Sys,
		"go_version":       runtime.Version(),
	}
	return report
}
