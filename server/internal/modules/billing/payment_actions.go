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
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type AllocatePaymentInput struct {
	Version     *int              `json:"version"`
	Allocations []AllocationInput `json:"allocations"`
}

type CancelPaymentInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type ReconcilePaymentItem struct {
	PaymentID uuid.UUID `json:"payment_id"`
	Version   *int      `json:"version"`
	Reference string    `json:"reference"`
}

type ReconcilePaymentsInput struct {
	Reference string                 `json:"reference"`
	Items     []ReconcilePaymentItem `json:"items"`
}

type ReconcileResult struct {
	Payments []Payment `json:"payments"`
}

func validateAllocations(raw []AllocationInput, f httpx.FieldErrors) ([]cleanAllocation, decimal.Decimal) {
	if len(raw) > maxAllocations {
		f.Add("allocations", fmt.Sprintf("Apply to at most %d invoices at once.", maxAllocations))
	}
	allocs := make([]cleanAllocation, 0, len(raw))
	allocated := decimal.Zero
	seen := make([]uuid.UUID, 0, len(raw))
	for i, a := range raw {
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
	return allocs, allocated
}

// applyAllocationsTx locks invoices in ID order, validates ownership/entity/due,
// upserts active payment_allocations rows, and updates invoice payment totals.
func applyAllocationsTx(ctx context.Context, tx pgx.Tx, customerID, entityID, paymentID uuid.UUID, allocs []cleanAllocation) error {
	if len(allocs) == 0 {
		return nil
	}
	t := rowops.Tenancy(ctx)
	sorted := slices.Clone(allocs)
	slices.SortFunc(sorted, func(a, b cleanAllocation) int { return strings.Compare(a.invoiceID.String(), b.invoiceID.String()) })

	bad := httpx.FieldErrors{}
	index := func(id uuid.UUID) int {
		return slices.IndexFunc(allocs, func(a cleanAllocation) bool { return a.invoiceID == id })
	}
	type invRow struct {
		customer *uuid.UUID
		entity   uuid.UUID
		status   string
		total    decimal.Decimal
		paid     decimal.Decimal
		credited decimal.Decimal
	}
	invs := make(map[uuid.UUID]invRow, len(sorted))
	for _, a := range sorted {
		var (
			r                 invRow
			total, paid, cred string
		)
		err := tx.QueryRow(ctx, `SELECT customer_id, business_entity_id, status, grand_total::text, amount_paid::text,
				amount_credited::text
			FROM invoices WHERE id = $1 FOR UPDATE`, a.invoiceID).Scan(&r.customer, &r.entity, &r.status, &total, &paid, &cred)
		field := fmt.Sprintf("allocations[%d].invoice_id", index(a.invoiceID))
		if errors.Is(err, pgx.ErrNoRows) {
			bad.Add(field, "Invoice not found.")
			continue
		}
		if err != nil {
			return err
		}
		r.total = decimal.RequireFromString(total)
		r.paid = decimal.RequireFromString(paid)
		r.credited = decimal.RequireFromString(cred)
		due := r.total.Sub(r.paid).Sub(r.credited)
		switch {
		case r.customer == nil || *r.customer != customerID:
			bad.Add(field, "This invoice belongs to another customer.")
		case r.status != "finalised":
			bad.Add(field, "Only finalised invoices can be paid.")
		case r.entity != entityID:
			bad.Add(field, "This invoice was issued by another business entity; record the payment at one of its branches.")
		case a.amount.GreaterThan(due):
			bad.Add(fmt.Sprintf("allocations[%d].amount", index(a.invoiceID)),
				fmt.Sprintf("Only %s is due on this invoice.", money.Format(due)))
		}
		invs[a.invoiceID] = r
	}
	if err := bad.Err(); err != nil {
		return err
	}

	for _, a := range allocs {
		if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id, tenant_id, payment_id, invoice_id, amount, created_by)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.Must(uuid.NewV7()), t.TenantID, paymentID, a.invoiceID, a.amount, t.UserID); err != nil {
			return err
		}
		r := invs[a.invoiceID]
		paid := r.paid.Add(a.amount)
		if _, err := tx.Exec(ctx, `UPDATE invoices SET amount_paid = $2, payment_status = $3, version = version + 1
			WHERE id = $1`, a.invoiceID, paid, paymentStatus(r.total, paid.Add(r.credited))); err != nil {
			return err
		}
	}
	return nil
}

