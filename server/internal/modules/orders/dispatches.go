package orders

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

var DispatchSupplyStatuses = []string{"in_transit", "supplied", "delivery_failed", "uncertain"}

type DispatchLineInput struct {
	OrderID     uuid.UUID `json:"order_id"`
	OrderItemID uuid.UUID `json:"order_item_id"`
	Qty         string    `json:"qty"`
}

type DispatchInput struct {
	BranchID            uuid.UUID           `json:"branch_id"`
	Lines               []DispatchLineInput `json:"lines"`
	Notes               string              `json:"notes"`
	AllowNegativeStock  bool                `json:"allow_negative_stock"`
	OverrideCreditLimit bool                `json:"override_credit_limit"`
}

type DeliverInput struct {
	AllowNegativeStock bool   `json:"allow_negative_stock"`
	Reason             string `json:"reason"`
	Version            *int   `json:"version"`
}

type HandoverInput struct {
	Payments            []billing.PaymentIn `json:"payments"`
	Notes               string              `json:"notes"`
	AllowNegativeStock  bool                `json:"allow_negative_stock"`
	OverrideCreditLimit bool                `json:"override_credit_limit"`
	Version             *int                `json:"version"`
}

type SupplyStatusInput struct {
	SupplyStatus string `json:"supply_status"`
	Reason       string `json:"reason"`
	Version      *int   `json:"version"`
}

type EarlyInvoiceInput struct {
	BranchID            uuid.UUID           `json:"branch_id"`
	Reason              string              `json:"reason"`
	Lines               []DispatchLineInput `json:"lines"`
	OverrideCreditLimit bool                `json:"override_credit_limit"`
}

type DispatchLine struct {
	ID          uuid.UUID `json:"id"`
	OrderID     uuid.UUID `json:"order_id"`
	OrderNumber *string   `json:"order_number"`
	OrderItemID uuid.UUID `json:"order_item_id"`
	VariantID   uuid.UUID `json:"variant_id"`
	SKU         string    `json:"sku"`
	Name        string    `json:"name"`
	Unit        UnitRef   `json:"unit"`
	Qty         string    `json:"qty"`
}

type Dispatch struct {
	ID                 uuid.UUID      `json:"id"`
	Number             string         `json:"number"`
	Branch             BranchRef      `json:"branch"`
	BusinessEntityID   uuid.UUID      `json:"business_entity_id"`
	Customer           Ref            `json:"customer"`
	PlaceOfSupplyState string         `json:"place_of_supply_state"`
	SupplyStatus       string         `json:"supply_status"`
	StockPostedAt      *time.Time     `json:"stock_posted_at"`
	InvoiceID          *uuid.UUID     `json:"invoice_id"`
	InvoiceNumber      *string        `json:"invoice_number"`
	Notes              string         `json:"notes"`
	LineCount          int            `json:"line_count"`
	DispatchedBy       Ref            `json:"dispatched_by"`
	DispatchedAt       time.Time      `json:"dispatched_at"`
	DeliveredBy        *Ref           `json:"delivered_by"`
	DeliveredAt        *time.Time     `json:"delivered_at"`
	Version            int            `json:"version"`
	Lines              []DispatchLine `json:"lines,omitempty"`
}

func errDispatchNotFound() error { return apperr.NotFound("Dispatch not found.") }

const dispatchSelect = `SELECT d.id, d.number, b.id, b.name, b.code, d.business_entity_id,
	c.id, c.name, d.place_of_supply_state, d.supply_status, d.stock_posted_at,
	inv.id, inv.number, d.notes,
	(SELECT count(*) FROM dispatch_lines dl WHERE dl.dispatch_id = d.id),
	du.id, du.name, d.dispatched_at, lu.id, lu.name, d.delivered_at, d.version
	FROM dispatches d
	JOIN branches b ON b.id = d.branch_id
	JOIN customers c ON c.id = d.customer_id
	LEFT JOIN invoices inv ON inv.id = d.invoice_id
	JOIN users du ON du.id = d.dispatched_by
	LEFT JOIN users lu ON lu.id = d.delivered_by`

func scanDispatch(row pgx.Row) (Dispatch, error) {
	var (
		d     Dispatch
		lID   *uuid.UUID
		lName *string
	)
	err := row.Scan(&d.ID, &d.Number, &d.Branch.ID, &d.Branch.Name, &d.Branch.Code, &d.BusinessEntityID,
		&d.Customer.ID, &d.Customer.Name, &d.PlaceOfSupplyState, &d.SupplyStatus, &d.StockPostedAt,
		&d.InvoiceID, &d.InvoiceNumber, &d.Notes, &d.LineCount,
		&d.DispatchedBy.ID, &d.DispatchedBy.Name, &d.DispatchedAt, &lID, &lName, &d.DeliveredAt, &d.Version)
	if err != nil {
		return d, err
	}
	d.DeliveredBy = optRef(lID, lName)
	return d, nil
}

