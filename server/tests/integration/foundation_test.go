//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/redis/go-redis/v9"

	"github.com/nexusos/nexusos/server/internal/modules/system"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/httpserver"
	"github.com/nexusos/nexusos/server/internal/platform/redisx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
	"github.com/nexusos/nexusos/server/migrations"
)

func TestMigrationsAtLatestVersion(t *testing.T) {
	ctx := testCtx(t)
	want, err := migrations.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	var got int64
	var dirty bool
	if err := pool(t, env.ownerURL, 1).QueryRow(ctx,
		"SELECT version, dirty FROM schema_migrations").Scan(&got, &dirty); err != nil {
		t.Fatal(err)
	}
	if uint(got) != want || dirty {
		t.Fatalf("schema version %d dirty=%t, want %d", got, dirty, want)
	}
}

func TestMigrationsRoundTrip(t *testing.T) {
	m, err := newMigrator()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.Close() }()

	if err := m.Down(); err != nil {
		t.Fatalf("down: %v", err)
	}
	if err := m.Up(); err != nil {
		t.Fatalf("up after down: %v", err)
	}
	if err := syncPermissions(testCtx(t)); err != nil {
		t.Fatalf("sync permissions: %v", err)
	}
}

// pgCode returns the SQLSTATE of err, or "".
func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func TestAppRolePrivileges(t *testing.T) {
	ctx := testCtx(t)
	app := pool(t, env.appURL, 2)

	id := uuid.Must(uuid.NewV7())
	if _, err := app.Exec(ctx,
		`INSERT INTO audit_logs (id, actor_type, action, entity_type) VALUES ($1, 'system', 'test.insert', 'test')`, id); err != nil {
		t.Fatalf("app role must be able to insert audit logs: %v", err)
	}

	const insufficientPrivilege = "42501"
	denied := map[string]string{
		"update audit_logs":        `UPDATE audit_logs SET reason = 'tampered'`,
		"delete audit_logs":        `DELETE FROM audit_logs`,
		"delete outbox_events":     `DELETE FROM outbox_events`,
		"create table":             `CREATE TABLE should_fail (id int)`,
		"run partition function":   `SELECT audit_logs_ensure_partitions(1)`,
		"write schema_migrations":  `UPDATE schema_migrations SET dirty = true`,
		"update stock_movements":   `UPDATE stock_movements SET qty = 1`,
		"delete stock_movements":   `DELETE FROM stock_movements`,
		"delete invoices":          `DELETE FROM invoices`,
		"update invoice_items":     `UPDATE invoice_items SET qty = 1`,
		"delete payments":          `DELETE FROM payments`,
		"update allocations":       `UPDATE payment_allocations SET amount = 1`,
		"update ledger_entries":    `UPDATE ledger_entries SET debit = 0`,
		"delete ledger_entries":    `DELETE FROM ledger_entries`,
		"delete credit_notes":      `DELETE FROM credit_notes`,
		"update credit_notes":      `UPDATE credit_notes SET grand_total = 0`,
		"update credit_note_items": `UPDATE credit_note_items SET qty = 1`,
		"delete refunds":           `DELETE FROM refunds`,
		"delete pos_sessions":      `DELETE FROM pos_sessions`,
	}
	for name, stmt := range denied {
		t.Run(name, func(t *testing.T) {
			_, err := app.Exec(ctx, stmt)
			if pgCode(err) != insufficientPrivilege {
				t.Fatalf("expected permission denied (42501), got %v", err)
			}
		})
	}
}

func TestAuditPartitionsExist(t *testing.T) {
	ctx := testCtx(t)
	owner := pool(t, env.ownerURL, 1)
	for i := 0; i <= 3; i++ {
		month := time.Now().UTC().AddDate(0, i, 0)
		name := fmt.Sprintf("audit_logs_%s", month.Format("2006_01"))
		var exists bool
		if err := owner.QueryRow(ctx, "SELECT to_regclass($1) IS NOT NULL", name).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if !exists {
			t.Errorf("partition %s missing", name)
		}
	}
	var created int
	if err := owner.QueryRow(ctx, "SELECT audit_logs_ensure_partitions(3)").Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != 0 {
		t.Errorf("ensure_partitions must be idempotent, created %d", created)
	}
}