// AllocatePayment allocates part or all of a receipt's unallocated balance to
// finalised invoices for the same customer and business entity.
func (s *Service) AllocatePayment(ctx context.Context, id uuid.UUID, in AllocatePaymentInput) (Payment, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	if len(in.Allocations) == 0 {
		f.Add("allocations", "Choose at least one invoice to allocate.")
	}
	allocs, allocated := validateAllocations(in.Allocations, f)
	if err := f.Err(); err != nil {
		return Payment{}, err
	}

	var out Payment
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var (
			branchID, entityID uuid.UUID
			customerID         *uuid.UUID
			source, status     string
			unallocStr         string
			version            int
		)
		err := tx.QueryRow(ctx, `SELECT branch_id, business_entity_id, customer_id, source, status,
				unallocated_amount::text, version
			FROM payments WHERE id = $1 FOR UPDATE`, id).
			Scan(&branchID, &entityID, &customerID, &source, &status, &unallocStr, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errPaymentNotFound()
		}
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.PaymentRecord, branchID) {
			return errBranchDenied()
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if source != "receipt" || customerID == nil {
			return apperr.Conflict("INVALID_STATE", "Only customer receipts can be allocated to invoices.")
		}
		if status == "cancelled" {
			return apperr.Conflict("INVALID_STATE", "Cancelled payments cannot be allocated.")
		}
		unalloc := decimal.RequireFromString(unallocStr)
		if allocated.GreaterThan(unalloc) {
			return apperr.Conflict("EXCEEDS_UNALLOCATED",
				fmt.Sprintf("Only %s is unallocated on this payment.", money.Format(unalloc)))
		}
		before, err := loadPayment(ctx, tx, id)
		if err != nil {
			return err
		}

		if err := applyAllocationsTx(ctx, tx, *customerID, entityID, id, allocs); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE payments SET unallocated_amount = $2, version = version + 1 WHERE id = $1`,
			id, unalloc.Sub(allocated)); err != nil {
			return err
		}
		out, err = loadPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "payment.allocated", "payment", id, before, out)
	})
	return out, err
}

// CancelPayment cancels an unreconciled receipt, deactivates any invoice
// allocations (reducing invoice amount_paid), and posts an AR payment_reversal debit.
func (s *Service) CancelPayment(ctx context.Context, id uuid.UUID, in CancelPaymentInput) (Payment, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) < 1 || len([]rune(reason)) > 500 {
		f.Add("reason", "Provide a cancellation reason (1–500 characters).")
	}
	if err := f.Err(); err != nil {
		return Payment{}, err
	}

	var out Payment
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var (
			branchID, customerID *uuid.UUID
			source, status       string
			number               *string
			amountStr            string
			version              int
			receivedOn           time.Time
		)
		var bID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT branch_id, customer_id, source, status, number, amount::text, version, received_on
			FROM payments WHERE id = $1 FOR UPDATE`, id).
			Scan(&bID, &customerID, &source, &status, &number, &amountStr, &version, &receivedOn)
		branchID = &bID
		if errors.Is(err, pgx.ErrNoRows) {
			return errPaymentNotFound()
		}
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.PaymentCancel, *branchID) {
			return errBranchDenied()
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		switch {
		case source != "receipt" || customerID == nil:
			return apperr.Conflict("INVALID_STATE", "Retail POS payments cannot be cancelled; issue a credit note instead.")
		case status == "cancelled":
			return apperr.Conflict("INVALID_STATE", "This payment is already cancelled.")
		case status == "reconciled":
			return apperr.Conflict("PAYMENT_RECONCILED", "Reconciled payments cannot be cancelled.")
		}

		// A18: a payment received in a locked period or closed FY stays as recorded.
		if err := rowops.CheckOpenPeriod(ctx, tx, receivedOn); err != nil {
			return err
		}

		var hasRefunds bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM refunds WHERE payment_id = $1)`, id).Scan(&hasRefunds); err != nil {
			return err
		}
		if hasRefunds {
			return apperr.Conflict("PAYMENT_HAS_REFUNDS", "Payments with issued refunds cannot be cancelled.")
		}

		if _, err := receivables.Lock(ctx, tx, *customerID, "customer_id"); err != nil {
			return err
		}
		before, err := loadPayment(ctx, tx, id)
		if err != nil {
			return err
		}

		// Reverse active allocations against their invoices in ID order.
		rows, err := tx.Query(ctx, `SELECT a.invoice_id, SUM(a.amount)::text
			FROM payment_allocations a WHERE a.payment_id = $1 GROUP BY a.invoice_id ORDER BY a.invoice_id`, id)
		if err != nil {
			return err
		}
		type revAlloc struct {
			invoiceID uuid.UUID
			amount    decimal.Decimal
		}
		revs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (revAlloc, error) {
			var ra revAlloc
			var s string
			err := r.Scan(&ra.invoiceID, &s)
			ra.amount = decimal.RequireFromString(s)
			return ra, err
		})
		if err != nil {
			return err
		}
		for _, ra := range revs {
			var totalStr, paidStr, credStr string
			if err := tx.QueryRow(ctx, `SELECT grand_total::text, amount_paid::text, amount_credited::text
				FROM invoices WHERE id = $1 FOR UPDATE`, ra.invoiceID).Scan(&totalStr, &paidStr, &credStr); err != nil {
				return err
			}
			total := decimal.RequireFromString(totalStr)
			paid := decimal.RequireFromString(paidStr).Sub(ra.amount)
			cred := decimal.RequireFromString(credStr)
			if paid.IsNegative() {
				paid = decimal.Zero
			}
			if _, err := tx.Exec(ctx, `UPDATE invoices SET amount_paid = $2, payment_status = $3, version = version + 1
				WHERE id = $1`, ra.invoiceID, paid, paymentStatus(total, paid.Add(cred))); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE payments
			SET status = 'cancelled', unallocated_amount = 0, cancelled_by = $2, cancelled_at = now(),
				cancel_reason = $3, version = version + 1
			WHERE id = $1`, id, t.UserID, reason); err != nil {
			return err
		}

		branch, err := loadBranch(ctx, tx, *branchID, "branch_id")
		if err != nil {
			return err
		}
		docNum := ""
		if number != nil {
			docNum = *number
		}
		amt := decimal.RequireFromString(amountStr)
		if err := receivables.Post(ctx, tx, []receivables.Entry{{
			CustomerID: *customerID, BranchID: *branchID, Date: branch.Today,
			DocType: receivables.DocPaymentReversal, DocID: id, DocNumber: docNum,
			Debit: amt, Credit: decimal.Zero,
		}}); err != nil {
			return err
		}
		out, err = loadPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "payment.cancelled", "payment", id, before, out)
	})
	return out, err
}