func loadDispatchLines(ctx context.Context, tx pgx.Tx, dispatchID uuid.UUID) ([]DispatchLine, error) {
	rows, err := tx.Query(ctx, `SELECT dl.id, dl.order_id, o.number, dl.order_item_id, dl.variant_id,
			oi.sku, oi.name, oi.unit_id, oi.unit_code, dl.qty::text
		FROM dispatch_lines dl
		JOIN orders o ON o.id = dl.order_id
		JOIN order_items oi ON oi.id = dl.order_item_id
		WHERE dl.dispatch_id = $1
		ORDER BY o.created_at, oi.position, dl.id`, dispatchID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DispatchLine, error) {
		var (
			l   DispatchLine
			qty string
		)
		err := r.Scan(&l.ID, &l.OrderID, &l.OrderNumber, &l.OrderItemID, &l.VariantID,
			&l.SKU, &l.Name, &l.Unit.ID, &l.Unit.Code, &qty)
		l.Qty = money.FormatDB(qty)
		return l, err
	})
}

func loadDispatch(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Dispatch, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM dispatches WHERE id = $1 FOR UPDATE`, id); err != nil {
			return Dispatch{}, err
		}
	}
	d, err := scanDispatch(tx.QueryRow(ctx, dispatchSelect+` WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errDispatchNotFound()
	}
	if err != nil {
		return d, err
	}
	d.Lines, err = loadDispatchLines(ctx, tx, id)
	return d, err
}

func invoiceLineSpec(l Line, qty decimal.Decimal, orderID uuid.UUID, dispatchLineID *uuid.UUID) billing.OrderInvoiceLine {
	out := billing.OrderInvoiceLine{
		OrderID:        orderID,
		OrderItemID:    l.ID,
		DispatchLineID: dispatchLineID,
		VariantID:      l.VariantID,
		Qty:            qty,
		Snapshot: billing.PriceSnapshot{
			UnitPrice:     decimal.RequireFromString(l.UnitPrice),
			StandardPrice: decimal.RequireFromString(l.StandardPrice),
			Source:        l.PriceSource,
			RefID:         l.PriceSourceRefID,
			Overridden:    l.PriceOverridden,
		},
	}
	if l.DiscountPercent != nil {
		p := decimal.RequireFromString(*l.DiscountPercent)
		out.DiscountPercent = &p
	} else if !isZero(l.Discount) {
		lineQty := decimal.RequireFromString(l.Qty)
		lineDisc := decimal.RequireFromString(l.Discount)
		if qty.Equal(lineQty) {
			out.DiscountAmount = &lineDisc
		} else {
			d := lineDisc.Mul(qty).Div(lineQty).Round(2)
			out.DiscountAmount = &d
		}
	}
	return out
}

func (s *Service) invoiceOrderAtConfirm(ctx context.Context, tx pgx.Tx, o Order, overrideCredit bool) error {
	lines := make([]billing.OrderInvoiceLine, len(o.Lines))
	for i, l := range o.Lines {
		lines[i] = invoiceLineSpec(l, decimal.RequireFromString(l.Qty), o.ID, nil)
	}
	var custID *uuid.UUID
	if o.Customer != nil {
		id := o.Customer.ID
		custID = &id
	}
	if _, err := s.billing.CreateOrderInvoiceTx(ctx, tx, billing.OrderInvoiceInput{
		BranchID:            o.Branch.ID,
		CustomerID:          custID,
		CustomerName:        o.CustomerName,
		CustomerPhone:       o.CustomerPhone,
		Notes:               o.Notes,
		Lines:               lines,
		OverrideCreditLimit: overrideCredit,
	}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE order_items SET invoiced_qty = qty WHERE order_id = $1`, o.ID); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE orders SET invoice_status = 'full' WHERE id = $1`, o.ID)
	return err
}

type cleanDispatchLine struct {
	orderID     uuid.UUID
	orderItemID uuid.UUID
	qty         decimal.Decimal
}

func parseDispatchLines(branchID uuid.UUID, notes string, raw []DispatchLineInput, f httpx.FieldErrors) []cleanDispatchLine {
	if branchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if len([]rune(strings.TrimSpace(notes))) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	if len(raw) == 0 || len(raw) > maxLines {
		f.Add("lines", fmt.Sprintf("Add 1–%d lines.", maxLines))
		return nil
	}
	seen := map[uuid.UUID]bool{}
	out := make([]cleanDispatchLine, len(raw))
	for i, l := range raw {
		field := func(name string) string { return fmt.Sprintf("lines[%d].%s", i, name) }
		if l.OrderID == uuid.Nil {
			f.Add(field("order_id"), "Choose an order.")
		}
		if l.OrderItemID == uuid.Nil {
			f.Add(field("order_item_id"), "Choose an order line.")
		} else if seen[l.OrderItemID] {
			f.Add(field("order_item_id"), "This order line is listed twice.")
		}
		seen[l.OrderItemID] = true
		q, err := money.Parse(l.Qty, money.Spec{MaxScale: 4, Max: &maxQty})
		switch {
		case err != nil:
			f.Add(field("qty"), err.Error())
		case !q.IsPositive():
			f.Add(field("qty"), "Enter a quantity above zero.")
		}
		out[i] = cleanDispatchLine{orderID: l.OrderID, orderItemID: l.OrderItemID, qty: q}
	}
	return out
}

