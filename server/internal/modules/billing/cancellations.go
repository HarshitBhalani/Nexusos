package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

var CancellationStatuses = []string{"requested", "review_required", "approved", "rejected", "completed"}

var CancellationListSpec = listq.Spec{
	Sorts: map[string]string{
		"requested_at": "c.requested_at",
		"status":       "c.status",
	},
	DefaultSort: "-requested_at",
	IDColumn:    "c.id",
}

type InvoiceCancellation struct {
	ID                    uuid.UUID       `json:"id"`
	InvoiceID             uuid.UUID       `json:"invoice_id"`
	InvoiceNumber         *string         `json:"invoice_number"`
	Channel               string          `json:"channel"`
	Branch                BranchRef       `json:"branch"`
	Customer              *Ref            `json:"customer"`
	CustomerName          string          `json:"customer_name"`
	GrandTotal            string          `json:"grand_total"`
	Reason                string          `json:"reason"`
	Status                string          `json:"status"`
	SupplyFactsConfirmed  json.RawMessage `json:"supply_facts_confirmed"`
	DecisionNote          string          `json:"decision_note"`
	RequestedBy           Ref             `json:"requested_by"`
	RequestedAt           time.Time       `json:"requested_at"`
	ReviewedBy            *Ref            `json:"reviewed_by"`
	ReviewedAt            *time.Time      `json:"reviewed_at"`
	ApprovedBy            *Ref            `json:"approved_by"`
	ApprovedAt            *time.Time      `json:"approved_at"`
	ReversalLedgerEntryID *uuid.UUID      `json:"reversal_ledger_entry_id"`
	CompletedAt           *time.Time      `json:"completed_at"`
	UpdatedAt             time.Time       `json:"updated_at"`
	Version               int             `json:"version"`
}

type CancelInvoiceRequestInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type ReviewCancellationInput struct {
	Version              *int            `json:"version"`
	DecisionNote         string          `json:"decision_note"`
	SupplyFactsConfirmed json.RawMessage `json:"supply_facts_confirmed"`
}

type DecisionCancellationInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type CancellationFilter struct {
	BranchID  *uuid.UUID
	InvoiceID *uuid.UUID
	Statuses  []string
}

func errCancellationNotFound() error { return apperr.NotFound("Invoice cancellation not found.") }

const cancellationSelect = `SELECT c.id, c.invoice_id, i.number, i.channel, b.id, b.name, b.code,
	cust.id, cust.name, i.customer_name, i.grand_total::text, c.reason, c.status,
	c.supply_facts_confirmed, c.decision_note,
	ru.id, ru.name, c.requested_at, vu.id, vu.name, c.reviewed_at,
	au.id, au.name, c.approved_at, c.reversal_ledger_entry_id, c.completed_at, c.updated_at, c.version
	FROM invoice_cancellations c
	JOIN invoices i ON i.id = c.invoice_id
	JOIN branches b ON b.id = i.branch_id
	LEFT JOIN customers cust ON cust.id = i.customer_id
	JOIN users ru ON ru.id = c.requested_by
	LEFT JOIN users vu ON vu.id = c.reviewed_by
	LEFT JOIN users au ON au.id = c.approved_by`

func scanCancellation(row pgx.Row) (InvoiceCancellation, error) {
	var (
		c                     InvoiceCancellation
		custID, revID, appID  *uuid.UUID
		custName, revNm, appN *string
		gt                    string
	)
	err := row.Scan(&c.ID, &c.InvoiceID, &c.InvoiceNumber, &c.Channel,
		&c.Branch.ID, &c.Branch.Name, &c.Branch.Code,
		&custID, &custName, &c.CustomerName, &gt, &c.Reason, &c.Status,
		&c.SupplyFactsConfirmed, &c.DecisionNote,
		&c.RequestedBy.ID, &c.RequestedBy.Name, &c.RequestedAt,
		&revID, &revNm, &c.ReviewedAt,
		&appID, &appN, &c.ApprovedAt,
		&c.ReversalLedgerEntryID, &c.CompletedAt, &c.UpdatedAt, &c.Version)
	if err != nil {
		return c, err
	}
	c.GrandTotal = money.FormatDB(gt)
	if custID != nil && custName != nil {
		c.Customer = &Ref{ID: *custID, Name: *custName}
	}
	if revID != nil && revNm != nil {
		c.ReviewedBy = &Ref{ID: *revID, Name: *revNm}
	}
	if appID != nil && appN != nil {
		c.ApprovedBy = &Ref{ID: *appID, Name: *appN}
	}
	return c, nil
}

