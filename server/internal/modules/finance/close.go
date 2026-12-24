package finance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type CloseFYInput struct {
	Version *int `json:"version"`
}

type ReopenFYInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type CloseTask struct {
	TenantID  uuid.UUID `json:"tenant_id"`
	UserID    uuid.UUID `json:"user_id"`
	ClosingID uuid.UUID `json:"closing_id"`
	FYID      uuid.UUID `json:"fy_id"`
}

const closingSelect = `SELECT c.id, c.fy_id, c.status, u.id, u.name, c.started_at, c.completed_at,
	c.error, c.carry_forward_count, c.total_receivables::text, c.summary
	FROM fy_closings c
	JOIN users u ON u.id = c.started_by`

func scanClosing(row pgx.Row) (FYClosing, error) {
	var c FYClosing
	err := row.Scan(&c.ID, &c.FYID, &c.Status, &c.StartedBy.ID, &c.StartedBy.Name, &c.StartedAt,
		&c.CompletedAt, &c.Error, &c.CarryForwardCount, &c.TotalReceivables, &c.Summary)
	if err != nil {
		return c, err
	}
	c.TotalReceivables = money.FormatDB(c.TotalReceivables)
	if len(c.Summary) == 0 {
		c.Summary = json.RawMessage(`{}`)
	}
	return c, nil
}