func branchEntityToday(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (uuid.UUID, time.Time, error) {
	var (
		entityID uuid.UUID
		today    time.Time
		active   bool
	)
	err := tx.QueryRow(ctx, `SELECT business_entity_id, (now() AT TIME ZONE timezone)::date,
		status = 'active' AND archived_at IS NULL FROM branches WHERE id = $1`, branchID).
		Scan(&entityID, &today, &active)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, time.Time{}, rowops.FieldErr("branch_id", "Branch not found.")
	}
	if err != nil {
		return uuid.Nil, time.Time{}, err
	}
	if !active {
		return uuid.Nil, time.Time{}, rowops.FieldErr("branch_id", "This branch is inactive or archived.")
	}
	return entityID, today, nil
}

// syncOrderDerivedStatuses recomputes supply_status, invoice_status, and
// transitions to completed when all quantities are supplied and invoiced.
func syncOrderDerivedStatuses(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, reason string) error {
	var (
		curStatus, curSupply       string
		allDispatched, allInvoiced bool
		anyInvoiced                bool
	)
	if err := tx.QueryRow(ctx, `SELECT o.status, o.supply_status,
			bool_and(i.dispatched_qty = i.qty),
			bool_and(i.invoiced_qty = i.qty),
			bool_or(i.invoiced_qty > 0)
		FROM orders o JOIN order_items i ON i.order_id = o.id
		WHERE o.id = $1 GROUP BY o.id`, orderID).
		Scan(&curStatus, &curSupply, &allDispatched, &allInvoiced, &anyInvoiced); err != nil {
		return err
	}

	rows, err := tx.Query(ctx, `SELECT DISTINCT d.supply_status FROM dispatch_lines dl
		JOIN dispatches d ON d.id = dl.dispatch_id WHERE dl.order_id = $1`, orderID)
	if err != nil {
		return err
	}
	has := map[string]bool{}
	var st string
	if _, err := pgx.ForEachRow(rows, []any{&st}, func() error { has[st] = true; return nil }); err != nil {
		return err
	}

	nextSupply := "not_supplied"
	switch {
	case curSupply == "uncertain" || has["uncertain"]:
		nextSupply = "uncertain"
	case has["delivery_failed"] && !has["in_transit"] && !has["supplied"]:
		nextSupply = "delivery_failed"
	case allDispatched && has["supplied"] && !has["in_transit"] && !has["delivery_failed"]:
		nextSupply = "supplied"
	case has["in_transit"]:
		nextSupply = "in_transit"
	case has["supplied"]:
		nextSupply = "partially_supplied"
	}

	nextInvoice := "none"
	switch {
	case allInvoiced:
		nextInvoice = "full"
	case anyInvoiced:
		nextInvoice = "partial"
	}

	nextStatus := curStatus
	switch {
	case nextSupply == "supplied" && allInvoiced && open(curStatus):
		nextStatus = StatusCompleted
	case curStatus == StatusConfirmed && len(has) > 0:
		nextStatus = StatusInProgress
	}

	if _, err := tx.Exec(ctx, `UPDATE orders SET
			supply_status = $2,
			supply_status_changed_at = CASE WHEN supply_status IS DISTINCT FROM $2 THEN now() ELSE supply_status_changed_at END,
			invoice_status = $3,
			status = $4,
			version = version + 1
		WHERE id = $1`, orderID, nextSupply, nextInvoice, nextStatus); err != nil {
		return err
	}
	if nextStatus != curStatus || reason != "" {
		return recordStatus(ctx, tx, orderID, &curStatus, nextStatus, reason)
	}
	return nil
}

