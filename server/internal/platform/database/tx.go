package database

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// maxAttempts bounds retries of serialization failures and deadlocks.
const maxAttempts = 3

// TxManager runs functions inside database transactions.
type TxManager struct {
	pool *pgxpool.Pool
}

func NewTxManager(pool *pgxpool.Pool) *TxManager { return &TxManager{pool: pool} }

// WithTx runs fn in a READ COMMITTED transaction. fn may be invoked more than
// once if Postgres reports a serialization failure or deadlock, so it must
// not have side effects outside the transaction.
func (m *TxManager) WithTx(ctx context.Context, fn func(pgx.Tx) error) error {
	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = pgx.BeginTxFunc(ctx, m.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
		if err == nil || !isRetryable(err) {
			return err
		}
	}
	return apperr.Conflict("CONFLICT", "The operation conflicted with another change. Please retry.").
		WithCause(fmt.Errorf("gave up after %d attempts: %w", maxAttempts, err))
}

// WithTenantTx runs fn in a transaction bound to the tenant in ctx.
// app.tenant_id / app.user_id are set with set_config(..., true), i.e. SET
// LOCAL, so they reset at commit/rollback and never leak to the next user of
// the pooled connection. Row-level security policies read them.
func (m *TxManager) WithTenantTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tc, ok := tenancy.From(ctx)
	if !ok {
		return apperr.Internal(errors.New("WithTenantTx called without tenant context"))
	}
	return m.WithTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx,
			"SELECT set_config('app.tenant_id', $1, true), set_config('app.user_id', $2, true)",
			tc.TenantID.String(), tc.UserID.String()); err != nil {
			return fmt.Errorf("set tenant context: %w", err)
		}
		return fn(tx)
	})
}

func isRetryable(err error) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return false
	}
	return pgErr.Code == "40001" || pgErr.Code == "40P01" // serialization_failure, deadlock_detected
}

// WithScopeTx runs fn with explicit RLS scope. uuid.Nil leaves that setting
// empty (NULL). Used where the scope isn't the request's tenant context:
// sign-in (user only), registration (the tenant being created) and access
// loading in middleware.
func (m *TxManager) WithScopeTx(ctx context.Context, tenantID, userID uuid.UUID, fn func(pgx.Tx) error) error {
	return m.WithTx(ctx, func(tx pgx.Tx) error {
		if err := SetScope(ctx, tx, tenantID, userID); err != nil {
			return err
		}
		return fn(tx)
	})
}

// SetScope changes the RLS scope inside an open transaction.
func SetScope(ctx context.Context, tx pgx.Tx, tenantID, userID uuid.UUID) error {
	if _, err := tx.Exec(ctx,
		"SELECT set_config('app.tenant_id', $1, true), set_config('app.user_id', $2, true)",
		scopeValue(tenantID), scopeValue(userID)); err != nil {
		return fmt.Errorf("set rls scope: %w", err)
	}
	return nil
}

func scopeValue(id uuid.UUID) string {
	if id == uuid.Nil {
		return ""
	}
	return id.String()
}

// IsUniqueViolation reports a unique_violation, optionally on a named constraint.
func IsUniqueViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" {
		return false
	}
	return constraint == "" || pgErr.ConstraintName == constraint
}

// IsExclusionViolation reports an exclusion_violation on the named constraint.
func IsExclusionViolation(err error, constraint string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23P01" && (constraint == "" || pgErr.ConstraintName == constraint)
}

// IsForeignKeyViolation reports a foreign_key_violation.
func IsForeignKeyViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}