func loadCancellation(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (InvoiceCancellation, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM invoice_cancellations WHERE id = $1 FOR UPDATE`, id); err != nil {
			return InvoiceCancellation{}, err
		}
	}
	c, err := scanCancellation(tx.QueryRow(ctx, cancellationSelect+` WHERE c.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, errCancellationNotFound()
	}
	return c, err
}

func (s *Service) Cancellations(ctx context.Context, p listq.Params, f CancellationFilter) ([]InvoiceCancellation, listq.Meta, error) {
	var w listq.Where
	if ids := invoiceBranches(ctx); ids != nil {
		if len(ids) == 0 {
			return []InvoiceCancellation{}, p.Meta(0), nil
		}
		w.Add("i.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		if !allowedIn(ctx, permissions.InvoiceView, *f.BranchID) {
			return nil, listq.Meta{}, errBranchDenied()
		}
		w.Add("i.branch_id = ?", *f.BranchID)
	}
	if f.InvoiceID != nil {
		w.Add("c.invoice_id = ?", *f.InvoiceID)
	}
	if len(f.Statuses) > 0 {
		w.Add("c.status = ANY(?)", f.Statuses)
	}
	if p.Q != "" {
		pat := listq.LikePattern(p.Q)
		w.Add("(i.number ILIKE ? OR i.customer_name ILIKE ? OR c.reason ILIKE ?)", pat, pat, pat)
	}

	var (
		out   []InvoiceCancellation
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		whereSQL, args := w.SQL(), w.Args()
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM invoice_cancellations c JOIN invoices i ON i.id = c.invoice_id `+whereSQL, args...).Scan(&total); err != nil {
			return err
		}
		args = append(args, p.Limit(), p.Offset())
		rows, err := tx.Query(ctx, fmt.Sprintf(cancellationSelect+` %s ORDER BY %s LIMIT $%d OFFSET $%d`,
			whereSQL, p.OrderBy(), len(args)-1, len(args)), args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (InvoiceCancellation, error) {
			return scanCancellation(r)
		})
		return err
	})
	if out == nil {
		out = []InvoiceCancellation{}
	}
	return out, p.Meta(total), err
}

func (s *Service) CancellationOf(ctx context.Context, id uuid.UUID) (InvoiceCancellation, error) {
	var out InvoiceCancellation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c, err := loadCancellation(ctx, tx, id, false)
		if err != nil {
			return err
		}
		if !canViewBranch(ctx, permissions.InvoiceView, c.Branch.ID) {
			return errCancellationNotFound()
		}
		out = c
		return nil
	})
	return out, err
}

// RequestCancellation initiates the cancellation workflow for a finalised invoice (R3).
// Invoices with payments or credit notes must be unsettled first. If linked goods
// have moved (supplied / in_transit / retail counter), the request enters review_required.
func (s *Service) RequestCancellation(ctx context.Context, invoiceID uuid.UUID, in CancelInvoiceRequestInput) (InvoiceCancellation, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		f.Add("reason", "Enter a cancellation reason up to 500 characters.")
	}
	if err := f.Err(); err != nil {
		return InvoiceCancellation{}, err
	}

	var out InvoiceCancellation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		inv, err := lockInvoiceForChange(ctx, tx, invoiceID)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceCancel, inv.Branch.ID) {
			return errBranchDenied()
		}
		if inv.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if inv.Status != "finalised" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This invoice is %s, so only finalised invoices can be cancelled.", inv.Status))
		}
		if decimal.RequireFromString(inv.AmountPaid).IsPositive() || decimal.RequireFromString(inv.AmountCredited).IsPositive() {
			return apperr.Conflict("INVOICE_HAS_SETTLEMENTS",
				"This invoice already has payments or credit notes. Unallocate settlements or issue a credit note instead.")
		}

		if err := checkInvoicePeriodOpen(ctx, tx, inv); err != nil {
			return err
		}
		supply, err := invoiceSupplyState(ctx, tx, inv)
		if err != nil {
			return err
		}
		initStatus := "requested"
		switch supply {
		case supplyStateSupplied:
			return errCancelBlockedSupplied()
		case supplyStateDoubtful:
			initStatus = "review_required"
		}

		t := rowops.Tenancy(ctx)
		cid := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_cancellations (id, tenant_id, invoice_id, reason, status, requested_by)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			cid, t.TenantID, invoiceID, reason, initStatus, t.UserID); err != nil {
			if database.IsUniqueViolation(err, "invoice_cancellations_active_uq") {
				return apperr.Conflict("CANCELLATION_EXISTS", "A cancellation request for this invoice already exists.")
			}
			return err
		}
		if out, err = loadCancellation(ctx, tx, cid, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.cancellation_requested", "invoice", invoiceID,
			map[string]any{"status": inv.Status},
			map[string]any{"cancellation_id": cid, "status": initStatus, "reason": reason})
	})
	return out, err
}

func (s *Service) ReviewCancellation(ctx context.Context, id uuid.UUID, in ReviewCancellationInput) (InvoiceCancellation, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	if len([]rune(strings.TrimSpace(in.DecisionNote))) > 500 {
		f.Add("decision_note", "Use at most 500 characters.")
	}
	var facts SupplyFacts
	if len(in.SupplyFactsConfirmed) == 0 || json.Unmarshal(in.SupplyFactsConfirmed, &facts) != nil {
		f.Add("supply_facts_confirmed", "Confirm the supply facts before clearing review.")
	} else if facts.SupplyStatus != "not_supplied" && facts.SupplyStatus != "supplied" {
		f.Add("supply_facts_confirmed.supply_status", "Confirm whether the goods were supplied: not_supplied or supplied.")
	}
	if err := f.Err(); err != nil {
		return InvoiceCancellation{}, err
	}

	var out InvoiceCancellation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c, err := loadCancellation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceReview, c.Branch.ID) {
			return errBranchDenied()
		}
		if c.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if c.Status != "review_required" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This cancellation is %s and does not need supply review.", c.Status))
		}
		// R3: once the facts are confirmed the matching path applies. Supplied
		// goods can only be corrected with a credit note, so the request closes.
		next, note := "requested", strings.TrimSpace(in.DecisionNote)
		if facts.SupplyStatus == "supplied" {
			next = "rejected"
			if note == "" {
				note = "Goods were supplied. Issue a credit note instead."
			}
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE invoice_cancellations SET status = $5,
				supply_facts_confirmed = $2, decision_note = $3,
				reviewed_by = $4, reviewed_at = now(), version = version + 1 WHERE id = $1`,
			id, in.SupplyFactsConfirmed, note, t.UserID, next); err != nil {
			return err
		}
		if out, err = loadCancellation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.cancellation_reviewed", "invoice_cancellation", id,
			map[string]any{"status": "review_required"},
			map[string]any{"status": next, "decision_note": out.DecisionNote, "supply_status": facts.SupplyStatus})
	})
	return out, err
}