// CreateDispatch dispatches full or partial quantities of one or more orders
// for the same customer in branch_id (R10), posts stock at dispatch where C2
// requires it, and finalises the dispatch's invoice at the legal point (R9).
func (s *Service) CreateDispatch(ctx context.Context, in DispatchInput) (Dispatch, error) {
	f := httpx.FieldErrors{}
	lines := parseDispatchLines(in.BranchID, in.Notes, in.Lines, f)
	if err := f.Err(); err != nil {
		return Dispatch{}, err
	}
	if !allowedIn(ctx, permissions.OrderDispatch, in.BranchID) {
		return Dispatch{}, errBranchDenied()
	}

	orderIDs := []uuid.UUID{}
	for _, l := range lines {
		if !slices.Contains(orderIDs, l.orderID) {
			orderIDs = append(orderIDs, l.orderID)
		}
	}
	slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

	var out Dispatch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		entityID, today, err := branchEntityToday(ctx, tx, in.BranchID)
		if err != nil {
			return err
		}

		ordersMap := make(map[uuid.UUID]Order, len(orderIDs))
		typesMap := make(map[uuid.UUID]OrderType, len(orderIDs))
		itemsMap := map[uuid.UUID]Line{}
		var (
			custID *uuid.UUID
			base   *Order
		)
		for _, oid := range orderIDs {
			o, err := loadOrder(ctx, tx, oid, true)
			if err != nil {
				return err
			}
			if o.Branch.ID != in.BranchID {
				return rowops.FieldErr("branch_id", "Every order in a dispatch must belong to the chosen branch.")
			}
			if !open(o.Status) {
				return errStatus(o, "dispatched")
			}
			ot, err := loadType(ctx, tx, o.Type.ID)
			if err != nil {
				return err
			}
			if !ot.RequiresDelivery {
				return apperr.Conflict("INVALID_TRANSITION", "Pickup and walk-in orders must use handover instead of dispatch.")
			}
			if o.Customer == nil {
				return apperr.Validation("VALIDATION_FAILED", "Delivery orders must have a customer.")
			}
			if base == nil {
				base = &o
				id := o.Customer.ID
				custID = &id
			} else {
				if o.Customer.ID != *custID || o.DocKind != base.DocKind ||
					o.PlaceOfSupplyState != base.PlaceOfSupplyState || o.InterState != base.InterState ||
					o.PricingTaxMode != base.PricingTaxMode {
					return apperr.Conflict("CONSOLIDATION_MISMATCH",
						"Orders in one dispatch must share the same customer, document kind and tax treatment.")
				}
			}
			ordersMap[oid] = o
			typesMap[oid] = ot
			for _, it := range o.Lines {
				itemsMap[it.ID] = it
			}
		}

		for i, l := range lines {
			o := ordersMap[l.orderID]
			it, ok := itemsMap[l.orderItemID]
			if !ok {
				return rowops.FieldErr(fmt.Sprintf("lines[%d].order_item_id", i), "Order line not found on this order.")
			}
			belongs := false
			for _, ol := range o.Lines {
				if ol.ID == it.ID {
					belongs = true
					break
				}
			}
			if !belongs {
				return rowops.FieldErr(fmt.Sprintf("lines[%d].order_item_id", i), "This line does not belong to that order.")
			}
			ordered := decimal.RequireFromString(it.Qty)
			dispatched := decimal.RequireFromString(it.DispatchedQty)
			rem := ordered.Sub(dispatched)
			if l.qty.GreaterThan(rem) {
				return apperr.Conflict("OVER_DISPATCH",
					fmt.Sprintf("%s has only %s left to dispatch.", it.SKU, money.Format(rem))).
					WithDetails(map[string]any{
						"order_id": l.orderID, "order_item_id": l.orderItemID, "sku": it.SKU,
						"remaining_qty": money.Format(rem), "requested_qty": money.Format(l.qty),
					})
			}
		}

		itemIDs := make([]uuid.UUID, 0, len(lines))
		for _, l := range lines {
			itemIDs = append(itemIDs, l.orderItemID)
		}
		if err := ensureNoPendingDraftInvoice(ctx, tx, itemIDs); err != nil {
			return err
		}

		number, err := numbering.Next(ctx, tx, rowops.Tenancy(ctx).TenantID, entityID, numbering.Dispatch, today)
		if err != nil {
			return err
		}
		dispatchID := uuid.Must(uuid.NewV7())
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `INSERT INTO dispatches (id, tenant_id, number, branch_id, business_entity_id,
				customer_id, place_of_supply_state, notes, dispatched_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			dispatchID, t.TenantID, number, in.BranchID, entityID, *custID, base.PlaceOfSupplyState,
			strings.TrimSpace(in.Notes), t.UserID); err != nil {
			return err
		}

		var (
			consume        []inventory.ConsumeLine
			moves          []inventory.Movement
			stockOrderIDs  []uuid.UUID
			invLines       []billing.OrderInvoiceLine
			invItemUpdates []struct {
				itemID uuid.UUID
				qty    decimal.Decimal
			}
		)

		for _, l := range lines {
			it := itemsMap[l.orderItemID]
			ot := typesMap[l.orderID]
			dlID := uuid.Must(uuid.NewV7())
			if _, err := tx.Exec(ctx, `INSERT INTO dispatch_lines (id, tenant_id, dispatch_id, order_id, order_item_id,
					variant_id, qty) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
				dlID, t.TenantID, dispatchID, l.orderID, l.orderItemID, it.VariantID, l.qty); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE order_items SET dispatched_qty = dispatched_qty + $2 WHERE id = $1`,
				l.orderItemID, l.qty); err != nil {
				return err
			}

			if ot.StockDeductionPoint == "dispatch" {
				consume = append(consume, inventory.ConsumeLine{OrderItemID: l.orderItemID, Qty: l.qty})
				moves = append(moves, inventory.Movement{
					BranchID: in.BranchID, VariantID: it.VariantID, Qty: l.qty.Neg(), Type: inventory.MoveDispatch,
				})
				if !slices.Contains(stockOrderIDs, l.orderID) {
					stockOrderIDs = append(stockOrderIDs, l.orderID)
				}
			}

			newDispatched := decimal.RequireFromString(it.DispatchedQty).Add(l.qty)
			alreadyInvoiced := decimal.RequireFromString(it.InvoicedQty)
			toInvoice := newDispatched.Sub(alreadyInvoiced)
			if toInvoice.IsPositive() {
				dlRef := dlID
				invLines = append(invLines, invoiceLineSpec(it, toInvoice, l.orderID, &dlRef))
				invItemUpdates = append(invItemUpdates, struct {
					itemID uuid.UUID
					qty    decimal.Decimal
				}{itemID: it.ID, qty: toInvoice})
			}
		}

		if len(moves) > 0 {
			if err := inventory.ConsumeOrderLines(ctx, tx, in.BranchID, consume); err != nil {
				return err
			}
			if err := inventory.Post(ctx, tx, inventory.Source{Type: "dispatch", ID: dispatchID}, moves,
				inventory.PostOptions{AllowNegative: in.AllowNegativeStock}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE dispatches SET stock_posted_at = now() WHERE id = $1`, dispatchID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET stock_posted_at = COALESCE(stock_posted_at, now()) WHERE id = ANY($1)`,
				stockOrderIDs); err != nil {
				return err
			}
		}

		if len(invLines) > 0 {
			inv, err := s.billing.CreateOrderInvoiceTx(ctx, tx, billing.OrderInvoiceInput{
				BranchID:            in.BranchID,
				CustomerID:          custID,
				CustomerName:        base.CustomerName,
				CustomerPhone:       base.CustomerPhone,
				Notes:               strings.TrimSpace(in.Notes),
				Lines:               invLines,
				OverrideCreditLimit: in.OverrideCreditLimit,
			})
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE dispatches SET invoice_id = $2 WHERE id = $1`, dispatchID, inv.ID); err != nil {
				return err
			}
			for _, u := range invItemUpdates {
				if _, err := tx.Exec(ctx, `UPDATE order_items SET invoiced_qty = invoiced_qty + $2 WHERE id = $1`,
					u.itemID, u.qty); err != nil {
					return err
				}
			}
		}

		for _, oid := range orderIDs {
			if err := syncOrderDerivedStatuses(ctx, tx, oid, "Dispatched in "+number+"."); err != nil {
				return err
			}
		}

		if out, err = loadDispatch(ctx, tx, dispatchID, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "dispatch.created", "dispatch", dispatchID, nil, map[string]any{
			"number": number, "branch_id": in.BranchID, "orders": orderIDs, "invoice_id": out.InvoiceID,
			"stock_posted": len(moves) > 0,
		})
	})
	return out, err
}

