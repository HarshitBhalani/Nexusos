package finance

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const dateLayout = time.DateOnly

type Queue interface {
	EnqueueBulk(ctx context.Context, taskType string, payload any, taskID string) error
}

type Service struct {
	tx    *database.TxManager
	queue Queue
}

func NewService(tx *database.TxManager, queue Queue) *Service {
	return &Service{tx: tx, queue: queue}
}

func (s *Service) SetQueue(q Queue) { s.queue = q }

type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type FinancialYear struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	StartDate     string     `json:"start_date"`
	EndDate       string     `json:"end_date"`
	Status        string     `json:"status"`
	OpenPeriods   int        `json:"open_periods"`
	LockedPeriods int        `json:"locked_periods"`
	ClosedBy      *Ref       `json:"closed_by"`
	ClosedAt      *time.Time `json:"closed_at"`
	ReopenedBy    *Ref       `json:"reopened_by"`
	ReopenedAt    *time.Time `json:"reopened_at"`
	CreatedAt     time.Time  `json:"created_at"`
	Version       int        `json:"version"`
}

type AccountingPeriod struct {
	ID           uuid.UUID  `json:"id"`
	FYID         uuid.UUID  `json:"fy_id"`
	Name         string     `json:"name"`
	PeriodNo     int        `json:"period_no"`
	StartDate    string     `json:"start_date"`
	EndDate      string     `json:"end_date"`
	Status       string     `json:"status"`
	LockedBy     *Ref       `json:"locked_by"`
	LockedAt     *time.Time `json:"locked_at"`
	LockReason   string     `json:"lock_reason"`
	ReopenedBy   *Ref       `json:"reopened_by"`
	ReopenedAt   *time.Time `json:"reopened_at"`
	ReopenReason string     `json:"reopen_reason"`
	Version      int        `json:"version"`
}

type CustomerClosingBalance struct {
	CustomerID     uuid.UUID `json:"customer_id"`
	CustomerName   string    `json:"customer_name"`
	ClosingBalance string    `json:"closing_balance"`
}

type ClosingSummary struct {
	InvoiceCount          int                      `json:"invoice_count"`
	DraftInvoiceCount     int                      `json:"draft_invoice_count"`
	TaxableSales          string                   `json:"taxable_sales"`
	TaxCollected          string                   `json:"tax_collected"`
	CreditNotesTotal      string                   `json:"credit_notes_total"`
	ReceiptsTotal         string                   `json:"receipts_total"`
	RefundsTotal          string                   `json:"refunds_total"`
	InvoiceReversalsTotal string                   `json:"invoice_reversals_total"`
	PaymentReversalsTotal string                   `json:"payment_reversals_total"`
	CarryForwardCount     int                      `json:"carry_forward_count"`
	TotalReceivables      string                   `json:"total_receivables"`
	Balances              []CustomerClosingBalance `json:"balances"`
}

type FYClosing struct {
	ID                uuid.UUID       `json:"id"`
	FYID              uuid.UUID       `json:"fy_id"`
	Status            string          `json:"status"`
	StartedBy         Ref             `json:"started_by"`
	StartedAt         time.Time       `json:"started_at"`
	CompletedAt       *time.Time      `json:"completed_at"`
	Error             string          `json:"error,omitempty"`
	CarryForwardCount int             `json:"carry_forward_count"`
	TotalReceivables  string          `json:"total_receivables"`
	Summary           json.RawMessage `json:"summary"`
}

type FinancialYearDetail struct {
	FinancialYear
	Periods       []AccountingPeriod `json:"periods"`
	LatestClosing *FYClosing         `json:"latest_closing"`
}

type ClosingReport struct {
	FinancialYear FinancialYear  `json:"financial_year"`
	Closing       *FYClosing     `json:"closing"`
	Summary       ClosingSummary `json:"summary"`
	IsPreview     bool           `json:"is_preview"`
}

type CreateFYInput struct {
	Name      string  `json:"name"`
	StartDate *string `json:"start_date"`
	EndDate   *string `json:"end_date"`
	StartYear *int    `json:"start_year"`
}

type UpdateFYInput struct {
	Version *int   `json:"version"`
	Name    string `json:"name"`
}

type FYFilter struct {
	Statuses []string
}

var FYStatuses = []string{"open", "closing", "closed"}

