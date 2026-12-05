package system

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// Checker is a single readiness dependency.
type Checker interface {
	Name() string
	Check(ctx context.Context) error
}

type CheckFunc struct {
	CheckName string
	Fn        func(ctx context.Context) error
}

func (c CheckFunc) Name() string                    { return c.CheckName }
func (c CheckFunc) Check(ctx context.Context) error { return c.Fn(ctx) }

// PostgresCheck pings the pool.
func PostgresCheck(pool *pgxpool.Pool) Checker {
	return CheckFunc{CheckName: "postgres", Fn: pool.Ping}
}

// RedisCheck pings Redis.
func RedisCheck(client *redis.Client) Checker {
	return CheckFunc{CheckName: "redis", Fn: func(ctx context.Context) error {
		return client.Ping(ctx).Err()
	}}
}

// MigrationsCheck verifies the database schema is at the version this binary
// was built for and is not left dirty by a failed migration.
func MigrationsCheck(pool *pgxpool.Pool, expected uint) Checker {
	return CheckFunc{CheckName: "migrations", Fn: func(ctx context.Context) error {
		var version int64
		var dirty bool
		err := pool.QueryRow(ctx, "SELECT version, dirty FROM schema_migrations LIMIT 1").Scan(&version, &dirty)
		if errors.Is(err, pgx.ErrNoRows) {
			return errors.New("no migrations applied")
		}
		if err != nil {
			return err
		}
		if dirty {
			return fmt.Errorf("schema version %d is dirty", version)
		}
		if version < 0 || uint(version) != expected {
			return fmt.Errorf("schema version %d, expected %d", version, expected)
		}
		return nil
	}}
}