// DeliverDispatch confirms delivery of an in-transit dispatch, deducting stock
// at delivery for order types configured with stock_deduction_point = delivery (C2).
func (s *Service) DeliverDispatch(ctx context.Context, dispatchID uuid.UUID, in DeliverInput) (Dispatch, error) {
	if in.Version == nil {
		return Dispatch{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	if len([]rune(strings.TrimSpace(in.Reason))) > 500 {
		return Dispatch{}, rowops.FieldErr("reason", "Use at most 500 characters.")
	}
	var out Dispatch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		d, err := loadDispatch(ctx, tx, dispatchID, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.OrderView, d.Branch.ID) {
			return errDispatchNotFound()
		}
		if !allowedIn(ctx, permissions.OrderDispatch, d.Branch.ID) {
			return errBranchDenied()
		}
		if d.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if d.SupplyStatus != "in_transit" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This dispatch is %s, so it can't be marked delivered.", d.SupplyStatus))
		}
		// A dispatch on an active delivery run is closed through its stop, so
		// the stop's returns, COD and failure handling cannot be bypassed.
		var activeStop bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM delivery_stops
				WHERE dispatch_id = $1 AND status IN ('pending', 'out'))`, d.ID).Scan(&activeStop); err != nil {
			return err
		}
		if activeStop {
			return apperr.Conflict("DISPATCH_ON_DELIVERY_RUN",
				fmt.Sprintf("Dispatch %s is on an active delivery run. Close it from the delivery stop.", d.Number))
		}

		orderIDs := []uuid.UUID{}
		for _, dl := range d.Lines {
			if !slices.Contains(orderIDs, dl.OrderID) {
				orderIDs = append(orderIDs, dl.OrderID)
			}
		}
		slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

		typesMap := make(map[uuid.UUID]OrderType, len(orderIDs))
		for _, oid := range orderIDs {
			o, err := loadOrder(ctx, tx, oid, true)
			if err != nil {
				return err
			}
			ot, err := loadType(ctx, tx, o.Type.ID)
			if err != nil {
				return err
			}
			typesMap[oid] = ot
		}

		var (
			consume       []inventory.ConsumeLine
			moves         []inventory.Movement
			stockOrderIDs []uuid.UUID
		)
		for _, dl := range d.Lines {
			if typesMap[dl.OrderID].StockDeductionPoint != "delivery" {
				continue
			}
			q := decimal.RequireFromString(dl.Qty)
			consume = append(consume, inventory.ConsumeLine{OrderItemID: dl.OrderItemID, Qty: q})
			moves = append(moves, inventory.Movement{
				BranchID: d.Branch.ID, VariantID: dl.VariantID, Qty: q.Neg(), Type: inventory.MoveDelivery,
			})
			if !slices.Contains(stockOrderIDs, dl.OrderID) {
				stockOrderIDs = append(stockOrderIDs, dl.OrderID)
			}
		}
		if len(moves) > 0 {
			if err := inventory.ConsumeOrderLines(ctx, tx, d.Branch.ID, consume); err != nil {
				return err
			}
			if err := inventory.Post(ctx, tx, inventory.Source{Type: "dispatch", ID: dispatchID}, moves,
				inventory.PostOptions{AllowNegative: in.AllowNegativeStock}); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE dispatches SET stock_posted_at = COALESCE(stock_posted_at, now()) WHERE id = $1`,
				dispatchID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET stock_posted_at = COALESCE(stock_posted_at, now()) WHERE id = ANY($1)`,
				stockOrderIDs); err != nil {
				return err
			}
		}

		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE dispatches SET supply_status = 'supplied', delivered_by = $2,
				delivered_at = now(), version = version + 1 WHERE id = $1`, dispatchID, t.UserID); err != nil {
			return err
		}

		note := "Delivered " + d.Number + "."
		if r := strings.TrimSpace(in.Reason); r != "" {
			note = r
		}
		for _, oid := range orderIDs {
			if err := syncOrderDerivedStatuses(ctx, tx, oid, note); err != nil {
				return err
			}
		}

		if out, err = loadDispatch(ctx, tx, dispatchID, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "dispatch.delivered", "dispatch", dispatchID,
			map[string]any{"supply_status": "in_transit"},
			map[string]any{"supply_status": "supplied", "stock_posted": len(moves) > 0})
	})
	return out, err
}

