package inventory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// Reasons a reservation is released (R1).
const (
	ReleaseCancelled   = "cancelled"
	ReleaseLineRemoved = "line_removed"
	ReleaseTransferred = "transferred"
)

// ReserveLine is the stock one order line should hold: its open quantity.
type ReserveLine struct {
	OrderItemID uuid.UUID
	VariantID   uuid.UUID
	Qty         decimal.Decimal
}

// Reservation is an order line's current hold on stock.
type Reservation struct {
	OrderItemID uuid.UUID `json:"order_item_id"`
	BranchID    uuid.UUID `json:"branch_id"`
	Qty         string    `json:"qty"`
	Status      string    `json:"status"`
	ExpiresAt   time.Time `json:"expires_at"`
}

type heldRow struct {
	id      uuid.UUID
	branch  uuid.UUID
	itemID  uuid.UUID
	variant uuid.UUID
	qty     decimal.Decimal
	expires time.Time
}

func lockActive(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]heldRow, error) {
	rows, err := tx.Query(ctx, `SELECT id, branch_id, order_item_id, variant_id, qty::text, expires_at FROM stock_reservations
		WHERE order_id = $1 AND status = 'active' ORDER BY id FOR UPDATE`, orderID)
	if err != nil {
		return nil, err
	}
	var (
		h   heldRow
		qty string
		out []heldRow
	)
	_, err = pgx.ForEachRow(rows, []any{&h.id, &h.branch, &h.itemID, &h.variant, &qty, &h.expires}, func() error {
		h.qty = decimal.RequireFromString(qty)
		out = append(out, h)
		return nil
	})
	return out, err
}

type balanceKey struct{ branch, variant uuid.UUID }
type balanceState struct{ onHand, reserved decimal.Decimal }

// applyReserved changes stock_balances.reserved under the balance row locks,
// in (branch, variant) order like Post, so the two can't deadlock.
func applyReserved(ctx context.Context, tx pgx.Tx, deltas map[balanceKey]decimal.Decimal) (map[balanceKey]balanceState, error) {
	keys := make([]balanceKey, 0, len(deltas))
	for k, d := range deltas {
		if !d.IsZero() {
			keys = append(keys, k)
		}
	}
	slices.SortFunc(keys, func(a, b balanceKey) int {
		if c := strings.Compare(a.branch.String(), b.branch.String()); c != 0 {
			return c
		}
		return strings.Compare(a.variant.String(), b.variant.String())
	})
	t := tc(ctx)
	after := make(map[balanceKey]balanceState, len(keys))
	for _, k := range keys {
		// A release only lowers an existing row; the CHECK on reserved would
		// reject a negative value in the INSERT half of an upsert.
		sql := `INSERT INTO stock_balances (tenant_id, branch_id, variant_id, reserved) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, branch_id, variant_id) DO UPDATE SET reserved = stock_balances.reserved + EXCLUDED.reserved
			RETURNING on_hand::text, reserved::text`
		if deltas[k].IsNegative() {
			sql = `UPDATE stock_balances SET reserved = reserved + $4
				WHERE tenant_id = $1 AND branch_id = $2 AND variant_id = $3
				RETURNING on_hand::text, reserved::text`
		}
		var oh, res string
		if err := tx.QueryRow(ctx, sql, t.TenantID, k.branch, k.variant, deltas[k]).Scan(&oh, &res); err != nil {
			return nil, fmt.Errorf("inventory: update reserved: %w", err)
		}
		after[k] = balanceState{onHand: decimal.RequireFromString(oh), reserved: decimal.RequireFromString(res)}
	}
	return after, nil
}

