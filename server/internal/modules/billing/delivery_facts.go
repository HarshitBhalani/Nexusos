package billing

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// OrderDeliveryStateTx returns the state the supplier delivers the goods of
// these orders to, or nil when none of them is a delivery order (goods are
// collected at the branch). Place of supply follows the delivery (R6), so all
// orders on one invoice must agree, and a delivery order must have a ship-to
// state: the case is never silently decided as over the counter.
func OrderDeliveryStateTx(ctx context.Context, tx pgx.Tx, orderIDs []uuid.UUID) (*string, error) {
	if len(orderIDs) == 0 {
		return nil, nil
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ot.requires_delivery, NULLIF(o.ship_to->>'state_code', '')
		FROM orders o JOIN order_types ot ON ot.id = o.order_type_id
		WHERE o.id = ANY($1)`, orderIDs)
	if err != nil {
		return nil, err
	}
	type fact struct {
		delivery bool
		state    *string
	}
	facts, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (fact, error) {
		var f fact
		err := r.Scan(&f.delivery, &f.state)
		return f, err
	})
	if err != nil {
		return nil, err
	}
	var state *string
	collected, delivered := false, false
	for _, f := range facts {
		if !f.delivery {
			collected = true
			continue
		}
		if f.state == nil {
			return nil, apperr.Conflict("DELIVERY_STATE_MISSING",
				"A delivery order on this invoice has no ship-to state, so its place of supply can't be decided.")
		}
		if delivered && *state != *f.state {
			return nil, apperr.Conflict("CONSOLIDATION_MISMATCH",
				"Orders on one invoice must be delivered to the same state.")
		}
		state, delivered = f.state, true
	}
	if delivered && collected {
		return nil, apperr.Conflict("CONSOLIDATION_MISMATCH",
			"Delivery and collection orders can't share one invoice.")
	}
	return state, nil
}