// HandoverOrder completes a pickup or walk-in bulk order at handover (C2, R9):
// deducts stock, consumes reservations, finalises the invoice if not already
// invoiced, records payments (mandatory in full for walk-ins), and marks the
// order supplied and completed.
func (s *Service) HandoverOrder(ctx context.Context, orderID uuid.UUID, in HandoverInput) (Order, error) {
	if len([]rune(strings.TrimSpace(in.Notes))) > 2000 {
		return Order{}, rowops.FieldErr("notes", "Use at most 2000 characters.")
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockForChange(ctx, tx, orderID, permissions.OrderDispatch, in.Version)
		if err != nil {
			return err
		}
		if !open(before.Status) {
			return errStatus(before, "handed over")
		}
		ot, err := loadType(ctx, tx, before.Type.ID)
		if err != nil {
			return err
		}
		if ot.RequiresDelivery {
			return apperr.Conflict("INVALID_TRANSITION", "Delivery orders must be dispatched via dispatches.")
		}
		if before.SupplyStatus != "not_supplied" {
			return apperr.Conflict("ORDER_LOCKED", "This order has already been supplied.")
		}

		handoverItems := make([]uuid.UUID, 0, len(before.Lines))
		for _, l := range before.Lines {
			handoverItems = append(handoverItems, l.ID)
		}
		if err := ensureNoPendingDraftInvoice(ctx, tx, handoverItems); err != nil {
			return err
		}

		consume := make([]inventory.ConsumeLine, len(before.Lines))
		moves := make([]inventory.Movement, len(before.Lines))
		var invLines []billing.OrderInvoiceLine
		for i, l := range before.Lines {
			q := decimal.RequireFromString(l.Qty)
			consume[i] = inventory.ConsumeLine{OrderItemID: l.ID, Qty: q}
			moves[i] = inventory.Movement{BranchID: before.Branch.ID, VariantID: l.VariantID, Qty: q.Neg(), Type: inventory.MoveHandover}
			remInv := q.Sub(decimal.RequireFromString(l.InvoicedQty))
			if remInv.IsPositive() {
				invLines = append(invLines, invoiceLineSpec(l, remInv, before.ID, nil))
			}
		}

		if err := inventory.ConsumeOrderLines(ctx, tx, before.Branch.ID, consume); err != nil {
			return err
		}
		if err := inventory.Post(ctx, tx, inventory.Source{Type: "order", ID: before.ID}, moves,
			inventory.PostOptions{AllowNegative: in.AllowNegativeStock}); err != nil {
			return err
		}

		var custID *uuid.UUID
		if before.Customer != nil {
			id := before.Customer.ID
			custID = &id
		}
		if len(invLines) == 0 && len(in.Payments) > 0 {
			return apperr.Conflict("ORDER_ALREADY_INVOICED",
				"This order is already fully invoiced. Record the payment against its invoice.")
		}
		if len(invLines) > 0 {
			notes := before.Notes
			if strings.TrimSpace(in.Notes) != "" {
				notes = strings.TrimSpace(in.Notes)
			}
			if _, err := s.billing.CreateOrderInvoiceTx(ctx, tx, billing.OrderInvoiceInput{
				BranchID:            before.Branch.ID,
				CustomerID:          custID,
				CustomerName:        before.CustomerName,
				CustomerPhone:       before.CustomerPhone,
				Notes:               notes,
				Lines:               invLines,
				Payments:            in.Payments,
				OverrideCreditLimit: in.OverrideCreditLimit,
			}); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE order_items SET dispatched_qty = qty, invoiced_qty = qty WHERE order_id = $1`,
			orderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET status = 'completed', supply_status = 'supplied',
				supply_status_changed_at = now(), stock_posted_at = now(), invoice_status = 'full',
				version = version + 1 WHERE id = $1`, orderID); err != nil {
			return err
		}
		prev := before.Status
		if err := recordStatus(ctx, tx, orderID, &prev, StatusCompleted, "Handed over."); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, orderID, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.handed_over", "order", orderID,
			map[string]any{"status": prev, "supply_status": before.SupplyStatus},
			map[string]any{"status": StatusCompleted, "supply_status": "supplied", "invoice_status": "full"})
	})
	return out, err
}