var FYListSpec = listq.Spec{
	Sorts: map[string]string{
		"start_date": "fy.start_date",
		"name":       "fy.name",
		"status":     "fy.status",
	},
	DefaultSort: "-start_date",
	IDColumn:    "fy.id",
}

func errFYNotFound() error     { return apperr.NotFound("Financial year not found.") }
func errPeriodNotFound() error { return apperr.NotFound("Accounting period not found.") }

const fySelect = `SELECT fy.id, fy.name, fy.start_date, fy.end_date, fy.status,
	COALESCE((SELECT count(*) FROM accounting_periods ap WHERE ap.fy_id = fy.id AND ap.status = 'open'), 0)::int,
	COALESCE((SELECT count(*) FROM accounting_periods ap WHERE ap.fy_id = fy.id AND ap.status = 'locked'), 0)::int,
	cu.id, cu.name, fy.closed_at, ru.id, ru.name, fy.reopened_at, fy.created_at, fy.version
	FROM financial_years fy
	LEFT JOIN users cu ON cu.id = fy.closed_by
	LEFT JOIN users ru ON ru.id = fy.reopened_by`

func scanFY(row pgx.Row) (FinancialYear, error) {
	var (
		fy       FinancialYear
		s, e     time.Time
		cID, rID *uuid.UUID
		cNm, rNm *string
	)
	err := row.Scan(&fy.ID, &fy.Name, &s, &e, &fy.Status, &fy.OpenPeriods, &fy.LockedPeriods,
		&cID, &cNm, &fy.ClosedAt, &rID, &rNm, &fy.ReopenedAt, &fy.CreatedAt, &fy.Version)
	if err != nil {
		return fy, err
	}
	fy.StartDate = s.Format(dateLayout)
	fy.EndDate = e.Format(dateLayout)
	if cID != nil && cNm != nil {
		fy.ClosedBy = &Ref{ID: *cID, Name: *cNm}
	}
	if rID != nil && rNm != nil {
		fy.ReopenedBy = &Ref{ID: *rID, Name: *rNm}
	}
	return fy, nil
}

