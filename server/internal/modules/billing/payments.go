package billing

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

	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const maxAllocations = 100

// ReceiptInput records money received from a customer against their account.
type ReceiptInput struct {
	CustomerID    uuid.UUID `json:"customer_id"`
	BranchID      uuid.UUID `json:"branch_id"`
	PaymentModeID uuid.UUID `json:"payment_mode_id"`
	Amount        string    `json:"amount"`
	// ReceivedOn defaults to today in the branch's time zone; it can't be in the future.
	ReceivedOn  *string           `json:"received_on"`
	Reference   string            `json:"reference"`
	Notes       string            `json:"notes"`
	Allocations []AllocationInput `json:"allocations"`
}

type AllocationInput struct {
	InvoiceID uuid.UUID `json:"invoice_id"`
	Amount    string    `json:"amount"`
}

type Allocation struct {
	Invoice   Ref       `json:"invoice"` // name = invoice number
	Amount    string    `json:"amount"`
	CreatedAt time.Time `json:"created_at"`
}

type Payment struct {
	ID                uuid.UUID    `json:"id"`
	Source            string       `json:"source"`
	Number            *string      `json:"number"`
	Branch            BranchRef    `json:"branch"`
	Customer          *Ref         `json:"customer"`
	PaymentMode       Ref          `json:"payment_mode"`
	Amount            string       `json:"amount"`
	Tendered          *string      `json:"tendered"`
	ReceivedOn        string       `json:"received_on"`
	Reference         string       `json:"reference"`
	Notes             string       `json:"notes"`
	UnallocatedAmount string       `json:"unallocated_amount"`
	Status            string       `json:"status"`
	CreatedBy         Ref          `json:"created_by"`
	CreatedAt         time.Time    `json:"created_at"`
	Allocations       []Allocation `json:"allocations,omitempty"`
}

const paymentSelect = `SELECT p.id, p.source, p.number, b.id, b.name, b.code, c.id, c.name, m.id, m.name,
	p.amount::text, p.tendered::text, p.received_on, p.reference, p.notes, p.unallocated_amount::text, p.status,
	u.id, u.name, p.created_at
	FROM payments p
	JOIN branches b ON b.id = p.branch_id
	JOIN payment_modes m ON m.id = p.payment_mode_id
	JOIN users u ON u.id = p.created_by
	LEFT JOIN customers c ON c.id = p.customer_id`

func scanPayment(row pgx.Row) (Payment, error) {
	var (
		p        Payment
		custID   *uuid.UUID
		custName *string
		on       time.Time
	)
	err := row.Scan(&p.ID, &p.Source, &p.Number, &p.Branch.ID, &p.Branch.Name, &p.Branch.Code, &custID, &custName,
		&p.PaymentMode.ID, &p.PaymentMode.Name, &p.Amount, &p.Tendered, &on, &p.Reference, &p.Notes, &p.UnallocatedAmount,
		&p.Status, &p.CreatedBy.ID, &p.CreatedBy.Name, &p.CreatedAt)
	if err != nil {
		return p, err
	}
	if custID != nil {
		p.Customer = &Ref{ID: *custID, Name: *custName}
	}
	p.ReceivedOn = on.Format(dateLayout)
	p.Amount, p.UnallocatedAmount, p.Tendered = money.FormatDB(p.Amount), money.FormatDB(p.UnallocatedAmount), fmtDBPtr(p.Tendered)
	return p, nil
}

func errPaymentNotFound() error { return apperr.NotFound("Payment not found.") }

