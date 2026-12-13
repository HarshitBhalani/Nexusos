// Package rowops holds the small row-level helpers shared by master-data
// modules: optimistic version checks, archive/restore and audit records.
// Table names passed here are trusted constants, never user input.
package rowops

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

// Tenancy returns the request's tenant context (zero value outside one).
func Tenancy(ctx context.Context) tenancy.Context {
	t, _ := tenancy.From(ctx)
	return t
}

// ErrVersion is the optimistic-lock conflict.
func ErrVersion() error {
	return apperr.Conflict("VERSION_CONFLICT", "This record was changed by someone else. Reload and try again.")
}

// FieldErr is a single-field validation error.
func FieldErr(field, msg string) error {
	f := httpx.FieldErrors{}
	f.Add(field, msg)
	return f.Err()
}

// Record writes an audit entry for the current tenant and user.
func Record(ctx context.Context, tx pgx.Tx, action, entity string, id uuid.UUID, before, after any) error {
	t := Tenancy(ctx)
	actorType := ""
	if t.SupportGrantID != uuid.Nil {
		actorType = "platform_support"
	}
	return audit.Record(ctx, tx, audit.Entry{TenantID: t.TenantID, ActorType: actorType, ActorID: t.UserID, Action: action,
		EntityType: entity, EntityID: id, Before: before, After: after})
}

// CheckVersion locks the row and compares versions.
func CheckVersion(ctx context.Context, tx pgx.Tx, table string, id uuid.UUID, version int, notFound string) error {
	var current int
	err := tx.QueryRow(ctx, `SELECT version FROM `+table+` WHERE id = $1 FOR UPDATE`, id).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound(notFound)
	}
	if err != nil {
		return err
	}
	if current != version {
		return ErrVersion()
	}
	return nil
}

// SetArchived archives or restores a row. Repeating the call is a no-op.
func SetArchived(ctx context.Context, tx pgx.Tx, table string, id uuid.UUID, archive bool, notFound string) error {
	cond, set := "archived_at IS NULL", "now()"
	if !archive {
		cond, set = "archived_at IS NOT NULL", "NULL"
	}
	tag, err := tx.Exec(ctx, `UPDATE `+table+` SET archived_at = `+set+`, version = version + 1 WHERE id = $1 AND `+cond, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.NotFound(notFound)
		}
	}
	return nil
}
