package rowops

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// CheckOpenPeriod rejects posting on date when a matching accounting_periods
// row is locked (PERIOD_LOCKED) or its financial year is closed
// (FINANCIAL_YEAR_CLOSED). If no period row covers date yet, posting is allowed.
func CheckOpenPeriod(ctx context.Context, tx pgx.Tx, date time.Time) error {
	var periodName string
	err := tx.QueryRow(ctx, `SELECT name FROM accounting_periods
		WHERE start_date <= $1 AND end_date >= $1 AND status = 'locked'
		LIMIT 1`, date).Scan(&periodName)
	if err == nil {
		return apperr.Conflict("PERIOD_LOCKED",
			fmt.Sprintf("Accounting period %s is locked, so nothing can be posted into it.", periodName))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}

	var fyName string
	err = tx.QueryRow(ctx, `SELECT name FROM financial_years
		WHERE start_date <= $1 AND end_date >= $1 AND status = 'closed'
		LIMIT 1`, date).Scan(&fyName)
	if err == nil {
		return apperr.Conflict("FINANCIAL_YEAR_CLOSED",
			fmt.Sprintf("Financial year %s is closed, so nothing can be posted into it.", fyName))
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return nil
}
