//go:build integration

// Package integration runs tests against real PostgreSQL and Redis.
//
// Start the dependencies once with `docker compose up -d postgres redis`, then:
//
//	go test -tags=integration ./tests/...
//
// Each run creates a throwaway database (nexusos_it_<random>) on the server
// and drops it afterwards, so it never touches the development database.
// Override the server with IT_POSTGRES_URL (schema-owner credentials) and
// IT_REDIS_URL.
package integration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/migrations"
)

const (
	defaultPostgresURL = "postgres://nexus_owner:nexus_owner_local@localhost:5432/nexusos?sslmode=disable"
	defaultRedisURL    = "redis://localhost:6379/15" // DB 15: kept apart from local dev data
	appRole            = "nexus_api_it"
	appRolePassword    = "nexus_api_it_pw"
)

// env holds connection strings shared by all tests in the package.
var env struct {
	ownerURL string // schema owner on the throwaway database (runs migrations)
	appURL   string // member of nexus_app, like the real API
	redisURL string
}

func TestMain(m *testing.M) {
	code, err := setup(m)
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration setup failed:", err)
		fmt.Fprintln(os.Stderr, "hint: start dependencies with `docker compose up -d postgres redis`")
		os.Exit(1)
	}
	os.Exit(code)
}

func setup(m *testing.M) (code int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	serverURL := getenv("IT_POSTGRES_URL", defaultPostgresURL)
	env.redisURL = getenv("IT_REDIS_URL", defaultRedisURL)

	admin, err := pgx.Connect(ctx, serverURL)
	if err != nil {
		return 0, fmt.Errorf("connect to postgres: %w", err)
	}
	defer func() { _ = admin.Close(context.Background()) }()

	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	dbName := "nexusos_it_" + hex.EncodeToString(suffix)
	if _, err := admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{dbName}.Sanitize()); err != nil {
		return 0, fmt.Errorf("create test database: %w", err)
	}
	defer func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer dropCancel()
		if _, dropErr := admin.Exec(dropCtx, "DROP DATABASE "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)"); dropErr != nil {
			err = errors.Join(err, fmt.Errorf("drop test database: %w", dropErr))
		}
	}()

	env.ownerURL, err = withDatabase(serverURL, dbName, nil)
	if err != nil {
		return 0, err
	}
	if err := migrateUp(); err != nil {
		return 0, fmt.Errorf("migrate up: %w", err)
	}
	if err := syncPermissions(ctx); err != nil {
		return 0, fmt.Errorf("sync permissions: %w", err)
	}

	// Roles are cluster-wide: create the test login role once and reuse it.
	if _, err := admin.Exec(ctx, fmt.Sprintf(`DO $$ BEGIN
		IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '%s') THEN
			CREATE ROLE %s LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '%s' IN ROLE nexus_app;
		END IF; END $$`, appRole, appRole, appRolePassword)); err != nil {
		return 0, fmt.Errorf("create app role: %w", err)
	}
	if _, err := admin.Exec(ctx, "GRANT CONNECT ON DATABASE "+pgx.Identifier{dbName}.Sanitize()+" TO nexus_app"); err != nil {
		return 0, err
	}
	env.appURL, err = withDatabase(serverURL, dbName, url.UserPassword(appRole, appRolePassword))
	if err != nil {
		return 0, err
	}

	return m.Run(), nil
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// withDatabase returns serverURL pointing at dbName, optionally with other credentials.
func withDatabase(serverURL, dbName string, user *url.Userinfo) (string, error) {
	u, err := url.Parse(serverURL)
	if err != nil {
		return "", err
	}
	u.Path = "/" + dbName
	if user != nil {
		u.User = user
	}
	return u.String(), nil
}

func newMigrator() (*migrate.Migrate, error) {
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(env.ownerURL)
	if err != nil {
		return nil, err
	}
	u.Scheme = "pgx5"
	return migrate.NewWithSourceInstance("iofs", src, u.String())
}

func migrateUp() error {
	m, err := newMigrator()
	if err != nil {
		return err
	}
	defer func() { _, _ = m.Close() }()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

func pool(t *testing.T, connURL string, maxConns int32) *pgxpool.Pool {
	t.Helper()
	cfg, err := pgxpool.ParseConfig(connURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = maxConns
	p, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

func testCtx(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func discardLogger() *slog.Logger {
	if os.Getenv("IT_LOG") != "" {
		return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	}
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

// syncPermissions mirrors what `migrate up` does after migrating.
func syncPermissions(ctx context.Context) error {
	conn, err := pgx.Connect(ctx, env.ownerURL)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = permissions.Sync(ctx, conn)
	return err
}
