package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type DraftLineInput struct {
	OrderID     uuid.UUID `json:"order_id"`
	OrderItemID uuid.UUID `json:"order_item_id"`
	Qty         string    `json:"qty"`
}

type DraftInvoiceInput struct {
	BranchID uuid.UUID        `json:"branch_id"`
	DueDate  *string          `json:"due_date"`
	Notes    string           `json:"notes"`
	Lines    []DraftLineInput `json:"lines"`
}

type DraftInvoicePatch struct {
	Version *int                   `json:"version"`
	DueDate httpx.Optional[string] `json:"due_date"`
	Notes   *string                `json:"notes"`
}

type FinaliseInvoiceInput struct {
	Version             *int `json:"version"`
	OverrideCreditLimit bool `json:"override_credit_limit"`
}

type DiscardInvoiceInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type cleanDraftLine struct {
	orderID     uuid.UUID
	orderItemID uuid.UUID
	qty         decimal.Decimal
}

func parseDraftLines(branchID uuid.UUID, notes string, raw []DraftLineInput, f httpx.FieldErrors) []cleanDraftLine {
	if branchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if len([]rune(strings.TrimSpace(notes))) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	if len(raw) == 0 || len(raw) > 200 {
		f.Add("lines", "Add 1–200 lines.")
		return nil
	}
	seen := make(map[uuid.UUID]bool, len(raw))
	out := make([]cleanDraftLine, len(raw))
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
		q, err := money.Parse(l.Qty, money.Price)
		switch {
		case err != nil:
			f.Add(field("qty"), err.Error())
		case !q.IsPositive():
			f.Add(field("qty"), "Enter a quantity above zero.")
		}
		out[i] = cleanDraftLine{orderID: l.OrderID, orderItemID: l.OrderItemID, qty: q}
	}
	return out
}

