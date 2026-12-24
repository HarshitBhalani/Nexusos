package billing

import (
	"context"
	"encoding/json"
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

// OrderInvoiceLine is one order (or dispatch) line being invoiced with its
// stored price snapshot (R4, R10).
type OrderInvoiceLine struct {
	OrderID         uuid.UUID
	OrderItemID     uuid.UUID
	DispatchLineID  *uuid.UUID
	VariantID       uuid.UUID
	Qty             decimal.Decimal
	Snapshot        PriceSnapshot
	DiscountAmount  *decimal.Decimal
	DiscountPercent *decimal.Decimal
}

// OrderInvoiceInput creates and finalises a bulk invoice from one or more
// order lines inside the caller's transaction (R9, R10).
type OrderInvoiceInput struct {
	BranchID            uuid.UUID
	CustomerID          *uuid.UUID
	CustomerName        string
	CustomerPhone       *string
	IsEarly             bool
	EarlyReason         string
	Notes               string
	Lines               []OrderInvoiceLine
	Payments            []PaymentIn
	OverrideCreditLimit bool
}

// CreateOrderInvoiceTx prices, taxes, numbers, finalises and posts an invoice
// for bulk order lines inside tx (R2, R4, R6, R9, R10).
func (s *Service) CreateOrderInvoiceTx(ctx context.Context, tx pgx.Tx, in OrderInvoiceInput) (InvoiceDetail, error) {
	if len(in.Lines) == 0 {
		return InvoiceDetail{}, fmt.Errorf("billing: order invoice needs at least one line")
	}
	if in.IsEarly && strings.TrimSpace(in.EarlyReason) == "" {
		return InvoiceDetail{}, rowops.FieldErr("reason", "Say why this invoice is being issued early.")
	}
	if in.OverrideCreditLimit && !allowedIn(ctx, permissions.CreditOverride, in.BranchID) {
		return InvoiceDetail{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN",
			"You can't invoice past a credit limit; ask someone with credit override permission.")
	}

	f := httpx.FieldErrors{}
	pays := validatePayments(in.Payments, f)
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}

	t := rowops.Tenancy(ctx)
	var (
		buy     buyer
		account receivables.Account
	)
	name := strings.TrimSpace(in.CustomerName)
	phone := in.CustomerPhone
	if in.CustomerID != nil {
		var err error
		if buy, err = loadBuyer(ctx, tx, *in.CustomerID); err != nil {
			return InvoiceDetail{}, err
		}
		if account, err = receivables.Lock(ctx, tx, *in.CustomerID, "customer_id"); err != nil {
			return InvoiceDetail{}, err
		}
		name, phone = buy.name, nil
	}

	cleanLines := make([]cleanSaleLine, len(in.Lines))
	for i, l := range in.Lines {
		snap := l.Snapshot
		cleanLines[i] = cleanSaleLine{
			variantID:   l.VariantID,
			qty:         l.Qty,
			discountAmt: l.DiscountAmount,
			discountPct: l.DiscountPercent,
			snapshot:    &snap,
		}
	}
	invOrderIDs := make([]uuid.UUID, 0, len(in.Lines))
	for _, l := range in.Lines {
		invOrderIDs = append(invOrderIDs, l.OrderID)
	}
	deliveryState, err := OrderDeliveryStateTx(ctx, tx, invOrderIDs)
	if err != nil {
		return InvoiceDetail{}, err
	}
	b, err := s.build(ctx, tx, buildOpts{branchID: in.BranchID, customerID: in.CustomerID, channel: "bulk",
		deliveryState: deliveryState}, cleanLines)
	if err != nil {
		return InvoiceDetail{}, err
	}

	modes, err := loadModes(ctx, tx, pays)
	if err != nil {
		return InvoiceDetail{}, err
	}
	paid := decimal.Zero
	for i, p := range pays {
		m := modes[p.modeID]
		if p.tendered != nil && m.Type != "cash" {
			f.Add(fmt.Sprintf("payments[%d].tendered", i), "Only cash takes a tendered amount.")
		}
		paid = paid.Add(p.amount)
	}
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}
	if paid.GreaterThan(b.total) {
		return InvoiceDetail{}, apperr.Validation("PAYMENT_EXCEEDS_TOTAL", "The payments add up to more than the total; give change instead.").
			WithDetails(map[string]any{"grand_total": money.Format(b.total), "paid": money.Format(paid)})
	}
	due := b.total.Sub(paid)
	if due.IsPositive() {
		switch {
		case in.CustomerID == nil:
			return InvoiceDetail{}, apperr.Validation("PAYMENT_INCOMPLETE", "Take the full amount for a walk-in order.").
				WithDetails(map[string]any{"grand_total": money.Format(b.total), "paid": money.Format(paid)})
		case buy.approvalStatus != "approved":
			return InvoiceDetail{}, apperr.Validation("CUSTOMER_NOT_APPROVED", "Only approved customers can buy on account.")
		}
		if err := account.CheckCredit(due); err != nil && !in.OverrideCreditLimit {
			return InvoiceDetail{}, err
		}
	}

	number, err := numbering.Next(ctx, tx, t.TenantID, b.prep.Supplier.BusinessEntityID, b.prep.Decision.DocKind, b.branch.Today)
	if err != nil {
		return InvoiceDetail{}, err
	}
	var dueDate *time.Time
	if in.CustomerID != nil {
		d := b.branch.Today
		if days := account.EffectiveCreditDays(); days != nil {
			d = d.AddDate(0, 0, *days)
		}
		dueDate = &d
	}

	invoiceID := uuid.Must(uuid.NewV7())
	factsJSON, err := json.Marshal(b.prep.Facts)
	if err != nil {
		return InvoiceDetail{}, err
	}
	d := b.prep.Decision
	rows := d.Rows
	if rows == nil {
		rows = []string{}
	}
	earlyReason := strings.TrimSpace(in.EarlyReason)
	if _, err := tx.Exec(ctx, `INSERT INTO invoices (id, tenant_id, doc_kind, channel, number, business_entity_id, branch_id,
			customer_id, customer_name, customer_phone, customer_gstin, invoice_date, due_date,
			supplier_gstin, supplier_state, supplier_regime, place_of_supply_state, inter_state,
			tax_rule_version, tax_rule_rows, tax_validation_status, tax_context, declaration, pricing_tax_mode,
			subtotal, cgst_total, sgst_total, igst_total, cess_total, tax_total, round_off, grand_total,
			amount_paid, payment_status, status, notes, created_by, finalised_by, finalised_at,
			discount_total, is_early, early_reason)
		VALUES ($1, $2, $3, 'bulk', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21,
			$22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, 'finalised', $34, $35, $35, now(),
			$36, $37, $38)`,
		invoiceID, t.TenantID, d.DocKind, number, b.prep.Supplier.BusinessEntityID, in.BranchID,
		in.CustomerID, name, phone, buy.gstin, b.branch.Today, dueDate,
		b.prep.Supplier.GSTIN, b.prep.Supplier.StateCode, b.prep.Supplier.Regime, d.PlaceOfSupply, d.InterState,
		b.prep.RuleSet.Version, rows, d.ValidationStatus, factsJSON, d.Declaration, b.settings.PricingTaxMode,
		b.subtotal, b.cgst, b.sgst, b.igst, b.cess, b.tax, b.roundOff, b.total,
		paid, paymentStatus(b.total, paid), strings.TrimSpace(in.Notes), t.UserID, b.discount,
		in.IsEarly, earlyReason); err != nil {
		return InvoiceDetail{}, err
	}

	seenOrders := []uuid.UUID{}
	for i, l := range b.lines {
		src := in.Lines[i]
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_items (id, tenant_id, invoice_id, position, variant_id, sku, name,
				hsn_code, unit_id, unit_code, qty, unit_price, standard_price, price_source, price_source_ref_id,
				tax_class_id, tax_rate, cess_rate, taxable_value, cgst, sgst, igst, cess, tax_total, line_total,
				discount, price_overridden, order_id, order_item_id, dispatch_line_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
				$23, $24, $25, $26, $27, $28, $29, $30)`,
			uuid.Must(uuid.NewV7()), t.TenantID, invoiceID, i, l.variantID, l.sku, l.name, l.tax.HSNCode, l.unitID, l.unitCode,
			l.qty, l.unitPrice, l.standardPrice, l.price.PriceSource, l.price.PriceSourceRefID,
			l.tax.TaxClassID, l.tax.Rate, l.tax.CessRate, l.taxable, l.cgst, l.sgst, l.igst, l.cess, l.taxTotal,
			l.lineTotal, l.discount, l.overridden, src.OrderID, src.OrderItemID, src.DispatchLineID); err != nil {
			return InvoiceDetail{}, err
		}
		if !slices.Contains(seenOrders, src.OrderID) {
			seenOrders = append(seenOrders, src.OrderID)
		}
	}
	for _, oid := range seenOrders {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_orders (tenant_id, invoice_id, order_id, active)
			VALUES ($1, $2, $3, true)`, t.TenantID, invoiceID, oid); err != nil {
			return InvoiceDetail{}, err
		}
	}

	entries := []receivables.Entry{}
	if in.CustomerID != nil && b.total.IsPositive() {
		entries = append(entries, receivables.Entry{
			CustomerID: *in.CustomerID, BranchID: in.BranchID, Date: b.branch.Today,
			DocType: receivables.DocInvoice, DocID: invoiceID, DocNumber: number,
			Debit: b.total, Credit: decimal.Zero,
		})
	}
	for _, p := range pays {
		payID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO payments (id, tenant_id, source, business_entity_id, branch_id, customer_id,
				payment_mode_id, amount, tendered, received_on, reference, unallocated_amount, created_by)
			VALUES ($1, $2, 'pos_sale', $3, $4, $5, $6, $7, $8, $9, $10, 0, $11)`,
			payID, t.TenantID, b.prep.Supplier.BusinessEntityID, in.BranchID, in.CustomerID, p.modeID, p.amount,
			p.tendered, b.branch.Today, p.reference, t.UserID); err != nil {
			return InvoiceDetail{}, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id, tenant_id, payment_id, invoice_id, amount, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, uuid.Must(uuid.NewV7()), t.TenantID, payID, invoiceID, p.amount, t.UserID); err != nil {
			return InvoiceDetail{}, err
		}
		if in.CustomerID != nil {
			entries = append(entries, receivables.Entry{
				CustomerID: *in.CustomerID, BranchID: in.BranchID, Date: b.branch.Today,
				DocType: receivables.DocPayment, DocID: payID, DocNumber: number,
				Debit: decimal.Zero, Credit: p.amount,
			})
		}
	}
	if err := receivables.Post(ctx, tx, entries); err != nil {
		return InvoiceDetail{}, err
	}

	out, err := loadInvoice(ctx, tx, invoiceID)
	if err != nil {
		return InvoiceDetail{}, err
	}
	action := "invoice.finalised"
	after := map[string]any{
		"number": number, "grand_total": out.GrandTotal, "customer_id": in.CustomerID,
		"orders": seenOrders, "lines": len(b.lines),
	}
	if in.IsEarly {
		action = "invoice.early_created"
		after["early_reason"] = earlyReason
	}
	if err := rowops.Record(ctx, tx, action, "invoice", invoiceID, nil, after); err != nil {
		return InvoiceDetail{}, err
	}
	return out, nil
}
