// Command migrate applies the embedded SQL migrations.
//
//	migrate up            apply all pending migrations
//	migrate down N        roll back N migrations (N required, to avoid accidents)
//	migrate version       print the current version
//	migrate force V       mark version V as clean after fixing a failed migration
//
// It connects with MIGRATE_DATABASE_URL (the schema owner), never the app role.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/migrations"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "migrate:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: migrate up | down N | version | force V")
	}
	dbURL := os.Getenv("MIGRATE_DATABASE_URL")
	if dbURL == "" {
		return errors.New("MIGRATE_DATABASE_URL is required")
	}

	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, toPgx5URL(dbURL))
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _, _ = m.Close() }()

	switch args[0] {
	case "up":
		err = m.Up()
		if errors.Is(err, migrate.ErrNoChange) {
			fmt.Println("no pending migrations")
			err = nil
		}
		if err == nil {
			err = syncPermissions(dbURL)
		}
	case "down":
		n, perr := positiveArg(args)
		if perr != nil {
			return perr
		}
		err = m.Steps(-n)
	case "force":
		v, perr := positiveArg(args)
		if perr != nil {
			return perr
		}
		err = m.Force(v)
	case "version":
		v, dirty, verr := m.Version()
		if errors.Is(verr, migrate.ErrNilVersion) {
			fmt.Println("no migrations applied")
			return nil
		}
		if verr != nil {
			return verr
		}
		fmt.Printf("version %d (dirty: %t)\n", v, dirty)
		return nil
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
	if err != nil {
		return err
	}

	v, dirty, err := m.Version()
	if err != nil && !errors.Is(err, migrate.ErrNilVersion) {
		return err
	}
	fmt.Printf("ok: version %d (dirty: %t)\n", v, dirty)
	return nil
}

func positiveArg(args []string) (int, error) {
	if len(args) < 2 {
		return 0, fmt.Errorf("%s requires a number", args[0])
	}
	n, err := strconv.Atoi(args[1])
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%s: %q is not a positive integer", args[0], args[1])
	}
	return n, nil
}

// toPgx5URL switches postgres:// URLs to the scheme the pgx/v5 driver registers.
func toPgx5URL(u string) string {
	for _, p := range []string{"postgresql://", "postgres://"} {
		if strings.HasPrefix(u, p) {
			return "pgx5://" + strings.TrimPrefix(u, p)
		}
	}
	return u
}

// syncPermissions upserts the permission catalogue after the schema is current.
func syncPermissions(dbURL string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dbURL)
	if err != nil {
		return fmt.Errorf("permissions sync: connect: %w", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	added, err := permissions.Sync(ctx, conn)
	if err != nil {
		return fmt.Errorf("permissions sync: %w", err)
	}
	fmt.Printf("permissions synced (%d in catalogue, %d new)\n", len(permissions.All()), len(added))
	return nil
}