// CreateDraftInvoice creates a draft bulk invoice (number NULL, R2) from
// un-invoiced order lines, locking those quantities via order_items.invoiced_qty
// (R10) without posting AR ledger entries until FinaliseInvoice.
func (s *Service) CreateDraftInvoice(ctx context.Context, in DraftInvoiceInput) (InvoiceDetail, error) {
	f := httpx.FieldErrors{}
	lines := parseDraftLines(in.BranchID, in.Notes, in.Lines, f)
	var explicitDue *time.Time
	if in.DueDate != nil && strings.TrimSpace(*in.DueDate) != "" {
		d, err := time.Parse(dateLayout, strings.TrimSpace(*in.DueDate))
		if err != nil {
			f.Add("due_date", "Use YYYY-MM-DD.")
		} else {
			explicitDue = &d
		}
	}
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}
	if !allowedIn(ctx, permissions.InvoiceManage, in.BranchID) {
		return InvoiceDetail{}, errBranchDenied()
	}

	orderIDs := make([]uuid.UUID, 0, len(lines))
	for _, l := range lines {
		if !slices.Contains(orderIDs, l.orderID) {
			orderIDs = append(orderIDs, l.orderID)
		}
	}
	slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })

	var out InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		orderLines, custID, custName, custPhone, err := loadAndValidateOrderLinesForDraft(ctx, tx, in.BranchID, orderIDs, lines)
		if err != nil {
			return err
		}

		deliveryState, err := OrderDeliveryStateTx(ctx, tx, orderIDs)
		if err != nil {
			return err
		}
		b, err := s.build(ctx, tx, buildOpts{branchID: in.BranchID, customerID: custID, channel: "bulk",
			deliveryState: deliveryState}, orderLines)
		if err != nil {
			return err
		}

		var (
			buy   buyer
			acc   receivables.Account
			dueDt *time.Time
		)
		name, phone := custName, custPhone
		if custID != nil {
			if buy, err = loadBuyer(ctx, tx, *custID); err != nil {
				return err
			}
			if acc, err = receivables.Lock(ctx, tx, *custID, "customer_id"); err != nil {
				return err
			}
			name, phone = buy.name, nil
			d := b.branch.Today
			if explicitDue != nil {
				d = *explicitDue
			} else if days := acc.EffectiveCreditDays(); days != nil {
				d = d.AddDate(0, 0, *days)
			}
			dueDt = &d
		} else if explicitDue != nil {
			dueDt = explicitDue
		}

		t := rowops.Tenancy(ctx)
		invoiceID := uuid.Must(uuid.NewV7())
		factsJSON, err := json.Marshal(b.prep.Facts)
		if err != nil {
			return err
		}
		d := b.prep.Decision
		ruleRows := d.Rows
		if ruleRows == nil {
			ruleRows = []string{}
		}

		if _, err := tx.Exec(ctx, `INSERT INTO invoices (id, tenant_id, doc_kind, channel, number, business_entity_id, branch_id,
				customer_id, customer_name, customer_phone, customer_gstin, invoice_date, due_date,
				supplier_gstin, supplier_state, supplier_regime, place_of_supply_state, inter_state,
				tax_rule_version, tax_rule_rows, tax_validation_status, tax_context, declaration, pricing_tax_mode,
				subtotal, cgst_total, sgst_total, igst_total, cess_total, tax_total, round_off, grand_total,
				amount_paid, payment_status, status, notes, created_by, discount_total)
			VALUES ($1, $2, $3, 'bulk', NULL, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16,
				$17, $18, $19, $20, $21, $22, $23, $24, $25, $26, $27, $28, $29, $30, 0, $31, 'draft', $32, $33, $34)`,
			invoiceID, t.TenantID, d.DocKind, b.prep.Supplier.BusinessEntityID, in.BranchID,
			custID, name, phone, buy.gstin, b.branch.Today, dueDt,
			b.prep.Supplier.GSTIN, b.prep.Supplier.StateCode, b.prep.Supplier.Regime, d.PlaceOfSupply, d.InterState,
			b.prep.RuleSet.Version, ruleRows, d.ValidationStatus, factsJSON, d.Declaration, b.settings.PricingTaxMode,
			b.subtotal, b.cgst, b.sgst, b.igst, b.cess, b.tax, b.roundOff, b.total,
			paymentStatus(b.total, decimal.Zero), strings.TrimSpace(in.Notes), t.UserID, b.discount); err != nil {
			return err
		}

		for i, bl := range b.lines {
			src := lines[i]
			if _, err := tx.Exec(ctx, `INSERT INTO invoice_items (id, tenant_id, invoice_id, position, variant_id, sku, name,
					hsn_code, unit_id, unit_code, qty, unit_price, standard_price, price_source, price_source_ref_id,
					tax_class_id, tax_rate, cess_rate, taxable_value, cgst, sgst, igst, cess, tax_total, line_total,
					discount, price_overridden, order_id, order_item_id)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
					$23, $24, $25, $26, $27, $28, $29)`,
				uuid.Must(uuid.NewV7()), t.TenantID, invoiceID, i, bl.variantID, bl.sku, bl.name, bl.tax.HSNCode, bl.unitID, bl.unitCode,
				bl.qty, bl.unitPrice, bl.standardPrice, bl.price.PriceSource, bl.price.PriceSourceRefID,
				bl.tax.TaxClassID, bl.tax.Rate, bl.tax.CessRate, bl.taxable, bl.cgst, bl.sgst, bl.igst, bl.cess, bl.taxTotal,
				bl.lineTotal, bl.discount, bl.overridden, src.orderID, src.orderItemID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE order_items SET invoiced_qty = invoiced_qty + $2 WHERE id = $1`,
				src.orderItemID, src.qty); err != nil {
				return err
			}
		}
		for _, oid := range orderIDs {
			if _, err := tx.Exec(ctx, `INSERT INTO invoice_orders (tenant_id, invoice_id, order_id, active)
				VALUES ($1, $2, $3, true)`, t.TenantID, invoiceID, oid); err != nil {
				return err
			}
			if err := syncLinkedOrderInvoiceStatusTx(ctx, tx, oid); err != nil {
				return err
			}
		}

		if out, err = loadInvoice(ctx, tx, invoiceID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.draft_created", "invoice", invoiceID, nil, map[string]any{
			"draft_ref": out.DraftRef, "grand_total": out.GrandTotal, "orders": orderIDs,
		})
	})
	return out, err
}

func (s *Service) UpdateDraftInvoice(ctx context.Context, id uuid.UUID, in DraftInvoicePatch) (InvoiceDetail, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	if in.Notes != nil && len([]rune(strings.TrimSpace(*in.Notes))) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	var parsedDue *time.Time
	if in.DueDate.Set && strings.TrimSpace(in.DueDate.Value) != "" {
		d, err := time.Parse(dateLayout, strings.TrimSpace(in.DueDate.Value))
		if err != nil {
			f.Add("due_date", "Use YYYY-MM-DD.")
		} else {
			parsedDue = &d
		}
	}
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}

	var out InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		cur, err := lockInvoiceForChange(ctx, tx, id)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceManage, cur.Branch.ID) {
			return errBranchDenied()
		}
		if cur.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if cur.Status != "draft" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This invoice is %s, so only drafts can be edited.", cur.Status))
		}
		notes := cur.Notes
		if in.Notes != nil {
			notes = strings.TrimSpace(*in.Notes)
		}
		dueSQL := cur.DueDate
		var dueVal any = nil
		if in.DueDate.Set {
			dueVal = parsedDue
		} else if dueSQL != nil {
			d, _ := time.Parse(dateLayout, *dueSQL)
			dueVal = &d
		}
		if _, err := tx.Exec(ctx, `UPDATE invoices SET due_date = $2, notes = $3, version = version + 1 WHERE id = $1`,
			id, dueVal, notes); err != nil {
			return err
		}
		if out, err = loadInvoice(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.draft_updated", "invoice", id,
			map[string]any{"notes": cur.Notes, "due_date": cur.DueDate},
			map[string]any{"notes": out.Notes, "due_date": out.DueDate})
	})
	return out, err
}

func (s *Service) FinaliseInvoice(ctx context.Context, id uuid.UUID, in FinaliseInvoiceInput) (InvoiceDetail, error) {
	if in.Version == nil {
		return InvoiceDetail{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	var out InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		cur, err := lockInvoiceForChange(ctx, tx, id)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceManage, cur.Branch.ID) {
			return errBranchDenied()
		}
		if cur.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if cur.Status != "draft" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This invoice is %s, so it can't be finalised.", cur.Status))
		}
		if in.OverrideCreditLimit && !allowedIn(ctx, permissions.CreditOverride, cur.Branch.ID) {
			return apperr.New(apperr.KindAuthorization, "FORBIDDEN",
				"You can't finalise past a credit limit; ask someone with credit override permission.")
		}

		bInfo, err := loadBranch(ctx, tx, cur.Branch.ID, "branch_id")
		if err != nil {
			return err
		}
		total := decimal.RequireFromString(cur.GrandTotal)
		if cur.Customer == nil && total.IsPositive() {
			return apperr.Validation("CUSTOMER_REQUIRED", "Draft bulk invoices must have a customer to post credit.")
		}

		var dueDate *time.Time
		if cur.DueDate != nil {
			d, _ := time.Parse(dateLayout, *cur.DueDate)
			dueDate = &d
		}
		if cur.Customer != nil {
			buy, err := loadBuyer(ctx, tx, cur.Customer.ID)
			if err != nil {
				return err
			}
			if total.IsPositive() && buy.approvalStatus != "approved" {
				return apperr.Validation("CUSTOMER_NOT_APPROVED", "Only approved customers can buy on account.")
			}
			acc, err := receivables.Lock(ctx, tx, cur.Customer.ID, "customer_id")
			if err != nil {
				return err
			}
			if total.IsPositive() {
				if err := acc.CheckCredit(total); err != nil && !in.OverrideCreditLimit {
					return err
				}
			}
			if dueDate == nil {
				d := bInfo.Today
				if days := acc.EffectiveCreditDays(); days != nil {
					d = d.AddDate(0, 0, *days)
				}
				dueDate = &d
			}
		}

		t := rowops.Tenancy(ctx)
		number, err := numbering.Next(ctx, tx, t.TenantID, cur.BusinessEntityID, cur.DocKind, bInfo.Today)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE invoices SET status = 'finalised', number = $2, invoice_date = $3, due_date = $4,
				finalised_by = $5, finalised_at = now(), version = version + 1 WHERE id = $1`,
			id, number, bInfo.Today, dueDate, t.UserID); err != nil {
			return err
		}

		if cur.Customer != nil && total.IsPositive() {
			if err := receivables.Post(ctx, tx, []receivables.Entry{{
				CustomerID: cur.Customer.ID,
				BranchID:   cur.Branch.ID,
				Date:       bInfo.Today,
				DocType:    receivables.DocInvoice,
				DocID:      id,
				DocNumber:  number,
				Debit:      total,
				Credit:     decimal.Zero,
			}}); err != nil {
				return err
			}
		}
		if err := syncInvoiceLinkedOrdersTx(ctx, tx, id); err != nil {
			return err
		}
		if out, err = loadInvoice(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.finalised", "invoice", id,
			map[string]any{"status": "draft"},
			map[string]any{"status": "finalised", "number": number, "grand_total": out.GrandTotal})
	})
	return out, err
}