func loadLatestClosing(ctx context.Context, tx pgx.Tx, fyID uuid.UUID) (*FYClosing, error) {
	c, err := scanClosing(tx.QueryRow(ctx, closingSelect+` WHERE c.fy_id = $1 ORDER BY c.started_at DESC LIMIT 1`, fyID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// computeClosingSummary computes exact source-table totals and customer
// closing AR balances as of endDate inside the tenant transaction.
func computeClosingSummary(ctx context.Context, tx pgx.Tx, startDate, endDate time.Time) (ClosingSummary, decimal.Decimal, error) {
	out := ClosingSummary{Balances: []CustomerClosingBalance{}}
	var taxable, tax, cn, rec, ref, invRev, payRev string
	if err := tx.QueryRow(ctx, `
		SELECT
			COALESCE((SELECT count(*) FROM invoices WHERE status = 'finalised' AND invoice_date BETWEEN $1 AND $2), 0)::int,
			COALESCE((SELECT count(*) FROM invoices WHERE status = 'draft' AND invoice_date BETWEEN $1 AND $2), 0)::int,
			-- Taxable sales and tax are net of credit notes issued in the year.
			(COALESCE((SELECT SUM(subtotal) FROM invoices WHERE status = 'finalised' AND invoice_date BETWEEN $1 AND $2), 0)
			 - COALESCE((SELECT SUM(subtotal) FROM credit_notes WHERE credit_date BETWEEN $1 AND $2), 0))::text,
			(COALESCE((SELECT SUM(tax_total) FROM invoices WHERE status = 'finalised' AND invoice_date BETWEEN $1 AND $2), 0)
			 - COALESCE((SELECT SUM(tax_total) FROM credit_notes WHERE credit_date BETWEEN $1 AND $2), 0))::text,
			COALESCE((SELECT SUM(grand_total) FROM credit_notes WHERE credit_date BETWEEN $1 AND $2), 0)::text,
			COALESCE((SELECT SUM(amount) FROM payments WHERE status <> 'cancelled' AND received_on BETWEEN $1 AND $2), 0)::text,
			COALESCE((SELECT SUM(amount) FROM refunds WHERE refund_date BETWEEN $1 AND $2), 0)::text,
			COALESCE((SELECT SUM(credit) FROM ledger_entries WHERE doc_type = 'invoice_reversal' AND entry_date BETWEEN $1 AND $2), 0)::text,
			COALESCE((SELECT SUM(debit) FROM ledger_entries WHERE doc_type = 'payment_reversal' AND entry_date BETWEEN $1 AND $2), 0)::text`,
		startDate, endDate).
		Scan(&out.InvoiceCount, &out.DraftInvoiceCount, &taxable, &tax, &cn, &rec, &ref, &invRev, &payRev); err != nil {
		return out, decimal.Zero, err
	}
	out.TaxableSales = money.FormatDB(taxable)
	out.TaxCollected = money.FormatDB(tax)
	out.CreditNotesTotal = money.FormatDB(cn)
	out.ReceiptsTotal = money.FormatDB(rec)
	out.RefundsTotal = money.FormatDB(ref)
	out.InvoiceReversalsTotal = money.FormatDB(invRev)
	out.PaymentReversalsTotal = money.FormatDB(payRev)

	rows, err := tx.Query(ctx, `
		SELECT c.id, c.name,
		       (c.opening_balance + COALESCE(SUM(le.debit - le.credit), 0)) AS closing_bal,
		       (c.opening_balance + COALESCE(SUM(le.debit - le.credit), 0))::text
		FROM customers c
		LEFT JOIN ledger_entries le ON le.customer_id = c.id AND le.entry_date <= $1
		GROUP BY c.id, c.name, c.opening_balance
		HAVING (c.opening_balance + COALESCE(SUM(le.debit - le.credit), 0)) <> 0
		ORDER BY c.name`, endDate)
	if err != nil {
		return out, decimal.Zero, err
	}
	totalAR := decimal.Zero
	for rows.Next() {
		var (
			id  uuid.UUID
			nm  string
			amt decimal.Decimal
			txt string
		)
		if err := rows.Scan(&id, &nm, &amt, &txt); err != nil {
			rows.Close()
			return out, decimal.Zero, err
		}
		totalAR = totalAR.Add(amt)
		out.Balances = append(out.Balances, CustomerClosingBalance{
			CustomerID:     id,
			CustomerName:   nm,
			ClosingBalance: money.FormatDB(txt),
		})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, decimal.Zero, err
	}
	out.CarryForwardCount = len(out.Balances)
	out.TotalReceivables = money.Format(totalAR)
	return out, totalAR, nil
}

// CloseFinancialYear starts closing an open financial year asynchronously (or
// returns the existing closing record idempotently when already closing/closed).
func (s *Service) CloseFinancialYear(ctx context.Context, fyID uuid.UUID, in CloseFYInput) (FYClosing, error) {
	var out FYClosing
	var task CloseTask
	var needRun bool

	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var (
			status  string
			version int
		)
		err := tx.QueryRow(ctx, `SELECT status, version FROM financial_years WHERE id = $1 FOR UPDATE`, fyID).
			Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errFYNotFound()
		}
		if err != nil {
			return err
		}

		// Idempotent: if already closing or closed, return the latest closing record.
		if status == "closing" || status == "closed" {
			existing, err := loadLatestClosing(ctx, tx, fyID)
			if err != nil {
				return err
			}
			if existing != nil {
				out = *existing
				return nil
			}
		}

		if in.Version != nil && version != *in.Version {
			return rowops.ErrVersion()
		}

		if _, err := tx.Exec(ctx, `UPDATE financial_years SET status = 'closing', version = version + 1 WHERE id = $1`, fyID); err != nil {
			return err
		}
		closingID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO fy_closings (id, tenant_id, fy_id, status, started_by)
			VALUES ($1, $2, $3, 'queued', $4)`, closingID, t.TenantID, fyID, t.UserID); err != nil {
			return err
		}
		out, err = scanClosing(tx.QueryRow(ctx, closingSelect+` WHERE c.id = $1`, closingID))
		if err != nil {
			return err
		}
		task = CloseTask{TenantID: t.TenantID, UserID: t.UserID, ClosingID: closingID, FYID: fyID}
		needRun = true
		return nil
	})
	if err != nil || !needRun {
		return out, err
	}

	if s.queue != nil {
		if err := s.queue.EnqueueBulk(ctx, jobs.TypeFinanceFYClose, task, "fy-close-"+task.ClosingID.String()); err != nil {
			_ = s.AbandonFYClose(ctx, task, fmt.Sprintf("enqueue failed: %v", err))
			return FYClosing{}, apperr.New(apperr.KindUnavailable, "SERVICE_UNAVAILABLE", "Closing job queue unavailable.")
		}
		return out, nil
	}

	// Inline execution fallback when no external worker queue is wired.
	if err := s.RunCloseTask(ctx, task); err != nil {
		return FYClosing{}, err
	}
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = scanClosing(tx.QueryRow(ctx, closingSelect+` WHERE c.id = $1`, task.ClosingID))
		return err
	})
	return out, err
}

// RunCloseTask runs inside the background worker (or inline fallback) to lock
// remaining periods, ensure next FY exists, snapshot closing balances, and close the FY.
func (s *Service) RunCloseTask(ctx context.Context, task CloseTask) error {
	ctx = tenancy.With(ctx, tenancy.Context{TenantID: task.TenantID, UserID: task.UserID})
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var cStatus string
		err := tx.QueryRow(ctx, `SELECT status FROM fy_closings WHERE id = $1 FOR UPDATE`, task.ClosingID).Scan(&cStatus)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if cStatus == "completed" {
			return nil
		}

		if _, err := tx.Exec(ctx, `UPDATE fy_closings SET status = 'running' WHERE id = $1`, task.ClosingID); err != nil {
			return err
		}

		var (
			fyName     string
			start, end time.Time
			fyStatus   string
		)
		if err := tx.QueryRow(ctx, `SELECT name, start_date, end_date, status FROM financial_years WHERE id = $1 FOR UPDATE`,
			task.FYID).Scan(&fyName, &start, &end, &fyStatus); err != nil {
			return err
		}
		if fyStatus == "closed" {
			// Already closed; mark completed cleanly.
			_, err := tx.Exec(ctx, `UPDATE fy_closings SET status = 'completed', completed_at = COALESCE(completed_at, now()) WHERE id = $1`, task.ClosingID)
			return err
		}

		// Ensure periods exist and lock any open periods inside this FY.
		if err := generatePeriodsTx(ctx, tx, t.TenantID, task.FYID, start, end); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE accounting_periods
			SET status = 'locked', locked_by = $2, locked_at = now(),
				lock_reason = CASE WHEN lock_reason = '' THEN 'Locked on financial year close' ELSE lock_reason END,
				version = version + 1
			WHERE fy_id = $1 AND status = 'open'`, task.FYID, t.UserID); err != nil {
			return err
		}

		summary, totalAR, err := computeClosingSummary(ctx, tx, start, end)
		if err != nil {
			return err
		}
		summaryJSON, err := json.Marshal(summary)
		if err != nil {
			return err
		}

		if _, err := tx.Exec(ctx, `UPDATE fy_closings
			SET status = 'completed', completed_at = now(), carry_forward_count = $2,
				total_receivables = $3, summary = $4
			WHERE id = $1`, task.ClosingID, summary.CarryForwardCount, totalAR, summaryJSON); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE financial_years
			SET status = 'closed', closed_by = $2, closed_at = now(), version = version + 1
			WHERE id = $1`, task.FYID, t.UserID); err != nil {
			return err
		}

		// Ensure the following financial year exists so new FY transactions continue seamlessly.
		nextStart := end.AddDate(0, 0, 1)
		var startMonth int
		if err := tx.QueryRow(ctx, `SELECT fy_start_month FROM tenant_settings WHERE tenant_id = $1`, t.TenantID).Scan(&startMonth); err == nil {
			nextFY := numbering.YearOf(nextStart, startMonth)
			var nextID uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO financial_years (id, tenant_id, name, start_date, end_date)
				VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING RETURNING id`,
				uuid.Must(uuid.NewV7()), t.TenantID, nextFY.Name, nextFY.Start, nextFY.End).Scan(&nextID); err == nil && nextID != uuid.Nil {
				_ = generatePeriodsTx(ctx, tx, t.TenantID, nextID, nextFY.Start, nextFY.End)
			}
		}

		outboxPayload, _ := json.Marshal(map[string]any{
			"fy_id":              task.FYID,
			"name":               fyName,
			"title":              fmt.Sprintf("%s closed", fyName),
			"body":               fmt.Sprintf("Carry-forward receivables: %s (%d customers).", summary.TotalReceivables, summary.CarryForwardCount),
			"link":               "/finance/financial-years/" + task.FYID.String(),
			"severity":           "success",
			"recipient_user_ids": []uuid.UUID{task.UserID},
		})
		if _, err := tx.Exec(ctx, `INSERT INTO outbox_events (id, tenant_id, event_type, aggregate_type, aggregate_id, payload)
			VALUES ($1, $2, 'finance.fy_closed', 'financial_year', $3, $4)`,
			uuid.Must(uuid.NewV7()), t.TenantID, task.FYID, outboxPayload); err != nil {
			return err
		}

		return rowops.Record(ctx, tx, "finance.fy.closed", "financial_year", task.FYID, nil, map[string]any{
			"name": fyName, "carry_forward_count": summary.CarryForwardCount, "total_receivables": summary.TotalReceivables,
		})
	})
}