func loadFY(ctx context.Context, tx pgx.Tx, id uuid.UUID) (FinancialYear, error) {
	fy, err := scanFY(tx.QueryRow(ctx, fySelect+` WHERE fy.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return fy, errFYNotFound()
	}
	return fy, err
}

func loadFYDetail(ctx context.Context, tx pgx.Tx, id uuid.UUID) (FinancialYearDetail, error) {
	var out FinancialYearDetail
	fy, err := loadFY(ctx, tx, id)
	if err != nil {
		return out, err
	}
	out.FinancialYear = fy
	periods, err := loadPeriodsForFY(ctx, tx, id)
	if err != nil {
		return out, err
	}
	out.Periods = periods
	out.LatestClosing, err = loadLatestClosing(ctx, tx, id)
	return out, err
}

func (s *Service) FinancialYears(ctx context.Context, p listq.Params, f FYFilter) ([]FinancialYear, listq.Meta, error) {
	var w listq.Where
	if len(f.Statuses) > 0 {
		w.Add("fy.status = ANY(?)", f.Statuses)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("fy.name ILIKE ?", like)
	}
	out := []FinancialYear{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM financial_years fy `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, fySelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (FinancialYear, error) { return scanFY(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) FinancialYearOf(ctx context.Context, id uuid.UUID) (FinancialYearDetail, error) {
	var out FinancialYearDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = loadFYDetail(ctx, tx, id)
		return err
	})
	return out, err
}

func (s *Service) CreateFinancialYear(ctx context.Context, in CreateFYInput) (FinancialYearDetail, error) {
	f := httpx.FieldErrors{}
	name := strings.TrimSpace(in.Name)
	var start, end time.Time
	hasDates := in.StartDate != nil || in.EndDate != nil

	if hasDates {
		if in.StartDate == nil {
			f.Add("start_date", "Choose a start date.")
		} else if d, err := time.Parse(dateLayout, strings.TrimSpace(*in.StartDate)); err != nil {
			f.Add("start_date", "Use a date like 2026-04-01.")
		} else {
			start = d
		}
		if in.EndDate == nil {
			f.Add("end_date", "Choose an end date.")
		} else if d, err := time.Parse(dateLayout, strings.TrimSpace(*in.EndDate)); err != nil {
			f.Add("end_date", "Use a date like 2027-03-31.")
		} else {
			end = d
		}
		if !start.IsZero() && !end.IsZero() {
			if !end.After(start) {
				f.Add("end_date", "End date must be after start date.")
			} else if end.Sub(start) > 400*24*time.Hour {
				f.Add("end_date", "A financial year can span at most 400 days.")
			}
		}
		if name == "" {
			f.Add("name", "Give this financial year a name.")
		}
	} else if in.StartYear == nil {
		f.Add("start_year", "Provide either start_year or both start_date and end_date.")
	} else if *in.StartYear < 2000 || *in.StartYear > 2100 {
		f.Add("start_year", "Choose a year between 2000 and 2100.")
	}
	if len([]rune(name)) > 40 {
		f.Add("name", "Use at most 40 characters.")
	}
	if err := f.Err(); err != nil {
		return FinancialYearDetail{}, err
	}

	var out FinancialYearDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		if !hasDates {
			var startMonth int
			if err := tx.QueryRow(ctx, `SELECT fy_start_month FROM tenant_settings WHERE tenant_id = $1`, t.TenantID).
				Scan(&startMonth); err != nil {
				return err
			}
			fy := numbering.YearOf(time.Date(*in.StartYear, time.Month(startMonth), 1, 0, 0, 0, 0, time.UTC), startMonth)
			start, end = fy.Start, fy.End
			if name == "" {
				name = fy.Name
			}
		}

		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO financial_years (id, tenant_id, name, start_date, end_date)
			VALUES ($1, $2, $3, $4, $5)`, id, t.TenantID, name, start, end); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) {
				switch pgErr.Code {
				case "23505":
					return apperr.Conflict("DUPLICATE_NAME", fmt.Sprintf("Financial year %q already exists.", name))
				case "23P01":
					return apperr.Conflict("OVERLAPPING_PERIOD", "These dates overlap an existing financial year.")
				}
			}
			return err
		}
		if err := generatePeriodsTx(ctx, tx, t.TenantID, id, start, end); err != nil {
			return err
		}
		var err error
		out, err = loadFYDetail(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "finance.fy.created", "financial_year", id, nil, out.FinancialYear)
	})
	return out, err
}

func (s *Service) UpdateFinancialYear(ctx context.Context, id uuid.UUID, in UpdateFYInput) (FinancialYearDetail, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	name := strings.TrimSpace(in.Name)
	if len([]rune(name)) < 1 || len([]rune(name)) > 40 {
		f.Add("name", "Use 1–40 characters.")
	}
	if err := f.Err(); err != nil {
		return FinancialYearDetail{}, err
	}

	var out FinancialYearDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var status string
		var version int
		err := tx.QueryRow(ctx, `SELECT status, version FROM financial_years WHERE id = $1 FOR UPDATE`, id).
			Scan(&status, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errFYNotFound()
		}
		if err != nil {
			return err
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if status == "closed" {
			return apperr.Conflict("FINANCIAL_YEAR_CLOSED", "Closed financial years cannot be renamed.")
		}
		before, err := loadFY(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE financial_years SET name = $2, version = version + 1 WHERE id = $1`, id, name); err != nil {
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == "23505" {
				return apperr.Conflict("DUPLICATE_NAME", fmt.Sprintf("Financial year %q already exists.", name))
			}
			return err
		}
		out, err = loadFYDetail(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "finance.fy.updated", "financial_year", id, before, out.FinancialYear)
	})
	return out, err
}

func (s *Service) GeneratePeriods(ctx context.Context, fyID uuid.UUID) (FinancialYearDetail, error) {
	var out FinancialYearDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var start, end time.Time
		var status string
		err := tx.QueryRow(ctx, `SELECT start_date, end_date, status FROM financial_years WHERE id = $1 FOR UPDATE`, fyID).
			Scan(&start, &end, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errFYNotFound()
		}
		if err != nil {
			return err
		}
		if status == "closed" {
			return apperr.Conflict("FINANCIAL_YEAR_CLOSED", "Cannot add periods to a closed financial year.")
		}
		if err := generatePeriodsTx(ctx, tx, t.TenantID, fyID, start, end); err != nil {
			return err
		}
		out, err = loadFYDetail(ctx, tx, fyID)
		return err
	})
	return out, err
}

var _ = jobs.TypeFinanceFYClose
