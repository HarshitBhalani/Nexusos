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
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type StandaloneRefundInput struct {
	CustomerID    uuid.UUID  `json:"customer_id"`
	BranchID      uuid.UUID  `json:"branch_id"`
	PaymentModeID uuid.UUID  `json:"payment_mode_id"`
	PaymentID     *uuid.UUID `json:"payment_id"`
	Amount        string     `json:"amount"`
	RefundDate    *string    `json:"refund_date"`
	Reference     string     `json:"reference"`
	Reason        string     `json:"reason"`
}

type CustomerRefund struct {
	ID           uuid.UUID  `json:"id"`
	CreditNoteID *uuid.UUID `json:"credit_note_id,omitempty"`
	Payment      *Ref       `json:"payment,omitempty"`
	Branch       BranchRef  `json:"branch"`
	Customer     *Ref       `json:"customer"`
	PaymentMode  Ref        `json:"payment_mode"`
	Amount       string     `json:"amount"`
	RefundDate   string     `json:"refund_date"`
	Reference    string     `json:"reference"`
	Reason       string     `json:"reason"`
	CreatedBy    Ref        `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
}

const refundSelect = `SELECT r.id, r.credit_note_id, p.id, p.number, b.id, b.name, b.code,
	COALESCE(c.id, cn_cust.id), COALESCE(c.name, cn_cust.name),
	m.id, m.name, r.amount::text, r.refund_date, r.reference, r.reason, u.id, u.name, r.created_at
	FROM refunds r
	JOIN branches b ON b.id = r.branch_id
	JOIN payment_modes m ON m.id = r.payment_mode_id
	JOIN users u ON u.id = r.created_by
	LEFT JOIN payments p ON p.id = r.payment_id
	LEFT JOIN customers c ON c.id = r.customer_id
	LEFT JOIN credit_notes cn ON cn.id = r.credit_note_id
	LEFT JOIN customers cn_cust ON cn_cust.id = cn.customer_id`

func scanCustomerRefund(row pgx.Row) (CustomerRefund, error) {
	var (
		rf         CustomerRefund
		payID      *uuid.UUID
		payNum     *string
		custID     *uuid.UUID
		custName   *string
		refundDate time.Time
	)
	err := row.Scan(&rf.ID, &rf.CreditNoteID, &payID, &payNum, &rf.Branch.ID, &rf.Branch.Name, &rf.Branch.Code,
		&custID, &custName, &rf.PaymentMode.ID, &rf.PaymentMode.Name, &rf.Amount, &refundDate,
		&rf.Reference, &rf.Reason, &rf.CreatedBy.ID, &rf.CreatedBy.Name, &rf.CreatedAt)
	if err != nil {
		return rf, err
	}
	if payID != nil {
		name := ""
		if payNum != nil {
			name = *payNum
		}
		rf.Payment = &Ref{ID: *payID, Name: name}
	}
	if custID != nil && custName != nil {
		rf.Customer = &Ref{ID: *custID, Name: *custName}
	}
	rf.Amount = money.FormatDB(rf.Amount)
	rf.RefundDate = refundDate.Format(dateLayout)
	return rf, nil
}

func errRefundNotFound() error { return apperr.NotFound("Refund not found.") }

func loadCustomerRefund(ctx context.Context, tx pgx.Tx, id uuid.UUID) (CustomerRefund, error) {
	rf, err := scanCustomerRefund(tx.QueryRow(ctx, refundSelect+` WHERE r.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return rf, errRefundNotFound()
	}
	return rf, err
}