// ReconcilePayments marks a batch of recorded payments as reconciled against
// a bank/settlement statement reference.
func (s *Service) ReconcilePayments(ctx context.Context, in ReconcilePaymentsInput) (ReconcileResult, error) {
	f := httpx.FieldErrors{}
	topRef := strings.TrimSpace(in.Reference)
	if len([]rune(topRef)) > 100 {
		f.Add("reference", "Use at most 100 characters.")
	}
	if len(in.Items) == 0 || len(in.Items) > maxAllocations {
		f.Add("items", fmt.Sprintf("Choose 1–%d payments to reconcile.", maxAllocations))
	}
	seen := make([]uuid.UUID, 0, len(in.Items))
	type cleanItem struct {
		id      uuid.UUID
		version int
		ref     string
	}
	items := make([]cleanItem, 0, len(in.Items))
	for i, it := range in.Items {
		field := func(n string) string { return fmt.Sprintf("items[%d].%s", i, n) }
		if it.PaymentID == uuid.Nil {
			f.Add(field("payment_id"), "Choose a payment.")
		} else if slices.Contains(seen, it.PaymentID) {
			f.Add(field("payment_id"), "This payment is listed twice.")
		}
		seen = append(seen, it.PaymentID)
		if it.Version == nil {
			f.Add(field("version"), "Include the version you read.")
		}
		ref := strings.TrimSpace(it.Reference)
		if ref == "" {
			ref = topRef
		}
		if len([]rune(ref)) > 100 {
			f.Add(field("reference"), "Use at most 100 characters.")
		}
		var ver int
		if it.Version != nil {
			ver = *it.Version
		}
		items = append(items, cleanItem{id: it.PaymentID, version: ver, ref: ref})
	}
	if err := f.Err(); err != nil {
		return ReconcileResult{}, err
	}

	var res ReconcileResult
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		sorted := slices.Clone(items)
		slices.SortFunc(sorted, func(a, b cleanItem) int { return strings.Compare(a.id.String(), b.id.String()) })

		for _, it := range sorted {
			var (
				branchID uuid.UUID
				status   string
				version  int
			)
			err := tx.QueryRow(ctx, `SELECT branch_id, status, version FROM payments WHERE id = $1 FOR UPDATE`, it.id).
				Scan(&branchID, &status, &version)
			if errors.Is(err, pgx.ErrNoRows) {
				return errPaymentNotFound()
			}
			if err != nil {
				return err
			}
			if !allowedIn(ctx, permissions.PaymentReconcile, branchID) {
				return errBranchDenied()
			}
			if version != it.version {
				return rowops.ErrVersion()
			}
			if status != "recorded" {
				return apperr.Conflict("INVALID_STATE", fmt.Sprintf("Only recorded payments can be reconciled (got %s).", status))
			}
			before, err := loadPayment(ctx, tx, it.id)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE payments
				SET status = 'reconciled', reconciled_by = $2, reconciled_at = now(), reconcile_reference = $3, version = version + 1
				WHERE id = $1`, it.id, t.UserID, it.ref); err != nil {
				return err
			}
			after, err := loadPayment(ctx, tx, it.id)
			if err != nil {
				return err
			}
			if err := rowops.Record(ctx, tx, "payment.reconciled", "payment", it.id, before, after); err != nil {
				return err
			}
		}

		res.Payments = make([]Payment, 0, len(items))
		for _, it := range items {
			p, err := loadPayment(ctx, tx, it.id)
			if err != nil {
				return err
			}
			res.Payments = append(res.Payments, p)
		}
		return nil
	})
	return res, err
}
