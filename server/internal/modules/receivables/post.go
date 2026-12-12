// Package receivables keeps the customer accounts receivable sub-ledger (C1):
// append-only ledger entries, cached balances and credit limits (A6). Every
// change to what a customer owes goes through Post.
package receivables

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// Ledger document types (ledger_entries.doc_type).
const (
	DocInvoice = "invoice"
	DocPayment = "payment"
	// DocCreditNote credits the account for goods returned; DocRefund debits it for money paid back.
	DocCreditNote      = "credit_note"
	DocRefund          = "refund"
	DocInvoiceReversal = "invoice_reversal"
	DocPaymentReversal = "payment_reversal"
)

// Entry is one ledger line: a debit raises what the customer owes, a credit
// lowers it. Exactly one of Debit and Credit is positive.
type Entry struct {
	ID         *uuid.UUID
	CustomerID uuid.UUID
	BranchID   uuid.UUID
	Date       time.Time
	DocType    string
	DocID      uuid.UUID
	DocNumber  string
	Debit      decimal.Decimal
	Credit     decimal.Decimal
}

// Account is a customer's position, read under lock by Lock.
type Account struct {
	CustomerID     uuid.UUID
	Name           string
	Status         string
	ApprovalStatus string
	Archived       bool
	CreditDays     *int
	// Outstanding = opening balance + Σ(debit − credit). Negative = advance held.
	Outstanding decimal.Decimal
	CreditLimit *decimal.Decimal

	GroupID          *uuid.UUID
	GroupName        string
	GroupCreditLimit *decimal.Decimal
	GroupCreditDays  *int
	// GroupOutstanding is the sum over the group's customers (A6).
	GroupOutstanding decimal.Decimal
}

// Lock locks a customer's account for a change to its balance and returns its
// position: the group row first (when the customer is in a group, so
// concurrent sales to the group's outlets are checked one at a time), then
// the customer's balance row. Every writer takes them in this order.
func Lock(ctx context.Context, tx pgx.Tx, customerID uuid.UUID, field string) (Account, error) {
	a := Account{CustomerID: customerID}
	var (
		opening string
		limit   *string
		days    *int16
	)
	err := tx.QueryRow(ctx, `SELECT name, status, approval_status, archived_at IS NOT NULL, opening_balance::text,
			credit_limit::text, credit_days, group_id
		FROM customers WHERE id = $1`, customerID).
		Scan(&a.Name, &a.Status, &a.ApprovalStatus, &a.Archived, &opening, &limit, &days, &a.GroupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, rowops.FieldErr(field, "Customer not found.")
	}
	if err != nil {
		return a, err
	}
	a.CreditLimit = decPtr(limit)
	a.CreditDays = intPtr(days)

	if a.GroupID != nil {
		var glimit *string
		var gdays *int16
		if err := tx.QueryRow(ctx, `SELECT name, credit_limit::text, credit_days FROM customer_groups WHERE id = $1 FOR UPDATE`,
			*a.GroupID).Scan(&a.GroupName, &glimit, &gdays); err != nil {
			return a, err
		}
		a.GroupCreditLimit = decPtr(glimit)
		a.GroupCreditDays = intPtr(gdays)
	}

	t := rowops.Tenancy(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO customer_balances (tenant_id, customer_id) VALUES ($1, $2)
		ON CONFLICT DO NOTHING`, t.TenantID, customerID); err != nil {
		return a, err
	}
	var balance string
	if err := tx.QueryRow(ctx, `SELECT balance::text FROM customer_balances WHERE customer_id = $1 FOR UPDATE`,
		customerID).Scan(&balance); err != nil {
		return a, err
	}
	a.Outstanding = decimal.RequireFromString(opening).Add(decimal.RequireFromString(balance))

	if a.GroupID != nil {
		var sum string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(c.opening_balance + COALESCE(b.balance, 0)), 0)::text
			FROM customers c LEFT JOIN customer_balances b ON b.customer_id = c.id
			WHERE c.group_id = $1`, *a.GroupID).Scan(&sum); err != nil {
			return a, err
		}
		a.GroupOutstanding = decimal.RequireFromString(sum)
	}
	return a, nil
}

// EffectiveCreditDays is the customer's credit period, else the group's.
func (a Account) EffectiveCreditDays() *int {
	if a.CreditDays != nil {
		return a.CreditDays
	}
	return a.GroupCreditDays
}

// CheckCredit refuses raising the account by increase beyond the customer's
// or the group's credit limit (both apply, A6). No limit means no check.
func (a Account) CheckCredit(increase decimal.Decimal) error {
	if !increase.IsPositive() {
		return nil
	}
	over := func(scope string, limit *decimal.Decimal, outstanding decimal.Decimal) error {
		if limit == nil || !outstanding.Add(increase).GreaterThan(*limit) {
			return nil
		}
		available := limit.Sub(outstanding)
		if available.IsNegative() {
			available = decimal.Zero
		}
		msg := "This sale would take the customer over their credit limit."
		if scope == "group" {
			msg = "This sale would take the customer's group over its credit limit."
		}
		return apperr.Conflict("CREDIT_LIMIT_EXCEEDED", msg).WithDetails(map[string]any{
			"scope":        scope,
			"credit_limit": money.Format(*limit),
			"outstanding":  money.Format(outstanding),
			"requested":    money.Format(increase),
			"available":    money.Format(available),
		})
	}
	if err := over("customer", a.CreditLimit, a.Outstanding); err != nil {
		return err
	}
	if a.GroupID != nil {
		return over("group", a.GroupCreditLimit, a.GroupOutstanding)
	}
	return nil
}

// Post appends entries to the ledger and updates the cached balances, in the
// caller's transaction. The caller must hold Lock on each customer.
func Post(ctx context.Context, tx pgx.Tx, entries []Entry) error {
	t := rowops.Tenancy(ctx)
	for _, e := range entries {
		if e.Debit.IsNegative() || e.Credit.IsNegative() || e.Debit.IsPositive() == e.Credit.IsPositive() {
			return errors.New("receivables: an entry needs exactly one positive side")
		}
		if err := rowops.CheckOpenPeriod(ctx, tx, e.Date); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if e.ID != nil {
			id = *e.ID
		}
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries (id, tenant_id, customer_id, branch_id, entry_date,
				doc_type, doc_id, doc_number, debit, credit, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			id, t.TenantID, e.CustomerID, e.BranchID, e.Date, e.DocType, e.DocID, e.DocNumber,
			e.Debit, e.Credit, t.UserID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE customer_balances SET balance = balance + $2 - $3 WHERE customer_id = $1`,
			e.CustomerID, e.Debit, e.Credit)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errors.New("receivables: post without Lock")
		}
	}
	return nil
}

func decPtr(s *string) *decimal.Decimal {
	if s == nil {
		return nil
	}
	d := decimal.RequireFromString(*s)
	return &d
}

func intPtr(v *int16) *int {
	if v == nil {
		return nil
	}
	i := int(*v)
	return &i
}
