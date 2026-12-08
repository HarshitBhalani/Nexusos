// Package inventory keeps stock (Phase 5A, doc 05 §4): balances per branch
// and variant, the append-only movement ledger, stock documents (opening
// stock, adjustments, damage, production, transfers, requests) and reorder
// levels. Every change to on_hand goes through Post.
package inventory

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

const dateLayout = time.DateOnly

type Service struct {
	tx *database.TxManager
}

func NewService(tx *database.TxManager) *Service {
	return &Service{tx: tx}
}

func tc(ctx context.Context) tenancy.Context { return rowops.Tenancy(ctx) }

// Ref is a named reference in responses.
type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// BranchRef identifies a branch in responses.
type BranchRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Code string    `json:"code"`
}

func errBranchDenied() error {
	return apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch.")
}

func errForbidden(msg string) error {
	return apperr.New(apperr.KindAuthorization, "FORBIDDEN", msg)
}

// allowedIn reports whether the caller holds key in branchID.
func allowedIn(ctx context.Context, key string, branchID uuid.UUID) bool {
	a, ok := access.From(ctx)
	return ok && a.Perms.HasInBranch(key, branchID.String())
}

// branchFilter returns the branches the caller may see, or nil for all.
func branchFilter(ctx context.Context) []uuid.UUID {
	a, _ := access.From(ctx)
	if a.Perms.AllBranches() {
		return nil
	}
	ids := []uuid.UUID{}
	for _, s := range a.Perms.BranchIDs() {
		if id, err := uuid.Parse(s); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

type branchInfo struct {
	BranchRef
	EntityID uuid.UUID
	Timezone string
	Archived bool
}

func loadBranch(ctx context.Context, tx pgx.Tx, id uuid.UUID, field string) (branchInfo, error) {
	var b branchInfo
	err := tx.QueryRow(ctx, `SELECT id, name, code, business_entity_id, timezone, archived_at IS NOT NULL
		FROM branches WHERE id = $1`, id).Scan(&b.ID, &b.Name, &b.Code, &b.EntityID, &b.Timezone, &b.Archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, rowops.FieldErr(field, "Branch not found.")
	}
	return b, err
}

// branchToday is the current date in the branch's time zone (A17).
func branchToday(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (time.Time, error) {
	var d time.Time
	err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM branches WHERE id = $1`, branchID).Scan(&d)
	return d, err
}