// SetSupplyStatus sets supply_status to uncertain with a mandatory reason (R3).
func (s *Service) SetSupplyStatus(ctx context.Context, orderID uuid.UUID, in SupplyStatusInput) (Order, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	resolve := in.SupplyStatus == "resolved"
	if in.SupplyStatus != "uncertain" && !resolve {
		f.Add("supply_status", "Use uncertain, or resolved to clear it.")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		f.Add("reason", "Say what you found out about the supply.")
	} else if len([]rune(reason)) > 500 {
		f.Add("reason", "Use at most 500 characters.")
	}
	if err := f.Err(); err != nil {
		return Order{}, err
	}
	if resolve {
		return s.resolveSupplyStatus(ctx, orderID, *in.Version, reason)
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockForChange(ctx, tx, orderID, permissions.OrderSupplyUncertain, in.Version)
		if err != nil {
			return err
		}
		if before.Status == StatusDraft || before.Status == StatusCancelled {
			return errStatus(before, "marked uncertain")
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET supply_status = 'uncertain', supply_status_changed_at = now(),
				version = version + 1 WHERE id = $1`, orderID); err != nil {
			return err
		}
		if err := recordStatus(ctx, tx, orderID, &before.Status, before.Status, "Supply status uncertain: "+reason); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, orderID, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.supply_status_uncertain", "order", orderID,
			map[string]any{"supply_status": before.SupplyStatus},
			map[string]any{"supply_status": "uncertain", "reason": reason})
	})
	return out, err
}

// resolveSupplyStatus clears an uncertain supply status once a reviewer has
// established the facts (R3): the flag on the order and on its dispatches is
// dropped and the order's supply status is derived from the dispatches again.
func (s *Service) resolveSupplyStatus(ctx context.Context, orderID uuid.UUID, version int, reason string) (Order, error) {
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockForChange(ctx, tx, orderID, permissions.InvoiceReview, &version)
		if err != nil {
			return err
		}
		if before.SupplyStatus != "uncertain" {
			return apperr.Conflict("INVALID_TRANSITION",
				fmt.Sprintf("Supply status is %s, so there is nothing to resolve.", before.SupplyStatus))
		}
		// Dispatches flagged uncertain go back to in transit; they are then
		// closed through delivery or failure like any other dispatch.
		if _, err := tx.Exec(ctx, `UPDATE dispatches d SET supply_status = 'in_transit', version = version + 1
			WHERE d.supply_status = 'uncertain'
			  AND EXISTS (SELECT 1 FROM dispatch_lines dl WHERE dl.dispatch_id = d.id AND dl.order_id = $1)`,
			orderID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET supply_status = 'not_supplied' WHERE id = $1`, orderID); err != nil {
			return err
		}
		if err := syncOrderDerivedStatuses(ctx, tx, orderID, "Supply status resolved: "+reason); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET supply_status_changed_at = now(), version = version + 1
			WHERE id = $1`, orderID); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, orderID, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.supply_status_resolved", "order", orderID,
			map[string]any{"supply_status": "uncertain"},
			map[string]any{"supply_status": out.SupplyStatus, "reason": reason})
	})
	return out, err
}

// CreateEarlyInvoice issues a finalised invoice for order lines earlier than
// the order type's legal issuance point (A3, R3, R9, R10), locking transfers.
func (s *Service) CreateEarlyInvoice(ctx context.Context, in EarlyInvoiceInput) (billing.InvoiceDetail, error) {
	f := httpx.FieldErrors{}
	lines := parseDispatchLines(in.BranchID, "", in.Lines, f)
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		f.Add("reason", "Say why this invoice is being issued early.")
	} else if len([]rune(reason)) > 500 {
		f.Add("reason", "Use at most 500 characters.")
	}
	if err := f.Err(); err != nil {
		return billing.InvoiceDetail{}, err
	}
	if !allowedIn(ctx, permissions.InvoiceCreateEarly, in.BranchID) {
		return billing.InvoiceDetail{}, errBranchDenied()
	}

	orderIDs := []uuid.UUID{}
	for _, l := range lines {
		if !slices.Contains(orderIDs, l.orderID) {
			orderIDs = append(orderIDs, l.orderID)
		}
	}
	slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

	var out billing.InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		ordersMap := make(map[uuid.UUID]Order, len(orderIDs))
		itemsMap := map[uuid.UUID]Line{}
		var (
			custID *uuid.UUID
			base   *Order
		)
		for _, oid := range orderIDs {
			o, err := loadOrder(ctx, tx, oid, true)
			if err != nil {
				return err
			}
			if o.Branch.ID != in.BranchID {
				return rowops.FieldErr("branch_id", "Every order must belong to the chosen branch.")
			}
			if !open(o.Status) {
				return errStatus(o, "invoiced early")
			}
			if o.Customer == nil {
				return apperr.Validation("VALIDATION_FAILED", "Early invoicing requires a customer on the order.")
			}
			if base == nil {
				base = &o
				id := o.Customer.ID
				custID = &id
			} else if o.Customer.ID != *custID || o.DocKind != base.DocKind ||
				o.PlaceOfSupplyState != base.PlaceOfSupplyState || o.InterState != base.InterState ||
				o.PricingTaxMode != base.PricingTaxMode {
				return apperr.Conflict("CONSOLIDATION_MISMATCH",
					"Orders on one invoice must share the same customer, document kind and tax treatment.")
			}
			ordersMap[oid] = o
			for _, it := range o.Lines {
				itemsMap[it.ID] = it
			}
		}

		invLines := make([]billing.OrderInvoiceLine, len(lines))
		for i, l := range lines {
			o := ordersMap[l.orderID]
			it, ok := itemsMap[l.orderItemID]
			if !ok {
				return rowops.FieldErr(fmt.Sprintf("lines[%d].order_item_id", i), "Order line not found on this order.")
			}
			belongs := false
			for _, ol := range o.Lines {
				if ol.ID == it.ID {
					belongs = true
					break
				}
			}
			if !belongs {
				return rowops.FieldErr(fmt.Sprintf("lines[%d].order_item_id", i), "This line does not belong to that order.")
			}
			rem := decimal.RequireFromString(it.Qty).Sub(decimal.RequireFromString(it.InvoicedQty))
			if l.qty.GreaterThan(rem) {
				return apperr.Conflict("OVER_INVOICED",
					fmt.Sprintf("%s has only %s left to invoice.", it.SKU, money.Format(rem))).
					WithDetails(map[string]any{
						"order_id": l.orderID, "order_item_id": l.orderItemID, "sku": it.SKU,
						"remaining_qty": money.Format(rem), "requested_qty": money.Format(l.qty),
					})
			}
			invLines[i] = invoiceLineSpec(it, l.qty, l.orderID, nil)
		}

		var err error
		out, err = s.billing.CreateOrderInvoiceTx(ctx, tx, billing.OrderInvoiceInput{
			BranchID:            in.BranchID,
			CustomerID:          custID,
			CustomerName:        base.CustomerName,
			CustomerPhone:       base.CustomerPhone,
			IsEarly:             true,
			EarlyReason:         reason,
			Lines:               invLines,
			OverrideCreditLimit: in.OverrideCreditLimit,
		})
		if err != nil {
			return err
		}
		for _, l := range lines {
			if _, err := tx.Exec(ctx, `UPDATE order_items SET invoiced_qty = invoiced_qty + $2 WHERE id = $1`,
				l.orderItemID, l.qty); err != nil {
				return err
			}
		}
		for _, oid := range orderIDs {
			if err := syncOrderDerivedStatuses(ctx, tx, oid, "Early invoice issued ("+*out.Number+"): "+reason); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}

// ─────────────────────────────── Reading ───────────────────────────────

var DispatchListSpec = listq.Spec{
	Sorts: map[string]string{
		"dispatched_at": "d.dispatched_at", "delivered_at": "d.delivered_at", "number": "d.number", "supply_status": "d.supply_status",
	},
	DefaultSort: "-dispatched_at",
	IDColumn:    "d.id",
}

type DispatchFilter struct {
	BranchID       *uuid.UUID
	CustomerID     *uuid.UUID
	OrderID        *uuid.UUID
	SupplyStatuses []string
	From, To       *time.Time
}

func (s *Service) Dispatches(ctx context.Context, p listq.Params, f DispatchFilter) ([]Dispatch, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("d.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		w.Add("d.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("d.customer_id = ?", *f.CustomerID)
	}
	if f.OrderID != nil {
		w.Add("EXISTS(SELECT 1 FROM dispatch_lines dl WHERE dl.dispatch_id = d.id AND dl.order_id = ?)", *f.OrderID)
	}
	if len(f.SupplyStatuses) > 0 {
		w.Add("d.supply_status = ANY(?)", f.SupplyStatuses)
	}
	if f.From != nil {
		w.Add("(d.dispatched_at AT TIME ZONE b.timezone)::date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("(d.dispatched_at AT TIME ZONE b.timezone)::date <= ?", *f.To)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(d.number ILIKE ? OR c.name ILIKE ?)", like, like)
	}
	out := []Dispatch{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		const from = ` FROM dispatches d JOIN branches b ON b.id = d.branch_id JOIN customers c ON c.id = d.customer_id `
		if err := tx.QueryRow(ctx, `SELECT count(*)`+from+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, dispatchSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Dispatch, error) { return scanDispatch(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) Dispatch(ctx context.Context, id uuid.UUID) (Dispatch, error) {
	var d Dispatch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		d, err = loadDispatch(ctx, tx, id, false)
		if err == nil && !allowedIn(ctx, permissions.OrderView, d.Branch.ID) {
			err = errDispatchNotFound()
		}
		return err
	})
	return d, err
}

// ensureNoPendingDraftInvoice blocks supply while an order line is covered by
// a draft invoice (R9/R10): drafts reserve invoiced_qty without being a legal
// invoice, so goods leaving now would go out with no finalised invoice.
func ensureNoPendingDraftInvoice(ctx context.Context, tx pgx.Tx, orderItemIDs []uuid.UUID) error {
	if len(orderItemIDs) == 0 {
		return nil
	}
	var draftID *uuid.UUID
	err := tx.QueryRow(ctx, `SELECT inv.id FROM invoice_items ii
		JOIN invoices inv ON inv.id = ii.invoice_id
		WHERE ii.order_item_id = ANY($1) AND inv.status = 'draft'
		ORDER BY inv.created_at LIMIT 1`, orderItemIDs).Scan(&draftID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return apperr.Conflict("DRAFT_INVOICE_PENDING",
		"A draft invoice covers these order lines. Finalise or discard it before the goods leave.").
		WithDetails(map[string]any{"invoice_id": draftID})
}