func TestIdempotencyKeyUniqueWithNullScope(t *testing.T) {
	ctx := testCtx(t)
	app := pool(t, env.appURL, 1)
	insert := `INSERT INTO idempotency_keys (id, idem_key, route, request_hash, status, expires_at)
	           VALUES ($1, 'registration-key-1', 'POST /auth/register', '\x00', 'in_progress', now() + interval '1 day')`
	if _, err := app.Exec(ctx, insert, uuid.New()); err != nil {
		t.Fatal(err)
	}
	_, err := app.Exec(ctx, insert, uuid.New())
	if pgCode(err) != "23505" {
		t.Fatalf("expected unique violation for same key with NULL tenant/user, got %v", err)
	}
}

func TestTenantContextIsTransactionScoped(t *testing.T) {
	ctx := testCtx(t)
	// One connection, so the second query is guaranteed to reuse it.
	p := pool(t, env.appURL, 1)
	txm := database.NewTxManager(p)

	tenantID, userID := uuid.New(), uuid.New()
	tctx := tenancy.With(ctx, tenancy.Context{TenantID: tenantID, UserID: userID})

	var gotTenant, gotUser uuid.UUID
	err := txm.WithTenantTx(tctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT app_current_tenant(), app_current_user()").Scan(&gotTenant, &gotUser)
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotTenant != tenantID || gotUser != userID {
		t.Fatalf("in tx: got tenant %s user %s", gotTenant, gotUser)
	}

	var after *uuid.UUID
	if err := p.QueryRow(ctx, "SELECT app_current_tenant()").Scan(&after); err != nil {
		t.Fatalf("app_current_tenant() after tx must not error: %v", err)
	}
	if after != nil {
		t.Fatalf("tenant context leaked to the pooled connection: %s", after)
	}
}

func TestWithTenantTxRequiresTenant(t *testing.T) {
	txm := database.NewTxManager(pool(t, env.appURL, 1))
	called := false
	err := txm.WithTenantTx(testCtx(t), func(pgx.Tx) error { called = true; return nil })
	if err == nil || called {
		t.Fatalf("expected error without tenant context, got err=%v called=%t", err, called)
	}
}

func TestReadinessEndToEnd(t *testing.T) {
	ctx := testCtx(t)
	log := discardLogger()
	p := pool(t, env.appURL, 2)
	rdb, err := redisx.Connect(ctx, env.redisURL, log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rdb.Close() })

	expected, err := migrations.LatestVersion()
	if err != nil {
		t.Fatal(err)
	}
	newServerWith := func(redisClient *redis.Client, schemaVersion uint) *httptest.Server {
		sys := system.NewHandler(system.Info{Name: "NexusOS", Version: "test", Environment: "test"}, log,
			system.PostgresCheck(p), system.RedisCheck(redisClient), system.MigrationsCheck(p, schemaVersion))
		srv := httptest.NewServer(httpserver.NewRouter(httpserver.Deps{
			Log: log, RequestTimeout: 5 * time.Second, System: sys,
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	newServer := func(schemaVersion uint) *httptest.Server { return newServerWith(rdb, schemaVersion) }

	t.Run("ready", func(t *testing.T) {
		status, body := getJSON(t, newServer(expected).URL+"/readyz")
		if status != http.StatusOK {
			t.Fatalf("status %d: %v", status, body)
		}
	})

	t.Run("schema behind binary", func(t *testing.T) {
		status, body := getJSON(t, newServer(expected+1).URL+"/readyz")
		checks := body["error"].(map[string]any)["details"].(map[string]any)["checks"].(map[string]any)
		if status != http.StatusServiceUnavailable || checks["migrations"] != "unavailable" {
			t.Fatalf("status %d checks %v", status, checks)
		}
	})

	t.Run("redis down", func(t *testing.T) {
		// Port 1 on loopback: nothing listens there, so every ping fails fast.
		deadRedis := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 500 * time.Millisecond})
		t.Cleanup(func() { _ = deadRedis.Close() })
		srv := newServerWith(deadRedis, expected)

		status, body := getJSON(t, srv.URL+"/readyz")
		checks := body["error"].(map[string]any)["details"].(map[string]any)["checks"].(map[string]any)
		if status != http.StatusServiceUnavailable || checks["redis"] != "unavailable" || checks["postgres"] != "ok" {
			t.Fatalf("status %d checks %v", status, checks)
		}
		// Liveness must stay green while a dependency is down.
		if status, _ := getJSON(t, srv.URL+"/healthz"); status != http.StatusOK {
			t.Fatalf("healthz status %d", status)
		}
	})
}

func getJSON(t *testing.T, u string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(u) //nolint:noctx // test helper
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.Header.Get("X-Request-ID") == "" {
		t.Error("missing X-Request-ID header")
	}
	return resp.StatusCode, body
}
