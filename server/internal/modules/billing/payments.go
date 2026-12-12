package billing

import (
	"context"
	"errors"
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
	ID                 uuid.UUID    `json:"id"`
	Source             string       `json:"source"`
	Number             *string      `json:"number"`
	Branch             BranchRef    `json:"branch"`
	Customer           *Ref         `json:"customer"`
	PaymentMode        Ref          `json:"payment_mode"`
	Amount             string       `json:"amount"`
	Tendered           *string      `json:"tendered"`
	ReceivedOn         string       `json:"received_on"`
	Reference          string       `json:"reference"`
	Notes              string       `json:"notes"`
	UnallocatedAmount  string       `json:"unallocated_amount"`
	Status             string       `json:"status"`
	ReconciledAt       *time.Time   `json:"reconciled_at,omitempty"`
	ReconcileReference string       `json:"reconcile_reference,omitempty"`
	CancelledAt        *time.Time   `json:"cancelled_at,omitempty"`
	CancelReason       string       `json:"cancel_reason,omitempty"`
	CreatedBy          Ref          `json:"created_by"`
	CreatedAt          time.Time    `json:"created_at"`
	Version            int          `json:"version"`
	Allocations        []Allocation `json:"allocations,omitempty"`
}

const paymentSelect = `SELECT p.id, p.source, p.number, b.id, b.name, b.code, c.id, c.name, m.id, m.name,
	p.amount::text, p.tendered::text, p.received_on, p.reference, p.notes, p.unallocated_amount::text, p.status,
	p.reconciled_at, p.reconcile_reference, p.cancelled_at, p.cancel_reason,
	u.id, u.name, p.created_at, p.version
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
		&p.Status, &p.ReconciledAt, &p.ReconcileReference, &p.CancelledAt, &p.CancelReason,
		&p.CreatedBy.ID, &p.CreatedBy.Name, &p.CreatedAt, &p.Version)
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
	rows, err := tx.Query(ctx, `SELECT i.id, i.number, SUM(a.amount)::text, MIN(a.created_at) FROM payment_allocations a
		JOIN payments p ON p.id = a.payment_id
		JOIN invoices i ON i.id = a.invoice_id
		WHERE a.payment_id = $1 AND p.status <> 'cancelled'
		GROUP BY i.id, i.number
		ORDER BY MIN(a.created_at), i.id`, id)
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
	allocs, allocated := validateAllocations(in.Allocations, f)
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
	if err := applyAllocationsTx(ctx, tx, in.CustomerID, branch.EntityID, id, cr.allocs); err != nil {
		return Payment{}, err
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
var ReceiptStatuses = []string{"recorded", "reconciled", "cancelled"}

type PaymentFilter struct {
	BranchID      *uuid.UUID
	CustomerID    *uuid.UUID
	PaymentModeID *uuid.UUID
	Sources       []string
	Statuses      []string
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
	if len(f.Statuses) > 0 {
		w.Add("p.status = ANY(?)", f.Statuses)
	}
	if f.From != nil {
		w.Add("p.received_on >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("p.received_on <= ?", *f.To)
	}
	if f.Unallocated {
		w.Add("p.unallocated_amount > 0 AND p.status <> 'cancelled'")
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
