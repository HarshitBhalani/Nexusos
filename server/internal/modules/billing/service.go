// Package billing is the billing core (Phase 5B, doc 05 §6): payment modes,
// retail checkout (a finalised invoice with its stock and payments in one
// transaction, A3/C2), invoices, and payments received from customers.
// Customer balances go through the receivables package.
package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/modules/taxes"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const dateLayout = time.DateOnly

type Service struct {
	tx      *database.TxManager
	taxes   *taxes.Service
	pricing *pricing.Service
}

func NewService(tx *database.TxManager, tax *taxes.Service, prices *pricing.Service) *Service {
	return &Service{tx: tx, taxes: tax, pricing: prices}
}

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

// cent is the smallest amount money is kept in on invoices and payments.
var (
	cent     = decimal.New(1, -2)
	cashSpec = money.Spec{MaxScale: 2}
)

func errBranchDenied() error {
	return apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch.")
}

func allowedIn(ctx context.Context, key string, branchID uuid.UUID) bool {
	a, ok := access.From(ctx)
	return ok && a.Perms.HasInBranch(key, branchID.String())
}

// branchFilter returns the branches the caller may see for key, or nil for all.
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
	Today    time.Time
	Active   bool
}

func loadBranch(ctx context.Context, tx pgx.Tx, id uuid.UUID, field string) (branchInfo, error) {
	var (
		b        branchInfo
		status   string
		archived bool
	)
	err := tx.QueryRow(ctx, `SELECT id, name, code, business_entity_id, (now() AT TIME ZONE timezone)::date, status,
			archived_at IS NOT NULL
		FROM branches WHERE id = $1`, id).Scan(&b.ID, &b.Name, &b.Code, &b.EntityID, &b.Today, &status, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, rowops.FieldErr(field, "Branch not found.")
	}
	b.Active = status == "active" && !archived
	return b, err
}

type billingSettings struct {
	PricingTaxMode string
	RoundOffStep   *decimal.Decimal
}

func loadSettings(ctx context.Context, tx pgx.Tx) (billingSettings, error) {
	var (
		s    billingSettings
		step *string
	)
	err := tx.QueryRow(ctx, `SELECT pricing_tax_mode, round_off_step::text FROM tenant_settings
		WHERE tenant_id = app_current_tenant()`).Scan(&s.PricingTaxMode, &step)
	if step != nil {
		d := decimal.RequireFromString(*step)
		s.RoundOffStep = &d
	}
	return s, err
}

// roundOff returns the adjustment that rounds total to the nearest step,
// halves away from zero (A9). No step means no rounding.
func roundOff(total decimal.Decimal, step *decimal.Decimal) decimal.Decimal {
	if step == nil || !step.IsPositive() {
		return decimal.Zero
	}
	return total.Div(*step).Round(0).Mul(*step).Sub(total)
}

func paymentStatus(total, paid decimal.Decimal) string {
	switch {
	case paid.IsZero() && total.IsPositive():
		return "unpaid"
	case paid.LessThan(total):
		return "partial"
	default:
		return "paid"
	}
}

func fmtDate(d *time.Time) *string {
	if d == nil {
		return nil
	}
	s := d.Format(dateLayout)
	return &s
}