// SyncReservations makes an order's active reservations in branchID match
// lines (R1): it adjusts existing ones in place (never a second one per
// line), releases those whose line is gone or no longer holds anything, and
// creates missing ones while expiresAt is still ahead. Lines of products
// that don't track stock hold nothing. The caller holds the order row lock.
func SyncReservations(ctx context.Context, tx pgx.Tx, orderID, branchID uuid.UUID, lines []ReserveLine,
	expiresAt time.Time) error {
	tracked := map[uuid.UUID]bool{}
	if len(lines) > 0 {
		moves := make([]Movement, len(lines))
		for i, l := range lines {
			moves[i] = Movement{VariantID: l.VariantID}
		}
		var err error
		if tracked, err = trackedVariants(ctx, tx, moves); err != nil {
			return err
		}
	}
	want := map[uuid.UUID]ReserveLine{}
	for _, l := range lines {
		if tracked[l.VariantID] && l.Qty.IsPositive() {
			want[l.OrderItemID] = l
		}
	}
	held, err := lockActive(ctx, tx, orderID)
	if err != nil {
		return err
	}
	deltas := map[balanceKey]decimal.Decimal{}
	add := func(variant uuid.UUID, d decimal.Decimal) {
		k := balanceKey{branchID, variant}
		deltas[k] = deltas[k].Add(d)
	}
	have := map[uuid.UUID]bool{}
	for _, h := range held {
		l, ok := want[h.itemID]
		if !ok || l.VariantID != h.variant {
			if _, err := tx.Exec(ctx, `UPDATE stock_reservations SET status = 'released', released_at = now(),
				released_reason = $2 WHERE id = $1`, h.id, ReleaseLineRemoved); err != nil {
				return err
			}
			add(h.variant, h.qty.Neg())
			continue
		}
		have[h.itemID] = true
		if !l.Qty.Equal(h.qty) || !expiresAt.Equal(h.expires) {
			if _, err := tx.Exec(ctx, `UPDATE stock_reservations SET qty = $2, expires_at = $3 WHERE id = $1`,
				h.id, l.Qty, expiresAt); err != nil {
				return err
			}
			add(h.variant, l.Qty.Sub(h.qty))
		}
	}
	if expiresAt.After(time.Now()) {
		t := tc(ctx)
		for _, l := range lines {
			if _, ok := want[l.OrderItemID]; !ok || have[l.OrderItemID] {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO stock_reservations (id, tenant_id, branch_id, variant_id, order_id,
				order_item_id, qty, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
				uuid.Must(uuid.NewV7()), t.TenantID, branchID, l.VariantID, orderID, l.OrderItemID, l.Qty, expiresAt); err != nil {
				return err
			}
			add(l.VariantID, l.Qty)
		}
	}
	_, err = applyReserved(ctx, tx, deltas)
	return err
}

// MoveReservations atomically releases an order's active reservations at
// fromBranchID (reason transferred) and creates matching active reservations
// at toBranchID with the original expiry (R5). If toBranchID enforces
// reservations (A1) and lacks available stock, it returns
// INSUFFICIENT_AVAILABLE_STOCK so the caller's transaction rolls back.
func MoveReservations(ctx context.Context, tx pgx.Tx, orderID, fromBranchID, toBranchID uuid.UUID) error {
	held, err := lockActive(ctx, tx, orderID)
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return nil
	}
	t := tc(ctx)
	deltas := map[balanceKey]decimal.Decimal{}
	destNeed := map[uuid.UUID]decimal.Decimal{}
	variants := []uuid.UUID{}
	for _, h := range held {
		if h.branch != fromBranchID {
			return fmt.Errorf("inventory: reservation %s is on branch %s, want %s", h.id, h.branch, fromBranchID)
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_reservations SET status = 'released', released_at = now(),
			released_reason = $2 WHERE id = $1`, h.id, ReleaseTransferred); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO stock_reservations (id, tenant_id, branch_id, variant_id, order_id,
			order_item_id, qty, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			uuid.Must(uuid.NewV7()), t.TenantID, toBranchID, h.variant, orderID, h.itemID, h.qty, h.expires); err != nil {
			return err
		}
		fk := balanceKey{fromBranchID, h.variant}
		tk := balanceKey{toBranchID, h.variant}
		deltas[fk] = deltas[fk].Sub(h.qty)
		deltas[tk] = deltas[tk].Add(h.qty)
		if _, seen := destNeed[h.variant]; !seen {
			variants = append(variants, h.variant)
		}
		destNeed[h.variant] = destNeed[h.variant].Add(h.qty)
	}
	after, err := applyReserved(ctx, tx, deltas)
	if err != nil {
		return err
	}
	enforced, err := enforcedBranches(ctx, tx, []uuid.UUID{toBranchID})
	if err != nil {
		return err
	}
	if !enforced[toBranchID] {
		return nil
	}
	details := []Shortage{}
	for _, vid := range variants {
		need := destNeed[vid]
		b := after[balanceKey{toBranchID, vid}]
		if b.onHand.Sub(b.reserved).IsNegative() {
			sku, name, err := variantLabel(ctx, tx, vid)
			if err != nil {
				return err
			}
			availBefore := b.onHand.Sub(b.reserved.Sub(need))
			details = append(details, Shortage{
				BranchID:  toBranchID,
				VariantID: vid,
				SKU:       sku,
				Name:      name,
				OnHand:    money.Format(decimal.Max(availBefore, decimal.Zero)),
				Requested: money.Format(need),
			})
		}
	}
	if len(details) > 0 {
		return errAvailable(details)
	}
	return nil
}

// ConsumeLine is one order item's quantity whose stock is being posted out.
type ConsumeLine struct {
	OrderItemID uuid.UUID
	Qty         decimal.Decimal
}

// ConsumeOrderLines reduces or consumes active stock reservations on branchID
// for items whose stock is being deducted (C2), updating stock_balances.reserved
// in the same transaction before Post checks available stock.
func ConsumeOrderLines(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, items []ConsumeLine) error {
	if len(items) == 0 {
		return nil
	}
	itemIDs := make([]uuid.UUID, len(items))
	need := make(map[uuid.UUID]decimal.Decimal, len(items))
	for i, it := range items {
		itemIDs[i] = it.OrderItemID
		need[it.OrderItemID] = need[it.OrderItemID].Add(it.Qty)
	}
	rows, err := tx.Query(ctx, `SELECT id, order_item_id, variant_id, qty::text FROM stock_reservations
		WHERE branch_id = $1 AND order_item_id = ANY($2) AND status = 'active' ORDER BY id FOR UPDATE`,
		branchID, itemIDs)
	if err != nil {
		return err
	}
	type activeRes struct {
		id, itemID, variant uuid.UUID
		qty                 decimal.Decimal
	}
	var active []activeRes
	var (
		r   activeRes
		qty string
	)
	if _, err := pgx.ForEachRow(rows, []any{&r.id, &r.itemID, &r.variant, &qty}, func() error {
		r.qty = decimal.RequireFromString(qty)
		active = append(active, r)
		return nil
	}); err != nil {
		return err
	}
	if len(active) == 0 {
		return nil
	}
	deltas := map[balanceKey]decimal.Decimal{}
	for _, a := range active {
		q := need[a.itemID]
		if !q.IsPositive() {
			continue
		}
		take := decimal.Min(a.qty, q)
		rem := a.qty.Sub(take)
		if rem.IsPositive() {
			if _, err := tx.Exec(ctx, `UPDATE stock_reservations SET qty = $2 WHERE id = $1`, a.id, rem); err != nil {
				return err
			}
		} else {
			if _, err := tx.Exec(ctx, `UPDATE stock_reservations SET status = 'consumed' WHERE id = $1`, a.id); err != nil {
				return err
			}
		}
		k := balanceKey{branchID, a.variant}
		deltas[k] = deltas[k].Sub(take)
	}
	_, err = applyReserved(ctx, tx, deltas)
	return err
}

// ReleaseOrder releases every active reservation of an order with reason.
func ReleaseOrder(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, reason string) error {
	rows, err := tx.Query(ctx, `UPDATE stock_reservations SET status = 'released', released_at = now(), released_reason = $2
		WHERE order_id = $1 AND status = 'active' RETURNING branch_id, variant_id, qty::text`, orderID, reason)
	if err != nil {
		return err
	}
	deltas := map[balanceKey]decimal.Decimal{}
	var (
		k   balanceKey
		qty string
	)
	if _, err := pgx.ForEachRow(rows, []any{&k.branch, &k.variant, &qty}, func() error {
		deltas[k] = deltas[k].Sub(decimal.RequireFromString(qty))
		return nil
	}); err != nil {
		return err
	}
	_, err = applyReserved(ctx, tx, deltas)
	return err
}

// OrderReservations returns the latest reservation of each line of an order
// (active ones first), keyed by order line.
func OrderReservations(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) (map[uuid.UUID]Reservation, error) {
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (order_item_id) order_item_id, branch_id, qty::text, status, expires_at
		FROM stock_reservations WHERE order_id = $1
		ORDER BY order_item_id, (status = 'active') DESC, created_at DESC`, orderID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]Reservation{}
	var (
		r   Reservation
		qty string
	)
	_, err = pgx.ForEachRow(rows, []any{&r.OrderItemID, &r.BranchID, &qty, &r.Status, &r.ExpiresAt}, func() error {
		r.Qty = money.FormatDB(qty)
		out[r.OrderItemID] = r
		return nil
	})
	return out, err
}

// errAvailable is returned when reservation enforcement (A1) is on and a
// stock-out would use stock held for confirmed orders.
func errAvailable(details []Shortage) error {
	return apperr.Conflict("INSUFFICIENT_AVAILABLE_STOCK",
		"Some of this stock is reserved for confirmed orders, and this branch doesn't let other sales use it.").
		WithDetails(map[string]any{"lines": details})
}