func (s *Service) AbandonFYClose(ctx context.Context, task CloseTask, errMsg string) error {
	ctx = tenancy.With(ctx, tenancy.Context{TenantID: task.TenantID, UserID: task.UserID})
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE fy_closings SET status = 'failed', error = $2 WHERE id = $1 AND status IN ('queued', 'running')`,
			task.ClosingID, errMsg); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE financial_years SET status = 'open', version = version + 1 WHERE id = $1 AND status = 'closing'`,
			task.FYID)
		return err
	})
}

func (s *Service) ReopenFinancialYear(ctx context.Context, fyID uuid.UUID, in ReopenFYInput) (FinancialYearDetail, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) < 1 || len([]rune(reason)) > 500 {
		f.Add("reason", "Provide a reason for reopening (1–500 characters).")
	}
	if err := f.Err(); err != nil {
		return FinancialYearDetail{}, err
	}

	var out FinancialYearDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var status string
		var version int
		err := tx.QueryRow(ctx, `SELECT status, version FROM financial_years WHERE id = $1 FOR UPDATE`, fyID).Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errFYNotFound()
		}
		if err != nil {
			return err
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if status != "closed" {
			return apperr.Conflict("INVALID_STATE", "Only closed financial years can be reopened.")
		}
		before, err := loadFY(ctx, tx, fyID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE financial_years
			SET status = 'open', reopened_by = $2, reopened_at = now(), version = version + 1
			WHERE id = $1`, fyID, t.UserID); err != nil {
			return err
		}
		out, err = loadFYDetail(ctx, tx, fyID)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "finance.fy.reopened", "financial_year", fyID, before, map[string]any{
			"name": out.Name, "reason": reason,
		})
	})
	return out, err
}

func (s *Service) ClosingReportOf(ctx context.Context, fyID uuid.UUID) (ClosingReport, error) {
	var out ClosingReport
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		fy, err := loadFY(ctx, tx, fyID)
		if err != nil {
			return err
		}
		out.FinancialYear = fy
		latest, err := loadLatestClosing(ctx, tx, fyID)
		if err != nil {
			return err
		}
		out.Closing = latest
		if fy.Status == "closed" && latest != nil && latest.Status == "completed" {
			var snap ClosingSummary
			if err := json.Unmarshal(latest.Summary, &snap); err == nil {
				out.Summary = snap
				if out.Summary.Balances == nil {
					out.Summary.Balances = []CustomerClosingBalance{}
				}
				return nil
			}
		}
		start, err := time.Parse(dateLayout, fy.StartDate)
		if err != nil {
			return err
		}
		end, err := time.Parse(dateLayout, fy.EndDate)
		if err != nil {
			return err
		}
		snap, _, err := computeClosingSummary(ctx, tx, start, end)
		if err != nil {
			return err
		}
		out.Summary = snap
		out.IsPreview = true
		return nil
	})
	return out, err
}

// Register wires background FY closing jobs on the worker ServeMux.
func (s *Service) Register(mux *asynq.ServeMux, log *slog.Logger) {
	mux.HandleFunc(jobs.TypeFinanceFYClose, func(ctx context.Context, t *asynq.Task) error {
		var task CloseTask
		if err := json.Unmarshal(t.Payload(), &task); err != nil {
			return fmt.Errorf("decode payload: %w: %w", err, asynq.SkipRetry)
		}
		err := s.RunCloseTask(ctx, task)
		if err == nil {
			return nil
		}
		retried, _ := asynq.GetRetryCount(ctx)
		maxRetry, _ := asynq.GetMaxRetry(ctx)
		if maxRetry == 0 || retried >= maxRetry || errors.Is(err, asynq.SkipRetry) {
			if abandonErr := s.AbandonFYClose(ctx, task, err.Error()); abandonErr != nil {
				log.ErrorContext(ctx, "abandon fy close failed", "closing_id", task.ClosingID, "error", abandonErr)
			}
		}
		return err
	})
}