func (s *Service) ApproveCancellation(ctx context.Context, id uuid.UUID, in DecisionCancellationInput) (InvoiceCancellation, error) {
	if in.Version == nil {
		return InvoiceCancellation{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	if len([]rune(strings.TrimSpace(in.Reason))) > 500 {
		return InvoiceCancellation{}, rowops.FieldErr("reason", "Use at most 500 characters.")
	}

	var out InvoiceCancellation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c, err := loadCancellation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceCancel, c.Branch.ID) {
			return errBranchDenied()
		}
		if c.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if c.Status == "review_required" {
			return apperr.Conflict("REVIEW_REQUIRED", "Confirm supply facts on this cancellation before approving.")
		}
		if c.Status != "requested" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This cancellation is %s, so it can't be approved.", c.Status))
		}

		inv, err := lockInvoiceForChange(ctx, tx, c.InvoiceID)
		if err != nil {
			return err
		}
		if inv.Status != "finalised" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Invoice is %s, so it can't be cancelled.", inv.Status))
		}
		if decimal.RequireFromString(inv.AmountPaid).IsPositive() || decimal.RequireFromString(inv.AmountCredited).IsPositive() {
			return apperr.Conflict("INVOICE_HAS_SETTLEMENTS", "This invoice now has payments or credit notes.")
		}
		if err := checkInvoicePeriodOpen(ctx, tx, inv); err != nil {
			return err
		}
		// Supply may have moved since the request or review: re-run R3.
		supply, err := invoiceSupplyState(ctx, tx, inv)
		if err != nil {
			return err
		}
		if supply == supplyStateSupplied {
			return errCancelBlockedSupplied()
		}
		if supply == supplyStateDoubtful && c.ReviewedAt == nil {
			return apperr.Conflict("REVIEW_REQUIRED", "Confirm supply facts on this cancellation before approving.")
		}

		bInfo, err := loadBranch(ctx, tx, inv.Branch.ID, "branch_id")
		if err != nil {
			return err
		}
		var revEntryID *uuid.UUID
		total := decimal.RequireFromString(inv.GrandTotal)
		if inv.Customer != nil && total.IsPositive() {
			if _, err := receivables.Lock(ctx, tx, inv.Customer.ID, "customer_id"); err != nil {
				return err
			}
			eid := uuid.Must(uuid.NewV7())
			revEntryID = &eid
			docNum := inv.DraftRef
			if inv.Number != nil {
				docNum = *inv.Number
			}
			if err := receivables.Post(ctx, tx, []receivables.Entry{{
				ID:         revEntryID,
				CustomerID: inv.Customer.ID,
				BranchID:   inv.Branch.ID,
				Date:       bInfo.Today,
				DocType:    receivables.DocInvoiceReversal,
				DocID:      inv.ID,
				DocNumber:  docNum,
				Debit:      decimal.Zero,
				Credit:     total,
			}}); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `UPDATE invoices SET status = 'cancelled', version = version + 1 WHERE id = $1`, inv.ID); err != nil {
			return err
		}
		if err := releaseInvoiceOrderLinksTx(ctx, tx, inv.ID); err != nil {
			return err
		}

		note := c.DecisionNote
		if r := strings.TrimSpace(in.Reason); r != "" {
			note = r
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE invoice_cancellations SET status = 'completed',
				decision_note = $2, approved_by = $3, approved_at = now(),
				reversal_ledger_entry_id = $4, completed_at = now(), version = version + 1 WHERE id = $1`,
			id, note, t.UserID, revEntryID); err != nil {
			return err
		}
		if out, err = loadCancellation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.cancelled", "invoice", inv.ID,
			map[string]any{"status": "finalised"},
			map[string]any{"status": "cancelled", "cancellation_id": id, "reversal_ledger_entry_id": revEntryID})
	})
	return out, err
}

func (s *Service) RejectCancellation(ctx context.Context, id uuid.UUID, in DecisionCancellationInput) (InvoiceCancellation, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		f.Add("reason", "Enter a rejection reason up to 500 characters.")
	}
	if err := f.Err(); err != nil {
		return InvoiceCancellation{}, err
	}

	var out InvoiceCancellation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c, err := loadCancellation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.InvoiceCancel, c.Branch.ID) {
			return errBranchDenied()
		}
		if c.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if c.Status != "requested" && c.Status != "review_required" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This cancellation is %s, so it can't be rejected.", c.Status))
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE invoice_cancellations SET status = 'rejected',
				decision_note = $2, approved_by = $3, approved_at = now(), version = version + 1 WHERE id = $1`,
			id, reason, t.UserID); err != nil {
			return err
		}
		if out, err = loadCancellation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "invoice.cancellation_rejected", "invoice_cancellation", id,
			map[string]any{"status": c.Status}, map[string]any{"status": "rejected", "reason": reason})
	})
	return out, err
}