func (s *Service) DiscardInvoice(ctx context.Context, id uuid.UUID, in DiscardInvoiceInput) (InvoiceDetail, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		f.Add("reason", "Enter a reason up to 500 characters.")
	}
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}

	var out InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		cur, err := lockInvoiceForChange(ctx, tx, id)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceManage, cur.Branch.ID) {
			return errBranchDenied()
		}
		if cur.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if cur.Status != "draft" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This invoice is %s, so only drafts can be discarded.", cur.Status))
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE invoices SET status = 'discarded', discarded_by = $2,
				discarded_at = now(), discard_reason = $3, version = version + 1 WHERE id = $1`,
			id, t.UserID, reason); err != nil {
			return err
		}
		if err := releaseInvoiceOrderLinksTx(ctx, tx, id); err != nil {
			return err
		}
		if out, err = loadInvoice(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.discarded", "invoice", id,
			map[string]any{"status": "draft"}, map[string]any{"status": "discarded", "reason": reason})
	})
	return out, err
}

func lockInvoiceForChange(ctx context.Context, tx pgx.Tx, id uuid.UUID) (InvoiceDetail, error) {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM invoices WHERE id = $1 FOR UPDATE`, id); err != nil {
		return InvoiceDetail{}, err
	}
	d, err := loadInvoice(ctx, tx, id)
	if err != nil {
		return d, err
	}
	if !canViewBranch(ctx, permissions.InvoiceView, d.Branch.ID) {
		return InvoiceDetail{}, errInvoiceNotFound()
	}
	return d, nil
}

