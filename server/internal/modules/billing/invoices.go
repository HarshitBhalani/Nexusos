package billing

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// Invoice is the header of an issued invoice.
type Invoice struct {
	ID                  uuid.UUID  `json:"id"`
	DocKind             string     `json:"doc_kind"`
	Channel             string     `json:"channel"`
	Number              *string    `json:"number"`
	DraftRef            string     `json:"draft_ref"`
	Status              string     `json:"status"`
	BusinessEntityID    uuid.UUID  `json:"business_entity_id"`
	Branch              BranchRef  `json:"branch"`
	Customer            *Ref       `json:"customer"`
	CustomerName        string     `json:"customer_name"`
	CustomerPhone       *string    `json:"customer_phone"`
	CustomerGSTIN       *string    `json:"customer_gstin"`
	InvoiceDate         string     `json:"invoice_date"`
	DueDate             *string    `json:"due_date"`
	SupplierGSTIN       *string    `json:"supplier_gstin"`
	SupplierState       string     `json:"supplier_state"`
	PlaceOfSupplyState  string     `json:"place_of_supply_state"`
	InterState          bool       `json:"inter_state"`
	TaxRuleVersion      string     `json:"tax_rule_version"`
	TaxValidationStatus string     `json:"tax_validation_status"`
	Declaration         string     `json:"declaration"`
	PricingTaxMode      string     `json:"pricing_tax_mode"`
	AmountPaid          string     `json:"amount_paid"`
	AmountCredited      string     `json:"amount_credited"`
	AmountDue           string     `json:"amount_due"`
	PosSessionID        *uuid.UUID `json:"pos_session_id"`
	CounterStatus       *string    `json:"counter_status"`
	IsEarly             bool       `json:"is_early"`
	EarlyReason         string     `json:"early_reason"`
	PaymentStatus       string     `json:"payment_status"`
	Notes               string     `json:"notes"`
	DiscardedAt         *time.Time `json:"discarded_at,omitempty"`
	DiscardReason       string     `json:"discard_reason,omitempty"`
	CreatedBy           Ref        `json:"created_by"`
	FinalisedAt         *time.Time `json:"finalised_at"`
	CreatedAt           time.Time  `json:"created_at"`
	Version             int        `json:"version"`
	Totals
}

// InvoicePayment is a payment applied to an invoice.
type InvoicePayment struct {
	PaymentID   uuid.UUID `json:"payment_id"`
	Source      string    `json:"source"`
	Number      *string   `json:"number"`
	PaymentMode Ref       `json:"payment_mode"`
	Amount      string    `json:"amount"`
	Tendered    *string   `json:"tendered"`
	Change      *string   `json:"change"`
	Reference   string    `json:"reference"`
	ReceivedOn  string    `json:"received_on"`
}

// InvoiceCreditNote is a credit note issued against an invoice.
type InvoiceCreditNote struct {
	ID         uuid.UUID `json:"id"`
	Number     string    `json:"number"`
	CreditDate string    `json:"credit_date"`
	GrandTotal string    `json:"grand_total"`
	Reason     string    `json:"reason"`
}

type InvoiceDetail struct {
	Invoice
	Lines       []InvoiceLine       `json:"lines"`
	Payments    []InvoicePayment    `json:"payments"`
	CreditNotes []InvoiceCreditNote `json:"credit_notes"`
}

const invoiceSelect = `SELECT i.id, i.doc_kind, i.channel, i.number, i.status, i.business_entity_id,
	b.id, b.name, b.code, c.id, c.name, i.customer_name, i.customer_phone, i.customer_gstin, i.invoice_date, i.due_date,
	i.supplier_gstin, i.supplier_state, i.place_of_supply_state, i.inter_state, i.tax_rule_version, i.tax_validation_status,
	i.declaration, i.pricing_tax_mode, i.subtotal::text, i.cgst_total::text, i.sgst_total::text, i.igst_total::text,
	i.cess_total::text, i.tax_total::text, i.round_off::text, i.grand_total::text, i.amount_paid::text, i.payment_status,
	i.notes, u.id, u.name, i.finalised_at, i.created_at, i.version, i.discount_total::text, i.amount_credited::text,
	i.pos_session_id, i.counter_status, i.is_early, i.early_reason, i.discarded_at, i.discard_reason
	FROM invoices i
	JOIN branches b ON b.id = i.branch_id
	JOIN users u ON u.id = i.created_by
	LEFT JOIN customers c ON c.id = i.customer_id`

