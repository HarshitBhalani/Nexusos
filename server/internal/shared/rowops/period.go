package rowops

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// CheckOpenPeriod rejects posting on date when the accounting period covering
// it is locked (PERIOD_LOCKED) or its financial year is closed or being closed
// (FINANCIAL_YEAR_CLOSED / FINANCIAL_YEAR_CLOSING) (A18).
//
// The covering period and FY rows are taken FOR SHARE, so a concurrent period
// lock or FY close (which take FOR UPDATE) waits for in-flight postings to
// commit, and postings wait for a lock or close in progress. If no period row
// covers date yet, posting is allowed.
func CheckOpenPeriod(ctx context.Context, tx pgx.Tx, date time.Time) error {
	var fyName, fyStatus string
	err := tx.QueryRow(ctx, `SELECT name, status FROM financial_years
		WHERE start_date <= $1 AND end_date >= $1
		ORDER BY start_date DESC LIMIT 1 FOR SHARE`, date).Scan(&fyName, &fyStatus)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return err
	case fyStatus == "closed":
		return apperr.Conflict("FINANCIAL_YEAR_CLOSED",
			fmt.Sprintf("Financial year %s is closed, so nothing can be posted into it.", fyName))
	case fyStatus == "closing":
		return apperr.Conflict("FINANCIAL_YEAR_CLOSING",
			fmt.Sprintf("Financial year %s is being closed, so nothing can be posted into it.", fyName))
	}

	var periodName, periodStatus string
	err = tx.QueryRow(ctx, `SELECT name, status FROM accounting_periods
		WHERE start_date <= $1 AND end_date >= $1
		ORDER BY start_date DESC LIMIT 1 FOR SHARE`, date).Scan(&periodName, &periodStatus)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil
	case err != nil:
		return err
	case periodStatus == "locked":
		return apperr.Conflict("PERIOD_LOCKED",
			fmt.Sprintf("Accounting period %s is locked, so nothing can be posted into it.", periodName))
	}
	return nil
}
