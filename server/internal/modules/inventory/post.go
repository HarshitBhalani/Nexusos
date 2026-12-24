package inventory

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// Movement types (stock_movements.movement_type).
const (
	MoveOpening       = "opening"
	MoveSale          = "sale"
	MoveSaleReturn    = "sale_return"
	MoveDispatch      = "dispatch"
	MoveDelivery      = "delivery"
	MoveHandover      = "handover"
	MoveAdjustment    = "adjustment"
	MoveTransferOut   = "transfer_out"
	MoveTransferIn    = "transfer_in"
	MoveDamage        = "damage"
	MoveProductionIn  = "production_in"
	MoveProductionOut = "production_out"
)

// Negative stock policies (A2).
const (
	PolicyAllow = "allow"
	PolicyWarn  = "warn"
	PolicyBlock = "block"
)

// Movement is one signed stock change: positive adds stock, negative removes it.
type Movement struct {
	BranchID  uuid.UUID
	VariantID uuid.UUID
	Qty       decimal.Decimal
	Type      string
}

// Source is the document a movement belongs to (e.g. a stock document or a sale).
type Source struct {
	Type string
	ID   uuid.UUID
}

// PostOptions tune one posting.
type PostOptions struct {
	// AllowNegative is the user's confirmation after a NEGATIVE_STOCK_WARNING
	// under the "warn" policy. It never overrides "block".
	AllowNegative bool
}

// Shortage describes a line that would leave stock below zero.
type Shortage struct {
	BranchID  uuid.UUID `json:"branch_id"`
	VariantID uuid.UUID `json:"variant_id"`
	SKU       string    `json:"sku"`
	Name      string    `json:"name"`
	OnHand    string    `json:"on_hand"`   // before this posting
	Requested string    `json:"requested"` // quantity taken out
}