// IssueRefund pays back an unallocated receipt balance or customer credit
// advance and posts an AR debit ledger entry.
func (s *Service) IssueRefund(ctx context.Context, in StandaloneRefundInput) (CustomerRefund, error) {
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
	if in.PaymentID != nil && *in.PaymentID == uuid.Nil {
		f.Add("payment_id", "Choose a valid payment.")
	}
	amount, err := money.Parse(in.Amount, cashSpec)
	switch {
	case err != nil:
		f.Add("amount", err.Error())
	case !amount.IsPositive():
		f.Add("amount", "Enter an amount above zero.")
	}
	var refundDate *time.Time
	if in.RefundDate != nil {
		d, err := time.Parse(dateLayout, *in.RefundDate)
		if err != nil {
			f.Add("refund_date", "Use a date like 2026-04-01.")
		} else {
			refundDate = &d
		}
	}
	reference := strings.TrimSpace(in.Reference)
	if len([]rune(reference)) > 100 {
		f.Add("reference", "Use at most 100 characters.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) < 1 || len([]rune(reason)) > 500 {
		f.Add("reason", "Provide a refund reason (1–500 characters).")
	}
	if err := f.Err(); err != nil {
		return CustomerRefund{}, err
	}
	if !allowedIn(ctx, permissions.RefundCreate, in.BranchID) {
		return CustomerRefund{}, errBranchDenied()
	}

	var out CustomerRefund
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		branch, err := loadBranch(ctx, tx, in.BranchID, "branch_id")
		if err != nil {
			return err
		}
		if !branch.Active {
			return rowops.FieldErr("branch_id", "This branch is inactive or archived.")
		}
		date := branch.Today
		if refundDate != nil {
			if refundDate.After(branch.Today) {
				return rowops.FieldErr("refund_date", "The date can't be in the future.")
			}
			date = *refundDate
		}
		if _, err := loadModes(ctx, tx, []cleanPayment{{modeID: in.PaymentModeID}}); err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) {
				return rowops.FieldErr("payment_mode_id", "Choose an active payment mode.")
			}
			return err
		}
		acct, err := receivables.Lock(ctx, tx, in.CustomerID, "customer_id")
		if err != nil {
			return err
		}

		docNum := reference
		if docNum == "" {
			docNum = "REFUND"
		}
		if in.PaymentID != nil {
			var (
				pCustID          *uuid.UUID
				pEntityID        uuid.UUID
				pSource, pStatus string
				pNum             *string
				pUnallocStr      string
			)
			err := tx.QueryRow(ctx, `SELECT customer_id, business_entity_id, source, status, number, unallocated_amount::text
				FROM payments WHERE id = $1 FOR UPDATE`, *in.PaymentID).
				Scan(&pCustID, &pEntityID, &pSource, &pStatus, &pNum, &pUnallocStr)
			if errors.Is(err, pgx.ErrNoRows) {
				return rowops.FieldErr("payment_id", "Payment not found.")
			}
			if err != nil {
				return err
			}
			switch {
			case pSource != "receipt" || pCustID == nil || *pCustID != in.CustomerID:
				return rowops.FieldErr("payment_id", "Choose a receipt belonging to this customer.")
			case pEntityID != branch.EntityID:
				return rowops.FieldErr("payment_id", "This receipt belongs to another business entity.")
			case pStatus == "cancelled":
				return apperr.Conflict("INVALID_STATE", "Cancelled payments cannot be refunded.")
			}
			unalloc := decimal.RequireFromString(pUnallocStr)
			if amount.GreaterThan(unalloc) {
				return apperr.Conflict("REFUND_EXCEEDS_UNALLOCATED",
					"Refund exceeds this payment's unallocated amount ("+money.Format(unalloc)+").")
			}
			if _, err := tx.Exec(ctx, `UPDATE payments SET unallocated_amount = $2, version = version + 1 WHERE id = $1`,
				*in.PaymentID, unalloc.Sub(amount)); err != nil {
				return err
			}
			if pNum != nil && *pNum != "" {
				docNum = *pNum
			}
		} else {
			creditAvail := acct.Outstanding.Neg()
			if creditAvail.IsNegative() {
				creditAvail = decimal.Zero
			}
			if amount.GreaterThan(creditAvail) {
				return apperr.Conflict("REFUND_EXCEEDS_CREDIT",
					"Only "+money.Format(creditAvail)+" advance credit is available to refund on this account.")
			}
		}

		refundID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO refunds (id, tenant_id, customer_id, payment_id, branch_id, payment_mode_id,
				amount, refund_date, reference, reason, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`,
			refundID, t.TenantID, in.CustomerID, in.PaymentID, in.BranchID, in.PaymentModeID,
			amount, date, reference, reason, t.UserID); err != nil {
			return err
		}
		if err := receivables.Post(ctx, tx, []receivables.Entry{{
			CustomerID: in.CustomerID, BranchID: in.BranchID, Date: date,
			DocType: receivables.DocRefund, DocID: refundID, DocNumber: docNum,
			Debit: amount, Credit: decimal.Zero,
		}}); err != nil {
			return err
		}
		out, err = loadCustomerRefund(ctx, tx, refundID)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "refund.issued", "refund", refundID, nil, out)
	})
	return out, err
}

func (s *Service) RefundOf(ctx context.Context, id uuid.UUID) (CustomerRefund, error) {
	var rf CustomerRefund
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		rf, err = loadCustomerRefund(ctx, tx, id)
		if err == nil && !allowedIn(ctx, permissions.PaymentView, rf.Branch.ID) {
			err = errRefundNotFound()
		}
		return err
	})
	return rf, err
}

var RefundListSpec = listq.Spec{
	Sorts: map[string]string{
		"refund_date": "r.refund_date", "amount": "r.amount", "created_at": "r.created_at",
	},
	DefaultSort: "-created_at",
	IDColumn:    "r.id",
}

type RefundFilter struct {
	BranchID      *uuid.UUID
	CustomerID    *uuid.UUID
	PaymentID     *uuid.UUID
	PaymentModeID *uuid.UUID
	Standalone    *bool
	From, To      *time.Time
}

func (s *Service) Refunds(ctx context.Context, p listq.Params, f RefundFilter) ([]CustomerRefund, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("r.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		w.Add("r.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("COALESCE(r.customer_id, cn.customer_id) = ?", *f.CustomerID)
	}
	if f.PaymentID != nil {
		w.Add("r.payment_id = ?", *f.PaymentID)
	}
	if f.PaymentModeID != nil {
		w.Add("r.payment_mode_id = ?", *f.PaymentModeID)
	}
	if f.Standalone != nil {
		if *f.Standalone {
			w.Add("r.credit_note_id IS NULL")
		} else {
			w.Add("r.credit_note_id IS NOT NULL")
		}
	}
	if f.From != nil {
		w.Add("r.refund_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("r.refund_date <= ?", *f.To)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(r.reference ILIKE ? OR r.reason ILIKE ? OR p.number ILIKE ? OR COALESCE(c.name, cn_cust.name, '') ILIKE ?)",
			like, like, like, like)
	}

	const joins = `
		LEFT JOIN payments p ON p.id = r.payment_id
		LEFT JOIN customers c ON c.id = r.customer_id
		LEFT JOIN credit_notes cn ON cn.id = r.credit_note_id
		LEFT JOIN customers cn_cust ON cn_cust.id = cn.customer_id`

	out := []CustomerRefund{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM refunds r `+joins+` `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, refundSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CustomerRefund, error) { return scanCustomerRefund(r) })
		return err
	})
	return out, p.Meta(total), err
}