func loadAndValidateOrderLinesForDraft(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, orderIDs []uuid.UUID,
	lines []cleanDraftLine) ([]cleanSaleLine, *uuid.UUID, string, *string, error) {
	type ordRow struct {
		branchID uuid.UUID
		custID   *uuid.UUID
		custName string
		phone    *string
		status   string
		number   *string
	}
	ords := make(map[uuid.UUID]ordRow, len(orderIDs))
	var (
		custID   *uuid.UUID
		custName string
		phone    *string
		firstSet bool
	)
	for _, oid := range orderIDs {
		var r ordRow
		err := tx.QueryRow(ctx, `SELECT branch_id, customer_id, customer_name, customer_phone, status, number
			FROM orders WHERE id = $1 FOR UPDATE`, oid).
			Scan(&r.branchID, &r.custID, &r.custName, &r.phone, &r.status, &r.number)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, "", nil, rowops.FieldErr("lines", "Referenced order not found.")
		}
		if err != nil {
			return nil, nil, "", nil, err
		}
		if r.branchID != branchID {
			return nil, nil, "", nil, rowops.FieldErr("branch_id", "Every order line must belong to the chosen branch.")
		}
		if r.status != "confirmed" && r.status != "in_progress" && r.status != "ready" && r.status != "completed" {
			return nil, nil, "", nil, apperr.Conflict("INVALID_TRANSITION", "Only confirmed or active orders can be invoiced.")
		}
		if !firstSet {
			custID, custName, phone = r.custID, r.custName, r.phone
			firstSet = true
		} else {
			sameCust := (custID == nil && r.custID == nil && custName == r.custName) ||
				(custID != nil && r.custID != nil && *custID == *r.custID)
			if !sameCust {
				return nil, nil, "", nil, apperr.Conflict("CONSOLIDATION_MISMATCH",
					"Orders in one invoice must belong to the same customer.")
			}
		}
		ords[oid] = r
	}

	out := make([]cleanSaleLine, len(lines))
	for i, l := range lines {
		var (
			variantID, rowOrderID uuid.UUID
			qtyTxt, invTxt        string
			unitP, stdP           string
			src                   string
			refID                 *uuid.UUID
			overridden            bool
			discTxt               string
			discPctTxt            *string
		)
		err := tx.QueryRow(ctx, `SELECT order_id, variant_id, qty::text, invoiced_qty::text,
				unit_price::text, standard_price::text, price_source, price_source_ref_id,
				price_overridden, discount::text, discount_percent::text
			FROM order_items WHERE id = $1 FOR UPDATE`, l.orderItemID).
			Scan(&rowOrderID, &variantID, &qtyTxt, &invTxt, &unitP, &stdP, &src, &refID, &overridden, &discTxt, &discPctTxt)
		if errors.Is(err, pgx.ErrNoRows) || rowOrderID != l.orderID {
			return nil, nil, "", nil, rowops.FieldErr(fmt.Sprintf("lines[%d].order_item_id", i), "Order line not found.")
		}
		if err != nil {
			return nil, nil, "", nil, err
		}
		ordered := decimal.RequireFromString(qtyTxt)
		invoiced := decimal.RequireFromString(invTxt)
		rem := ordered.Sub(invoiced)
		if l.qty.GreaterThan(rem) {
			return nil, nil, "", nil, apperr.Conflict("OVER_INVOICED",
				fmt.Sprintf("Line quantity %s exceeds un-invoiced remainder %s (R10).", l.qty.String(), rem.String()))
		}
		snap := PriceSnapshot{
			UnitPrice:     decimal.RequireFromString(unitP),
			StandardPrice: decimal.RequireFromString(stdP),
			Source:        src,
			RefID:         refID,
			Overridden:    overridden,
		}
		cl := cleanSaleLine{variantID: variantID, qty: l.qty, snapshot: &snap}
		if discPctTxt != nil {
			p := decimal.RequireFromString(*discPctTxt)
			cl.discountPct = &p
		} else {
			lineDisc := decimal.RequireFromString(discTxt)
			if lineDisc.IsPositive() {
				if l.qty.Equal(ordered) {
					cl.discountAmt = &lineDisc
				} else {
					d := lineDisc.Mul(l.qty).Div(ordered).Round(2)
					cl.discountAmt = &d
				}
			}
		}
		out[i] = cl
	}
	return out, custID, custName, phone, nil
}

