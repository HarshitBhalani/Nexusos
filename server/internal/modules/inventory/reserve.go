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
	itemID  uuid.UUID
	variant uuid.UUID
	qty     decimal.Decimal
	expires time.Time
}

func lockActive(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]heldRow, error) {
	rows, err := tx.Query(ctx, `SELECT id, order_item_id, variant_id, qty::text, expires_at FROM stock_reservations
		WHERE order_id = $1 AND status = 'active' ORDER BY id FOR UPDATE`, orderID)
	if err != nil {
		return nil, err
	}
	var (
		h   heldRow
		qty string
		out []heldRow
	)
	_, err = pgx.ForEachRow(rows, []any{&h.id, &h.itemID, &h.variant, &qty, &h.expires}, func() error {
		h.qty = decimal.RequireFromString(qty)
		out = append(out, h)
		return nil
	})
	return out, err
}

type balanceKey struct{ branch, variant uuid.UUID }

// applyReserved changes stock_balances.reserved under the balance row locks,
// in (branch, variant) order like Post, so the two can't deadlock.
func applyReserved(ctx context.Context, tx pgx.Tx, deltas map[balanceKey]decimal.Decimal) error {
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
	for _, k := range keys {
		// A release only lowers an existing row; the CHECK on reserved would
		// reject a negative value in the INSERT half of an upsert.
		sql := `INSERT INTO stock_balances (tenant_id, branch_id, variant_id, reserved) VALUES ($1, $2, $3, $4)
			ON CONFLICT (tenant_id, branch_id, variant_id) DO UPDATE SET reserved = stock_balances.reserved + EXCLUDED.reserved`
		if deltas[k].IsNegative() {
			sql = `UPDATE stock_balances SET reserved = reserved + $4
				WHERE tenant_id = $1 AND branch_id = $2 AND variant_id = $3`
		}
		if _, err := tx.Exec(ctx, sql, t.TenantID, k.branch, k.variant, deltas[k]); err != nil {
			return fmt.Errorf("inventory: update reserved: %w", err)
		}
	}
	return nil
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
	return applyReserved(ctx, tx, deltas)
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
	return applyReserved(ctx, tx, deltas)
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