// SupplyFacts is what a reviewer confirms on a review_required cancellation.
type SupplyFacts struct {
	SupplyStatus   string `json:"supply_status"`
	GoodsRecovered bool   `json:"goods_recovered"`
	Notes          string `json:"notes,omitempty"`
}

type supplyState int

const (
	supplyStateNotSupplied supplyState = iota
	supplyStateDoubtful
	supplyStateSupplied
)

func errCancelBlockedSupplied() error {
	return apperr.Conflict("CANCELLATION_BLOCKED_SUPPLIED",
		"The goods on this invoice were supplied, so it can't be cancelled. Issue a credit note instead.")
}

// checkInvoicePeriodOpen applies A18 to the invoice's own date: a cancellation
// rewrites that document, so its period must still be open.
func checkInvoicePeriodOpen(ctx context.Context, tx pgx.Tx, inv InvoiceDetail) error {
	d, err := time.Parse(dateLayout, inv.InvoiceDate)
	if err != nil {
		return fmt.Errorf("invoice date %q: %w", inv.InvoiceDate, err)
	}
	return rowops.CheckOpenPeriod(ctx, tx, d)
}

// invoiceSupplyState classifies an invoice by R3. Retail sales are supplied at
// checkout. A dispatch invoice is judged by its own dispatch; any other order
// invoice by the supply status of the orders it covers.
func invoiceSupplyState(ctx context.Context, tx pgx.Tx, inv InvoiceDetail) (supplyState, error) {
	if inv.Channel == "retail" {
		return supplyStateSupplied, nil
	}
	rows, err := tx.Query(ctx, `SELECT d.supply_status FROM invoice_items ii
			JOIN dispatch_lines dl ON dl.id = ii.dispatch_line_id
			JOIN dispatches d ON d.id = dl.dispatch_id
			WHERE ii.invoice_id = $1
		UNION
		SELECT o.supply_status FROM invoice_orders io
			JOIN orders o ON o.id = io.order_id
			WHERE io.invoice_id = $1 AND io.active
			  AND NOT EXISTS (SELECT 1 FROM invoice_items ii
				WHERE ii.invoice_id = $1 AND ii.dispatch_line_id IS NOT NULL)`, inv.ID)
	if err != nil {
		return 0, err
	}
	statuses, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	state := supplyStateNotSupplied
	for _, st := range statuses {
		switch st {
		case "not_supplied":
		case "supplied":
			return supplyStateSupplied, nil
		default: // in_transit, partially_supplied, delivery_failed, uncertain
			state = supplyStateDoubtful
		}
	}
	return state, nil
}
