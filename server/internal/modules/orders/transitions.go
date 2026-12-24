package orders

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// ConfirmInput confirms a draft. ExpectedTotal, when sent, must match the
// total at today's prices, so the user never confirms an amount they
// didn't see.
type ConfirmInput struct {
	ExpectedTotal       *string `json:"expected_total"`
	OverrideCreditLimit bool    `json:"override_credit_limit"`
	Version             *int    `json:"version"`
}

// TransitionInput moves an order along its lifecycle.
type TransitionInput struct {
	Reason  string `json:"reason"`
	Version *int   `json:"version"`
}

// lockForChange loads an order for a status change, checking access and the version.
func lockForChange(ctx context.Context, tx pgx.Tx, id uuid.UUID, perm string, version *int) (Order, error) {
	if version == nil {
		return Order{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	o, err := loadOrder(ctx, tx, id, true)
	if err != nil {
		return o, err
	}
	if !canView(ctx, o) {
		return o, errNotFound()
	}
	if !allowedIn(ctx, perm, o.Branch.ID) {
		return o, errForbidden("You can't do this to orders in this branch.")
	}
	if o.Version != *version {
		return o, rowops.ErrVersion()
	}
	return o, nil
}

// Confirm turns a draft into an order: it re-prices the draft at today's
// prices (manual prices stay), checks the order type's requirements and the
// customer's credit, takes the next order number and reserves stock (R1).
func (s *Service) Confirm(ctx context.Context, id uuid.UUID, in ConfirmInput) (Order, error) {
	var expected *decimal.Decimal
	if in.ExpectedTotal != nil {
		d, err := money.Parse(*in.ExpectedTotal, cashSpec)
		if err != nil {
			return Order{}, rowops.FieldErr("expected_total", err.Error())
		}
		expected = &d
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockForChange(ctx, tx, id, permissions.OrderManage, in.Version)
		if err != nil {
			return err
		}
		if before.Status != StatusDraft {
			return errStatus(before, "confirmed")
		}
		if err := checkBranch(ctx, tx, before.Branch.ID); err != nil {
			return err
		}
		ot, err := loadType(ctx, tx, before.Type.ID)
		if err != nil {
			return err
		}
		f := httpx.FieldErrors{}
		if !ot.Active {
			f.Add("order_type_id", "This order type is switched off.")
		}
		if ot.RequiresCustomer && before.Customer == nil {
			f.Add("customer_id", "This order type needs a customer.")
		}
		if before.Customer == nil && strings.TrimSpace(before.CustomerName) == "" {
			f.Add("customer_name", "Enter who the order is for.")
		}
		switch {
		case ot.RequiresDelivery && before.ShipTo == nil:
			f.Add("ship_to_address_id", "Choose where to deliver.")
		case ot.RequiresDelivery && (before.ShipTo.StateCode == nil || *before.ShipTo.StateCode == ""):
			f.Add("ship_to_address_id", "The delivery address needs a state to decide GST.")
		}
		if err := f.Err(); err != nil {
			return err
		}
		if before.Customer != nil {
			b, err := loadBuyer(ctx, tx, before.Customer.ID)
			if err != nil {
				return err
			}
			if b.approval != "approved" {
				return apperr.Validation("CUSTOMER_NOT_APPROVED", "This customer isn't approved yet, so their order can't be confirmed.")
			}
		}

		st := existingState(before)
		vf := httpx.FieldErrors{}
		parsed := validateState(&st, vf)
		if err := vf.Err(); err != nil {
			return err
		}
		priced, err := s.priceLines(ctx, tx, st, parsed, &before, nil)
		if err != nil {
			return err
		}
		if expected != nil && !expected.Equal(priced.Total) {
			return apperr.Conflict("PRICE_CHANGED", "Prices have changed since you last saw this order. Check the new total.").
				WithDetails(map[string]any{"expected_total": money.Format(*expected), "grand_total": money.Format(priced.Total)})
		}
		if before.Customer != nil {
			if err := checkCredit(ctx, tx, id, before.Customer.ID, before.Branch.ID, priced.Total, in.OverrideCreditLimit); err != nil {
				return err
			}
		}
		if err := writeOrder(ctx, tx, id, false, st, parsed, priced, &before); err != nil {
			return err
		}
		t := rowops.Tenancy(ctx)
		number, err := numbering.Next(ctx, tx, t.TenantID, priced.BusinessEntityID, numbering.Order, priced.BranchToday)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'confirmed', number = $2, confirmed_by = $3,
				confirmed_at = now() WHERE id = $1`, id, number, t.UserID); err != nil {
			return err
		}
		from := StatusDraft
		if err := recordStatus(ctx, tx, id, &from, StatusConfirmed, ""); err != nil {
			return err
		}
		if err := syncReservations(ctx, tx, id); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, id, false); err != nil {
			return err
		}
		if ot.InvoiceIssuancePoint == "order_confirm" {
			if err := s.invoiceOrderAtConfirm(ctx, tx, out, in.OverrideCreditLimit); err != nil {
				return err
			}
			if out, err = loadOrder(ctx, tx, id, false); err != nil {
				return err
			}
		}
		after := map[string]any{"number": number, "grand_total": out.GrandTotal, "status": StatusConfirmed}
		if in.OverrideCreditLimit {
			after["credit_override"] = true
		}
		return rowops.Record(ctx, tx, "order.confirmed", "order", id,
			map[string]any{"status": StatusDraft, "grand_total": before.GrandTotal}, after)
	})
	return out, err
}

// move changes an open order's status.
func (s *Service) move(ctx context.Context, id uuid.UUID, in TransitionInput, perm, to, verb string,
	from ...string) (Order, error) {
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockForChange(ctx, tx, id, perm, in.Version)
		if err != nil {
			return err
		}
		allowed := false
		for _, f := range from {
			allowed = allowed || before.Status == f
		}
		if !allowed {
			return errStatus(before, verb)
		}
		reason := strings.TrimSpace(in.Reason)
		if len([]rune(reason)) > 500 {
			return rowops.FieldErr("reason", "Use at most 500 characters.")
		}
		if to == StatusCancelled {
			if reason == "" {
				return rowops.FieldErr("reason", "Say why the order is being cancelled.")
			}
			if before.SupplyStatus != "not_supplied" || before.InvoiceStatus != "none" {
				return apperr.Conflict("ORDER_LOCKED", "Goods have gone out or been invoiced on this order, so it can't be cancelled.")
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'cancelled', cancelled_by = $2, cancelled_at = now(),
					cancel_reason = $3, version = version + 1 WHERE id = $1`, id, rowops.Tenancy(ctx).UserID, reason); err != nil {
				return err
			}
			if err := inventory.ReleaseOrder(ctx, tx, id, inventory.ReleaseCancelled); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE order_transfers SET status = 'cancelled', decision_note = 'Order cancelled.',
					decided_by = $2, decided_at = now(), version = version + 1
				WHERE order_id = $1 AND status = 'requested'`, id, rowops.Tenancy(ctx).UserID); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE orders SET status = $2, version = version + 1 WHERE id = $1`, id, to); err != nil {
			return err
		}
		prev := before.Status
		if err := recordStatus(ctx, tx, id, &prev, to, reason); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, id, false); err != nil {
			return err
		}
		after := map[string]any{"status": to}
		if reason != "" {
			after["reason"] = reason
		}
		return rowops.Record(ctx, tx, "order."+to, "order", id, map[string]any{"status": prev}, after)
	})
	return out, err
}

// Start marks a confirmed order as being picked or prepared.
func (s *Service) Start(ctx context.Context, id uuid.UUID, in TransitionInput) (Order, error) {
	return s.move(ctx, id, in, permissions.OrderManage, StatusInProgress, "started", StatusConfirmed)
}

// Ready marks an order as packed and waiting for dispatch or pickup.
func (s *Service) Ready(ctx context.Context, id uuid.UUID, in TransitionInput) (Order, error) {
	return s.move(ctx, id, in, permissions.OrderManage, StatusReady, "marked ready", StatusConfirmed, StatusInProgress)
}

// Cancel cancels an open order that nothing has gone out on, releasing its
// reservations.
func (s *Service) Cancel(ctx context.Context, id uuid.UUID, in TransitionInput) (Order, error) {
	return s.move(ctx, id, in, permissions.OrderCancel, StatusCancelled, "cancelled",
		StatusConfirmed, StatusInProgress, StatusReady)
}