// Post applies movements in the caller's transaction: it updates each
// balance under its row lock, appends the movements with the resulting
// balance, and enforces the branch's negative-stock policy. On any error the
// caller must roll back. Variants of products that don't track stock are
// skipped (services, for example). Rows are locked in (branch, variant)
// order so concurrent postings can't deadlock.
func Post(ctx context.Context, tx pgx.Tx, src Source, moves []Movement, opt PostOptions) error {
	if len(moves) == 0 {
		return nil
	}
	t := tc(ctx)
	// A18: every stock movement is posted on its branch's business date, so
	// no path (dispatch, delivery, returns, documents) can post into a locked
	// period or a closed FY.
	checked := map[uuid.UUID]bool{}
	for _, m := range moves {
		if checked[m.BranchID] {
			continue
		}
		checked[m.BranchID] = true
		today, err := branchToday(ctx, tx, m.BranchID)
		if err != nil {
			return err
		}
		if err := rowops.CheckOpenPeriod(ctx, tx, today); err != nil {
			return err
		}
	}
	tracked, err := trackedVariants(ctx, tx, moves)
	if err != nil {
		return err
	}
	ordered := slices.Clone(moves)
	slices.SortStableFunc(ordered, func(a, b Movement) int {
		if c := strings.Compare(a.BranchID.String(), b.BranchID.String()); c != 0 {
			return c
		}
		return strings.Compare(a.VariantID.String(), b.VariantID.String())
	})

	type out struct {
		m      Movement
		before decimal.Decimal
	}
	var shortages, reservedShort []out
	for _, m := range ordered {
		if m.Qty.IsZero() {
			return fmt.Errorf("inventory: zero movement for variant %s", m.VariantID)
		}
		if !tracked[m.VariantID] {
			continue
		}
		var afterText, reservedText string
		if err := tx.QueryRow(ctx, `
			INSERT INTO stock_balances (tenant_id, branch_id, variant_id, on_hand) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, branch_id, variant_id) DO UPDATE SET on_hand = stock_balances.on_hand + EXCLUDED.on_hand
			RETURNING on_hand::text, reserved::text`, t.TenantID, m.BranchID, m.VariantID, m.Qty).Scan(&afterText, &reservedText); err != nil {
			return fmt.Errorf("inventory: update balance: %w", err)
		}
		after, err := decimal.NewFromString(afterText)
		if err != nil {
			return err
		}
		reserved := decimal.RequireFromString(reservedText)
		if _, err := tx.Exec(ctx, `INSERT INTO stock_movements (id, tenant_id, branch_id, variant_id, qty, movement_type,
			source_type, source_id, balance_after, posted_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			uuid.Must(uuid.NewV7()), t.TenantID, m.BranchID, m.VariantID, m.Qty, m.Type, src.Type, src.ID, after,
			t.UserID); err != nil {
			return fmt.Errorf("inventory: record movement: %w", err)
		}
		if m.Qty.IsNegative() && after.IsNegative() {
			shortages = append(shortages, out{m: m, before: after.Sub(m.Qty)})
		}
		// Taking out stock that confirmed orders hold (A1); "before" is what was available.
		if m.Qty.IsNegative() && reserved.IsPositive() && after.Sub(reserved).IsNegative() {
			reservedShort = append(reservedShort, out{m: m, before: after.Sub(m.Qty).Sub(reserved)})
		}
	}
	if len(reservedShort) > 0 {
		enforced, err := enforcedBranches(ctx, tx, shortageBranches(reservedShort, func(o out) uuid.UUID { return o.m.BranchID }))
		if err != nil {
			return err
		}
		details := []Shortage{}
		for _, s := range reservedShort {
			if !enforced[s.m.BranchID] {
				continue
			}
			sku, name, err := variantLabel(ctx, tx, s.m.VariantID)
			if err != nil {
				return err
			}
			details = append(details, Shortage{BranchID: s.m.BranchID, VariantID: s.m.VariantID, SKU: sku, Name: name,
				OnHand: money.Format(decimal.Max(s.before, decimal.Zero)), Requested: money.Format(s.m.Qty.Neg())})
		}
		if len(details) > 0 {
			return errAvailable(details)
		}
	}
	if len(shortages) == 0 {
		return nil
	}

	policies, err := negativePolicies(ctx, tx, shortageBranches(shortages, func(o out) uuid.UUID { return o.m.BranchID }))
	if err != nil {
		return err
	}
	block, warn := false, false
	details := make([]Shortage, 0, len(shortages))
	for _, s := range shortages {
		switch policies[s.m.BranchID] {
		case PolicyBlock:
			block = true
		case PolicyWarn:
			warn = warn || !opt.AllowNegative
		default:
			continue
		}
		sku, name, err := variantLabel(ctx, tx, s.m.VariantID)
		if err != nil {
			return err
		}
		details = append(details, Shortage{BranchID: s.m.BranchID, VariantID: s.m.VariantID, SKU: sku, Name: name,
			OnHand: money.Format(s.before), Requested: money.Format(s.m.Qty.Neg())})
	}
	switch {
	case block:
		return apperr.Conflict("INSUFFICIENT_STOCK", "There isn't enough stock for some items, and this branch doesn't allow negative stock.").
			WithDetails(map[string]any{"lines": details})
	case warn:
		return apperr.Conflict("NEGATIVE_STOCK_WARNING", "Some items would go below zero stock. Confirm to post anyway.").
			WithDetails(map[string]any{"lines": details})
	}
	return nil
}

func shortageBranches[T any](items []T, branch func(T) uuid.UUID) []uuid.UUID {
	ids := []uuid.UUID{}
	for _, it := range items {
		if id := branch(it); !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

func variantLabel(ctx context.Context, tx pgx.Tx, id uuid.UUID) (sku, name string, err error) {
	err = tx.QueryRow(ctx, `SELECT v.sku, p.name || CASE WHEN v.name = '' THEN '' ELSE ' — ' || v.name END
		FROM product_variants v JOIN products p ON p.id = v.product_id WHERE v.id = $1`, id).Scan(&sku, &name)
	return sku, name, err
}

// enforcedBranches reports which branches enforce reservations (A1): the
// branch override, else the business setting.
func enforcedBranches(ctx context.Context, tx pgx.Tx, branchIDs []uuid.UUID) (map[uuid.UUID]bool, error) {
	rows, err := tx.Query(ctx, `SELECT b.id, COALESCE(b.reservation_enforcement, s.reservation_enforcement)
		FROM branches b JOIN tenant_settings s ON s.tenant_id = b.tenant_id WHERE b.id = ANY($1)`, branchIDs)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]bool{}
	var (
		id uuid.UUID
		on bool
	)
	_, err = pgx.ForEachRow(rows, []any{&id, &on}, func() error { out[id] = on; return nil })
	return out, err
}

// trackedVariants maps each variant in moves to whether its product tracks stock.
func trackedVariants(ctx context.Context, tx pgx.Tx, moves []Movement) (map[uuid.UUID]bool, error) {
	ids := make([]uuid.UUID, 0, len(moves))
	for _, m := range moves {
		ids = append(ids, m.VariantID)
	}
	rows, err := tx.Query(ctx, `SELECT v.id, p.track_stock FROM product_variants v JOIN products p ON p.id = v.product_id
		WHERE v.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]bool{}
	for rows.Next() {
		var (
			id      uuid.UUID
			tracked bool
		)
		if err := rows.Scan(&id, &tracked); err != nil {
			return nil, err
		}
		out[id] = tracked
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, id := range ids {
		if _, ok := out[id]; !ok {
			return nil, fmt.Errorf("inventory: variant %s not found", id)
		}
	}
	return out, nil
}

// negativePolicies returns each branch's effective policy (branch override,
// else the tenant default).
func negativePolicies(ctx context.Context, tx pgx.Tx, branchIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := tx.Query(ctx, `SELECT b.id, COALESCE(b.negative_stock_policy, s.negative_stock_policy)
		FROM branches b JOIN tenant_settings s ON s.tenant_id = b.tenant_id WHERE b.id = ANY($1)`, branchIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]string{}
	for rows.Next() {
		var (
			id     uuid.UUID
			policy string
		)
		if err := rows.Scan(&id, &policy); err != nil {
			return nil, err
		}
		out[id] = policy
	}
	return out, rows.Err()
}