func loadPayment(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Payment, error) {
	p, err := scanPayment(tx.QueryRow(ctx, paymentSelect+` WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, errPaymentNotFound()
	}
	if err != nil {
		return p, err
	}
	rows, err := tx.Query(ctx, `SELECT i.id, i.number, a.amount::text, a.created_at FROM payment_allocations a
		JOIN invoices i ON i.id = a.invoice_id WHERE a.payment_id = $1 ORDER BY a.created_at, a.id`, id)
	if err != nil {
		return p, err
	}
	p.Allocations, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Allocation, error) {
		var (
			a      Allocation
			number *string
		)
		err := r.Scan(&a.Invoice.ID, &number, &a.Amount, &a.CreatedAt)
		if number != nil {
			a.Invoice.Name = *number
		}
		a.Amount = money.FormatDB(a.Amount)
		return a, err
	})
	if p.Allocations == nil {
		p.Allocations = []Allocation{}
	}
	return p, err
}

type cleanAllocation struct {
	invoiceID uuid.UUID
	amount    decimal.Decimal
}

type cleanReceipt struct {
	receivedOn *time.Time
	amount     decimal.Decimal
	allocated  decimal.Decimal
	reference  string
	notes      string
	allocs     []cleanAllocation
}

func validateReceipt(in ReceiptInput) (cleanReceipt, error) {
	f := httpx.FieldErrors{}
	if in.CustomerID == uuid.Nil {
		f.Add("customer_id", "Choose a customer.")
	}
	if in.BranchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if in.PaymentModeID == uuid.Nil {
		f.Add("payment_mode_id", "Choose a payment mode.")
	}
	amount, err := money.Parse(in.Amount, cashSpec)
	switch {
	case err != nil:
		f.Add("amount", err.Error())
	case !amount.IsPositive():
		f.Add("amount", "Enter an amount above zero.")
	}
	var receivedOn *time.Time
	if in.ReceivedOn != nil {
		d, err := time.Parse(dateLayout, *in.ReceivedOn)
		if err != nil {
			f.Add("received_on", "Use a date like 2026-04-01.")
		} else {
			receivedOn = &d
		}
	}
	reference, notes := strings.TrimSpace(in.Reference), strings.TrimSpace(in.Notes)
	if len([]rune(reference)) > 100 {
		f.Add("reference", "Use at most 100 characters.")
	}
	if len([]rune(notes)) > 500 {
		f.Add("notes", "Use at most 500 characters.")
	}
	if len(in.Allocations) > maxAllocations {
		f.Add("allocations", fmt.Sprintf("Apply to at most %d invoices at once.", maxAllocations))
	}
	allocs := make([]cleanAllocation, 0, len(in.Allocations))
	allocated := decimal.Zero
	seen := []uuid.UUID{}
	for i, a := range in.Allocations {
		field := func(n string) string { return fmt.Sprintf("allocations[%d].%s", i, n) }
		if a.InvoiceID == uuid.Nil {
			f.Add(field("invoice_id"), "Choose an invoice.")
		} else if slices.Contains(seen, a.InvoiceID) {
			f.Add(field("invoice_id"), "This invoice is listed twice.")
		}
		seen = append(seen, a.InvoiceID)
		amt, err := money.Parse(a.Amount, cashSpec)
		switch {
		case err != nil:
			f.Add(field("amount"), err.Error())
		case !amt.IsPositive():
			f.Add(field("amount"), "Enter an amount above zero.")
		}
		allocated = allocated.Add(amt)
		allocs = append(allocs, cleanAllocation{invoiceID: a.InvoiceID, amount: amt})
	}
	if err := f.Err(); err != nil {
		return cleanReceipt{}, err
	}
	if allocated.GreaterThan(amount) {
		return cleanReceipt{}, rowops.FieldErr("allocations", "You can't apply more than the amount received.")
	}
	return cleanReceipt{
		receivedOn: receivedOn, amount: amount, allocated: allocated,
		reference: reference, notes: notes, allocs: allocs,
	}, nil
}

// RecordReceipt records a customer's payment, numbered from the receipt
// series of the branch's business entity, credits their account and applies
// it to the invoices given. Whatever isn't applied stays on account as an
// advance (unallocated_amount).
func (s *Service) RecordReceipt(ctx context.Context, in ReceiptInput) (Payment, error) {
	cr, err := validateReceipt(in)
	if err != nil {
		return Payment{}, err
	}
	if !allowedIn(ctx, permissions.PaymentRecord, in.BranchID) {
		return Payment{}, errBranchDenied()
	}
	var out Payment
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = s.recordReceiptTx(ctx, tx, in, cr)
		return err
	})
	return out, err
}

// RecordDeliveryCODTx records a COD payment collected by a driver on a delivery
// stop inside the caller's transaction.
func (s *Service) RecordDeliveryCODTx(ctx context.Context, tx pgx.Tx, in ReceiptInput) (Payment, error) {
	cr, err := validateReceipt(in)
	if err != nil {
		return Payment{}, err
	}
	return s.recordReceiptTx(ctx, tx, in, cr)
}

func (s *Service) recordReceiptTx(ctx context.Context, tx pgx.Tx, in ReceiptInput, cr cleanReceipt) (Payment, error) {
	t := rowops.Tenancy(ctx)
	branch, err := loadBranch(ctx, tx, in.BranchID, "branch_id")
	if err != nil {
		return Payment{}, err
	}
	if !branch.Active {
		return Payment{}, rowops.FieldErr("branch_id", "This branch is inactive or archived.")
	}
	date := branch.Today
	if cr.receivedOn != nil {
		if cr.receivedOn.After(branch.Today) {
			return Payment{}, rowops.FieldErr("received_on", "The date can't be in the future.")
		}
		date = *cr.receivedOn
	}
	if _, err := receivables.Lock(ctx, tx, in.CustomerID, "customer_id"); err != nil {
		return Payment{}, err
	}
	if _, err := loadModes(ctx, tx, []cleanPayment{{modeID: in.PaymentModeID}}); err != nil {
		var ae *apperr.Error
		if errors.As(err, &ae) {
			return Payment{}, rowops.FieldErr("payment_mode_id", "Choose an active payment mode.")
		}
		return Payment{}, err
	}

	// Invoices are locked in id order so concurrent receipts can't deadlock.
	sorted := slices.Clone(cr.allocs)
	slices.SortFunc(sorted, func(a, b cleanAllocation) int { return strings.Compare(a.invoiceID.String(), b.invoiceID.String()) })
	bad := httpx.FieldErrors{}
	index := func(id uuid.UUID) int {
		return slices.IndexFunc(cr.allocs, func(a cleanAllocation) bool { return a.invoiceID == id })
	}
	type invRow struct {
		customer *uuid.UUID
		entity   uuid.UUID
		status   string
		total    decimal.Decimal
		paid     decimal.Decimal
		credited decimal.Decimal
	}
	invs := map[uuid.UUID]invRow{}
	for _, a := range sorted {
		var (
			r           invRow
			total, paid string
			credited    string
		)
		err := tx.QueryRow(ctx, `SELECT customer_id, business_entity_id, status, grand_total::text, amount_paid::text,
				amount_credited::text
			FROM invoices WHERE id = $1 FOR UPDATE`, a.invoiceID).Scan(&r.customer, &r.entity, &r.status, &total, &paid, &credited)
		field := fmt.Sprintf("allocations[%d].invoice_id", index(a.invoiceID))
		if errors.Is(err, pgx.ErrNoRows) {
			bad.Add(field, "Invoice not found.")
			continue
		}
		if err != nil {
			return Payment{}, err
		}
		r.total, r.paid, r.credited = decimal.RequireFromString(total), decimal.RequireFromString(paid), decimal.RequireFromString(credited)
		due := r.total.Sub(r.paid).Sub(r.credited)
		switch {
		case r.customer == nil || *r.customer != in.CustomerID:
			bad.Add(field, "This invoice belongs to another customer.")
		case r.status != "finalised":
			bad.Add(field, "Only finalised invoices can be paid.")
		case r.entity != branch.EntityID:
			bad.Add(field, "This invoice was issued by another business entity; record the payment at one of its branches.")
		case a.amount.GreaterThan(due):
			bad.Add(fmt.Sprintf("allocations[%d].amount", index(a.invoiceID)),
				fmt.Sprintf("Only %s is due on this invoice.", money.Format(due)))
		}
		invs[a.invoiceID] = r
	}
	if err := bad.Err(); err != nil {
		return Payment{}, err
	}

	number, err := numbering.Next(ctx, tx, t.TenantID, branch.EntityID, numbering.PaymentReceipt, date)
	if err != nil {
		return Payment{}, err
	}
	id := uuid.Must(uuid.NewV7())
	if _, err := tx.Exec(ctx, `INSERT INTO payments (id, tenant_id, source, number, business_entity_id, branch_id,
			customer_id, payment_mode_id, amount, received_on, reference, notes, unallocated_amount, created_by)
		VALUES ($1, $2, 'receipt', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		id, t.TenantID, number, branch.EntityID, in.BranchID, in.CustomerID, in.PaymentModeID, cr.amount, date,
		cr.reference, cr.notes, cr.amount.Sub(cr.allocated), t.UserID); err != nil {
		return Payment{}, err
	}
	for _, a := range cr.allocs {
		if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id, tenant_id, payment_id, invoice_id, amount, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`, uuid.Must(uuid.NewV7()), t.TenantID, id, a.invoiceID, a.amount, t.UserID); err != nil {
			return Payment{}, err
		}
		r := invs[a.invoiceID]
		paid := r.paid.Add(a.amount)
		if _, err := tx.Exec(ctx, `UPDATE invoices SET amount_paid = $2, payment_status = $3, version = version + 1
			WHERE id = $1`, a.invoiceID, paid, paymentStatus(r.total, paid.Add(r.credited))); err != nil {
			return Payment{}, err
		}
	}
	if err := receivables.Post(ctx, tx, []receivables.Entry{{CustomerID: in.CustomerID, BranchID: in.BranchID,
		Date: date, DocType: receivables.DocPayment, DocID: id, DocNumber: number, Debit: decimal.Zero, Credit: cr.amount}}); err != nil {
		return Payment{}, err
	}
	out, err := loadPayment(ctx, tx, id)
	if err != nil {
		return Payment{}, err
	}
	if err := rowops.Record(ctx, tx, "payment.recorded", "payment", id, nil, out); err != nil {
		return Payment{}, err
	}
	return out, nil
}

// PaymentOf returns one payment with its allocations.
func (s *Service) PaymentOf(ctx context.Context, id uuid.UUID) (Payment, error) {
	var p Payment
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		p, err = loadPayment(ctx, tx, id)
		if err == nil && !allowedIn(ctx, permissions.PaymentView, p.Branch.ID) {
			err = errPaymentNotFound()
		}
		return err
	})
	return p, err
}

var PaymentListSpec = listq.Spec{
	Sorts: map[string]string{
		"received_on": "p.received_on", "amount": "p.amount", "number": "p.number", "created_at": "p.created_at",
	},
	DefaultSort: "-created_at",
	IDColumn:    "p.id",
}

var PaymentSources = []string{"pos_sale", "receipt"}

type PaymentFilter struct {
	BranchID      *uuid.UUID
	CustomerID    *uuid.UUID
	PaymentModeID *uuid.UUID
	Sources       []string
	From, To      *time.Time
	Unallocated   bool
}

func (s *Service) Payments(ctx context.Context, p listq.Params, f PaymentFilter) ([]Payment, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("p.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		w.Add("p.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("p.customer_id = ?", *f.CustomerID)
	}
	if f.PaymentModeID != nil {
		w.Add("p.payment_mode_id = ?", *f.PaymentModeID)
	}
	if len(f.Sources) > 0 {
		w.Add("p.source = ANY(?)", f.Sources)
	}
	if f.From != nil {
		w.Add("p.received_on >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("p.received_on <= ?", *f.To)
	}
	if f.Unallocated {
		w.Add("p.unallocated_amount > 0")
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(p.number ILIKE ? OR p.reference ILIKE ?)", like, like)
	}
	out := []Payment{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM payments p `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, paymentSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Payment, error) { return scanPayment(r) })
		return err
	})
	return out, p.Meta(total), err
}
