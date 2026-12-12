package finance

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type LockPeriodInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

type ReopenPeriodInput struct {
	Version *int   `json:"version"`
	Reason  string `json:"reason"`
}

const periodSelect = `SELECT p.id, p.fy_id, p.name, p.period_no, p.start_date, p.end_date, p.status,
	lu.id, lu.name, p.locked_at, p.lock_reason,
	ru.id, ru.name, p.reopened_at, p.reopen_reason, p.version
	FROM accounting_periods p
	LEFT JOIN users lu ON lu.id = p.locked_by
	LEFT JOIN users ru ON ru.id = p.reopened_by`

func scanPeriod(row pgx.Row) (AccountingPeriod, error) {
	var (
		ap       AccountingPeriod
		s, e     time.Time
		lID, rID *uuid.UUID
		lNm, rNm *string
	)
	err := row.Scan(&ap.ID, &ap.FYID, &ap.Name, &ap.PeriodNo, &s, &e, &ap.Status,
		&lID, &lNm, &ap.LockedAt, &ap.LockReason,
		&rID, &rNm, &ap.ReopenedAt, &ap.ReopenReason, &ap.Version)
	if err != nil {
		return ap, err
	}
	ap.StartDate = s.Format(dateLayout)
	ap.EndDate = e.Format(dateLayout)
	if lID != nil && lNm != nil {
		ap.LockedBy = &Ref{ID: *lID, Name: *lNm}
	}
	if rID != nil && rNm != nil {
		ap.ReopenedBy = &Ref{ID: *rID, Name: *rNm}
	}
	return ap, nil
}

func loadPeriod(ctx context.Context, tx pgx.Tx, id uuid.UUID) (AccountingPeriod, error) {
	ap, err := scanPeriod(tx.QueryRow(ctx, periodSelect+` WHERE p.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ap, errPeriodNotFound()
	}
	return ap, err
}

func loadPeriodsForFY(ctx context.Context, tx pgx.Tx, fyID uuid.UUID) ([]AccountingPeriod, error) {
	rows, err := tx.Query(ctx, periodSelect+` WHERE p.fy_id = $1 ORDER BY p.period_no`, fyID)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (AccountingPeriod, error) { return scanPeriod(r) })
	if out == nil {
		out = []AccountingPeriod{}
	}
	return out, err
}

// generatePeriodsTx generates monthly periods (period_no 1..12) spanning
// [start, end] cleanly without overwriting existing periods.
func generatePeriodsTx(ctx context.Context, tx pgx.Tx, tenantID, fyID uuid.UUID, start, end time.Time) error {
	var existing int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM accounting_periods WHERE fy_id = $1`, fyID).Scan(&existing); err != nil {
		return err
	}
	if existing > 0 {
		return nil
	}
	cur := start
	for no := 1; no <= 12 && !cur.After(end); no++ {
		monthEnd := time.Date(cur.Year(), cur.Month()+1, 0, 0, 0, 0, 0, time.UTC)
		if no == 12 || monthEnd.After(end) {
			monthEnd = end
		}
		name := cur.Format("Jan 2006")
		if _, err := tx.Exec(ctx, `INSERT INTO accounting_periods (id, tenant_id, fy_id, name, period_no, start_date, end_date)
			VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`,
			uuid.Must(uuid.NewV7()), tenantID, fyID, name, no, cur, monthEnd); err != nil {
			return err
		}
		cur = monthEnd.AddDate(0, 0, 1)
	}
	return nil
}

func (s *Service) LockPeriod(ctx context.Context, id uuid.UUID, in LockPeriodInput) (AccountingPeriod, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) > 500 {
		f.Add("reason", "Use at most 500 characters.")
	}
	if err := f.Err(); err != nil {
		return AccountingPeriod{}, err
	}

	var out AccountingPeriod
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var (
			fyID, status, fyStatus string
			version                int
		)
		err := tx.QueryRow(ctx, `SELECT p.fy_id::text, p.status, fy.status, p.version
			FROM accounting_periods p
			JOIN financial_years fy ON fy.id = p.fy_id
			WHERE p.id = $1 FOR UPDATE OF p`, id).Scan(&fyID, &status, &fyStatus, &version)
		_ = fyID
		if errors.Is(err, pgx.ErrNoRows) {
			return errPeriodNotFound()
		}
		if err != nil {
			return err
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if fyStatus == "closed" {
			return apperr.Conflict("FINANCIAL_YEAR_CLOSED", "This period belongs to a closed financial year.")
		}
		if status == "locked" {
			return apperr.Conflict("INVALID_STATE", "This accounting period is already locked.")
		}
		before, err := loadPeriod(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE accounting_periods
			SET status = 'locked', locked_by = $2, locked_at = now(), lock_reason = $3, version = version + 1
			WHERE id = $1`, id, t.UserID, reason); err != nil {
			return err
		}
		out, err = loadPeriod(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "finance.period.locked", "accounting_period", id, before, out)
	})
	return out, err
}

func (s *Service) ReopenPeriod(ctx context.Context, id uuid.UUID, in ReopenPeriodInput) (AccountingPeriod, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Include the version you read.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) < 1 || len([]rune(reason)) > 500 {
		f.Add("reason", "Provide a reason for reopening (1–500 characters).")
	}
	if err := f.Err(); err != nil {
		return AccountingPeriod{}, err
	}

	var out AccountingPeriod
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var (
			status, fyStatus, fyName string
			version                  int
		)
		err := tx.QueryRow(ctx, `SELECT p.status, fy.status, fy.name, p.version
			FROM accounting_periods p
			JOIN financial_years fy ON fy.id = p.fy_id
			WHERE p.id = $1 FOR UPDATE OF p`, id).Scan(&status, &fyStatus, &fyName, &version)
		if errors.Is(err, pgx.ErrNoRows) {
			return errPeriodNotFound()
		}
		if err != nil {
			return err
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if fyStatus == "closed" || fyStatus == "closing" {
			return apperr.Conflict("FINANCIAL_YEAR_CLOSED",
				fmt.Sprintf("Financial year %s is %s; reopen the financial year first.", fyName, fyStatus))
		}
		if status != "locked" {
			return apperr.Conflict("INVALID_STATE", "Only locked periods can be reopened.")
		}
		before, err := loadPeriod(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE accounting_periods
			SET status = 'open', reopened_by = $2, reopened_at = now(), reopen_reason = $3, version = version + 1
			WHERE id = $1`, id, t.UserID, reason); err != nil {
			return err
		}
		out, err = loadPeriod(ctx, tx, id)
		if err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "finance.period.reopened", "accounting_period", id, before, out)
	})
	return out, err
}