func releaseInvoiceOrderLinksTx(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT order_item_id, SUM(qty)::text FROM invoice_items
		WHERE invoice_id = $1 AND order_item_id IS NOT NULL GROUP BY order_item_id`, invoiceID)
	if err != nil {
		return err
	}
	type decItem struct {
		id  uuid.UUID
		qty decimal.Decimal
	}
	var decs []decItem
	for rows.Next() {
		var id uuid.UUID
		var q string
		if err := rows.Scan(&id, &q); err != nil {
			rows.Close()
			return err
		}
		decs = append(decs, decItem{id: id, qty: decimal.RequireFromString(q)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range decs {
		if _, err := tx.Exec(ctx, `UPDATE order_items SET invoiced_qty = GREATEST(invoiced_qty - $2, 0) WHERE id = $1`,
			d.id, d.qty); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE invoice_orders SET active = false WHERE invoice_id = $1 AND active`, invoiceID); err != nil {
		return err
	}
	return syncInvoiceLinkedOrdersTx(ctx, tx, invoiceID)
}

func syncInvoiceLinkedOrdersTx(ctx context.Context, tx pgx.Tx, invoiceID uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT DISTINCT order_id FROM invoice_orders WHERE invoice_id = $1`, invoiceID)
	if err != nil {
		return err
	}
	orderIDs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (uuid.UUID, error) {
		var id uuid.UUID
		return id, r.Scan(&id)
	})
	if err != nil {
		return err
	}
	for _, oid := range orderIDs {
		if err := syncLinkedOrderInvoiceStatusTx(ctx, tx, oid); err != nil {
			return err
		}
	}
	return nil
}

func syncLinkedOrderInvoiceStatusTx(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	var (
		curStatus, supplyStatus string
		allInv, anyInv          bool
	)
	err := tx.QueryRow(ctx, `SELECT o.status, o.supply_status,
			bool_and(i.invoiced_qty >= i.qty),
			bool_or(i.invoiced_qty > 0)
		FROM orders o JOIN order_items i ON i.order_id = o.id
		WHERE o.id = $1 GROUP BY o.id`, orderID).
		Scan(&curStatus, &supplyStatus, &allInv, &anyInv)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	invSt := "none"
	switch {
	case allInv:
		invSt = "full"
	case anyInv:
		invSt = "partial"
	}
	nextStatus := curStatus
	if supplyStatus == "supplied" && allInv && (curStatus == "confirmed" || curStatus == "in_progress" || curStatus == "ready") {
		nextStatus = "completed"
	}
	_, err = tx.Exec(ctx, `UPDATE orders SET invoice_status = $2, status = $3, version = version + 1 WHERE id = $1`,
		orderID, invSt, nextStatus)
	return err
}