func scanInvoice(row pgx.Row) (Invoice, error) {
	var (
		v                    Invoice
		custID               *uuid.UUID
		custName             *string
		invDate              time.Time
		due                  *time.Time
		sub, cg, sg, ig, ce  string
		tax, ro, total, paid string
		disc, credited       string
	)
	err := row.Scan(&v.ID, &v.DocKind, &v.Channel, &v.Number, &v.Status, &v.BusinessEntityID,
		&v.Branch.ID, &v.Branch.Name, &v.Branch.Code, &custID, &custName, &v.CustomerName, &v.CustomerPhone, &v.CustomerGSTIN,
		&invDate, &due, &v.SupplierGSTIN, &v.SupplierState, &v.PlaceOfSupplyState, &v.InterState, &v.TaxRuleVersion,
		&v.TaxValidationStatus, &v.Declaration, &v.PricingTaxMode, &sub, &cg, &sg, &ig, &ce, &tax, &ro, &total, &paid,
		&v.PaymentStatus, &v.Notes, &v.CreatedBy.ID, &v.CreatedBy.Name, &v.FinalisedAt, &v.CreatedAt, &v.Version,
		&disc, &credited, &v.PosSessionID, &v.CounterStatus, &v.IsEarly, &v.EarlyReason, &v.DiscardedAt, &v.DiscardReason)
	if err != nil {
		return v, err
	}
	v.DraftRef = draftRef(v.ID)
	if custID != nil {
		v.Customer = &Ref{ID: *custID, Name: *custName}
	}
	v.InvoiceDate, v.DueDate = invDate.Format(dateLayout), fmtDate(due)
	v.Totals = Totals{DiscountTotal: money.FormatDB(disc), Subtotal: money.FormatDB(sub), CGSTTotal: money.FormatDB(cg), SGSTTotal: money.FormatDB(sg),
		IGSTTotal: money.FormatDB(ig), CessTotal: money.FormatDB(ce), TaxTotal: money.FormatDB(tax),
		RoundOff: money.FormatDB(ro), GrandTotal: money.FormatDB(total)}
	t, p, c := decimal.RequireFromString(total), decimal.RequireFromString(paid), decimal.RequireFromString(credited)
	v.AmountPaid, v.AmountCredited, v.AmountDue = money.Format(p), money.Format(c), money.Format(t.Sub(p).Sub(c))
	return v, nil
}

func errInvoiceNotFound() error { return apperr.NotFound("Invoice not found.") }

func draftRef(id uuid.UUID) string {
	s := strings.ReplaceAll(id.String(), "-", "")
	return "DRAFT-" + strings.ToUpper(s[len(s)-6:])
}

func loadInvoice(ctx context.Context, tx pgx.Tx, id uuid.UUID) (InvoiceDetail, error) {
	var d InvoiceDetail
	inv, err := scanInvoice(tx.QueryRow(ctx, invoiceSelect+` WHERE i.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errInvoiceNotFound()
	}
	if err != nil {
		return d, err
	}
	d.Invoice = inv
	rows, err := tx.Query(ctx, `SELECT position, variant_id, sku, name, hsn_code, unit_id, unit_code, qty::text,
			unit_price::text, standard_price::text, price_source, price_source_ref_id, tax_class_id, tax_rate::text,
			cess_rate::text, taxable_value::text, cgst::text, sgst::text, igst::text, cess::text, tax_total::text,
			line_total::text, price_overridden, discount::text, returned_qty::text
		FROM invoice_items WHERE invoice_id = $1 ORDER BY position`, id)
	if err != nil {
		return d, err
	}
	d.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvoiceLine, error) {
		var l InvoiceLine
		err := r.Scan(&l.Position, &l.VariantID, &l.SKU, &l.Name, &l.HSNCode, &l.Unit.ID, &l.Unit.Code, &l.Qty,
			&l.UnitPrice, &l.StandardPrice, &l.PriceSource, &l.PriceSourceRefID, &l.TaxClassID, &l.TaxRate, &l.CessRate,
			&l.TaxableValue, &l.CGST, &l.SGST, &l.IGST, &l.Cess, &l.TaxTotal, &l.LineTotal, &l.PriceOverridden,
			&l.Discount, &l.ReturnedQty)
		for _, p := range []*string{&l.Qty, &l.UnitPrice, &l.StandardPrice, &l.TaxableValue, &l.CGST, &l.SGST, &l.IGST,
			&l.Cess, &l.TaxTotal, &l.LineTotal, &l.Discount, &l.ReturnedQty} {
			*p = money.FormatDB(*p)
		}
		l.TaxRate, l.CessRate = rateDB(l.TaxRate), rateDB(l.CessRate)
		return l, err
	})
	if err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT p.id, p.source, p.number, m.id, m.name, SUM(a.amount)::text, p.tendered::text,
			(p.tendered - p.amount)::text, p.reference, p.received_on
		FROM payment_allocations a
		JOIN payments p ON p.id = a.payment_id
		JOIN payment_modes m ON m.id = p.payment_mode_id
		WHERE a.invoice_id = $1 AND p.status <> 'cancelled'
		GROUP BY p.id, m.id
		ORDER BY MIN(a.created_at), p.id`, id)
	if err != nil {
		return d, err
	}
	d.Payments, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvoicePayment, error) {
		var (
			p  InvoicePayment
			on time.Time
		)
		err := r.Scan(&p.PaymentID, &p.Source, &p.Number, &p.PaymentMode.ID, &p.PaymentMode.Name, &p.Amount, &p.Tendered,
			&p.Change, &p.Reference, &on)
		p.Amount, p.ReceivedOn = money.FormatDB(p.Amount), on.Format(dateLayout)
		p.Tendered, p.Change = fmtDBPtr(p.Tendered), fmtDBPtr(p.Change)
		return p, err
	})
	if err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT id, number, credit_date, grand_total::text, reason FROM credit_notes
		WHERE invoice_id = $1 ORDER BY created_at, id`, id)
	if err != nil {
		return d, err
	}
	d.CreditNotes, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvoiceCreditNote, error) {
		var (
			c  InvoiceCreditNote
			on time.Time
		)
		err := r.Scan(&c.ID, &c.Number, &on, &c.GrandTotal, &c.Reason)
		c.CreditDate, c.GrandTotal = on.Format(dateLayout), money.FormatDB(c.GrandTotal)
		return c, err
	})
	return d, err
}

func rateDB(s string) string {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return s
	}
	return money.FormatRate(d)
}

func fmtDBPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := money.FormatDB(*s)
	return &v
}

// canViewBranch reports whether the caller holds key in the branch.
func canViewBranch(ctx context.Context, key string, branchID uuid.UUID) bool {
	return allowedIn(ctx, key, branchID)
}

// InvoiceOf returns one invoice with its lines and payments.
func (s *Service) InvoiceOf(ctx context.Context, id uuid.UUID) (InvoiceDetail, error) {
	var d InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		d, err = loadInvoice(ctx, tx, id)
		if err == nil && !canViewBranch(ctx, permissions.InvoiceView, d.Branch.ID) {
			err = errInvoiceNotFound()
		}
		return err
	})
	return d, err
}

var InvoiceListSpec = listq.Spec{
	Sorts: map[string]string{
		"invoice_date": "i.invoice_date", "number": "i.number", "grand_total": "i.grand_total",
		"created_at": "i.created_at", "due_date": "i.due_date",
	},
	DefaultSort: "-created_at",
	IDColumn:    "i.id",
}

var (
	DocKinds        = []string{"tax_invoice", "bill_of_supply"}
	InvoiceStatuses = []string{"draft", "discarded", "finalised", "cancelled"}
	PaymentStatuses = []string{"unpaid", "partial", "paid"}
	Channels        = []string{"retail", "bulk"}
)

type InvoiceFilter struct {
	BranchID        *uuid.UUID
	CustomerID      *uuid.UUID
	CreatedBy       *uuid.UUID
	PosSessionID    *uuid.UUID
	DocKinds        []string
	Statuses        []string
	PaymentStatuses []string
	Channels        []string
	From, To        *time.Time
	Overdue         bool
}

// Invoices lists invoices in the branches the caller may see. q matches the
// number or the bill-to name.
func (s *Service) Invoices(ctx context.Context, p listq.Params, f InvoiceFilter) ([]Invoice, listq.Meta, error) {
	var w listq.Where
	if ids := invoiceBranches(ctx); ids != nil {
		w.Add("i.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		w.Add("i.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("i.customer_id = ?", *f.CustomerID)
	}
	if f.CreatedBy != nil {
		w.Add("i.created_by = ?", *f.CreatedBy)
	}
	if f.PosSessionID != nil {
		w.Add("i.pos_session_id = ?", *f.PosSessionID)
	}
	if len(f.DocKinds) > 0 {
		w.Add("i.doc_kind = ANY(?)", f.DocKinds)
	}
	if len(f.Statuses) > 0 {
		w.Add("i.status = ANY(?)", f.Statuses)
	}
	if len(f.PaymentStatuses) > 0 {
		w.Add("i.payment_status = ANY(?)", f.PaymentStatuses)
	}
	if len(f.Channels) > 0 {
		w.Add("i.channel = ANY(?)", f.Channels)
	}
	if f.From != nil {
		w.Add("i.invoice_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("i.invoice_date <= ?", *f.To)
	}
	if f.Overdue {
		w.Add("i.status = 'finalised' AND i.payment_status <> 'paid' AND i.due_date < (now() AT TIME ZONE b.timezone)::date")
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(i.number ILIKE ? OR i.customer_name ILIKE ?)", like, like)
	}
	out := []Invoice{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM invoices i JOIN branches b ON b.id = i.branch_id `+w.SQL(),
			w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, invoiceSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Invoice, error) { return scanInvoice(r) })
		return err
	})
	return out, p.Meta(total), err
}

// invoiceBranches is the caller's branch filter for invoice.view, nil = all.
func invoiceBranches(ctx context.Context) []uuid.UUID {
	return branchFilter(ctx)
}
