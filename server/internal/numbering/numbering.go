// Package numbering allocates document numbers (A4, R2): one series per
// (business entity, document kind, financial year), consecutive with no gaps.
//
// Next must run inside the transaction that creates or finalises the
// document. It increments the series row with UPDATE … RETURNING, which holds
// the row lock until commit: concurrent allocations wait for each other, and
// a transaction that rolls back also rolls back its number, so no gap is left.
package numbering

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// Document kinds (number_series.doc_kind).
const (
	TaxInvoice     = "tax_invoice"
	BillOfSupply   = "bill_of_supply"
	CreditNote     = "credit_note"
	PaymentReceipt = "payment_receipt"
	Order          = "order"
	Quotation      = "quotation"
	StockDocument  = "stock_document"
	Dispatch       = "dispatch"
	DeliveryRun    = "delivery_run"
)

// defaultPrefix keeps numbers short: GST invoice numbers may have at most 16
// characters, and "INV2627-00001" has 13.
var defaultPrefix = map[string]string{
	TaxInvoice:     "INV",
	BillOfSupply:   "BOS",
	CreditNote:     "CN",
	PaymentReceipt: "RCT",
	Order:          "ORD",
	Quotation:      "QT",
	StockDocument:  "ST",
	Dispatch:       "DSP",
	DeliveryRun:    "RUN",
}

// FinancialYear is the year a date falls in, given the month the year starts.
type FinancialYear struct {
	Name  string // "2026-27", or "2026" when the year starts in January
	Short string // "2627" or "26", used inside numbers
	Start time.Time
	End   time.Time // inclusive
}

// YearOf returns the financial year containing date for a year starting in
// startMonth (1–12; India uses 4).
func YearOf(date time.Time, startMonth int) FinancialYear {
	y := date.Year()
	if int(date.Month()) < startMonth {
		y--
	}
	start := time.Date(y, time.Month(startMonth), 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(1, 0, -1)
	if startMonth == 1 {
		return FinancialYear{Name: fmt.Sprintf("%d", y), Short: fmt.Sprintf("%02d", y%100), Start: start, End: end}
	}
	return FinancialYear{
		Name:  fmt.Sprintf("%d-%02d", y, (y+1)%100),
		Short: fmt.Sprintf("%02d%02d", y%100, (y+1)%100),
		Start: start, End: end,
	}
}

// Format renders a number, e.g. "ST2627-00042".
func Format(prefix, fyShort string, value int64, padding int) string {
	return fmt.Sprintf("%s%s-%0*d", prefix, fyShort, padding, value)
}

// ErrYearClosed is returned when the date falls in a closed financial year.
func ErrYearClosed(name string) error {
	return apperr.Conflict("FINANCIAL_YEAR_CLOSED",
		fmt.Sprintf("Financial year %s is closed, so nothing can be numbered in it.", name))
}

// Next allocates the next number of kind for entityID, in the financial year
// containing date (a business date). The year and the series are created on
// first use. tx must be scoped to tenantID.
func Next(ctx context.Context, tx pgx.Tx, tenantID, entityID uuid.UUID, kind string, date time.Time) (string, error) {
	prefix, ok := defaultPrefix[kind]
	if !ok {
		return "", fmt.Errorf("numbering: unknown document kind %q", kind)
	}
	fyID, fy, err := yearFor(ctx, tx, tenantID, date)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO number_series (id, tenant_id, business_entity_id, doc_kind, fy_id, prefix)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (tenant_id, business_entity_id, doc_kind, fy_id) DO NOTHING`,
		uuid.Must(uuid.NewV7()), tenantID, entityID, kind, fyID, prefix); err != nil {
		return "", fmt.Errorf("numbering: create series: %w", err)
	}
	var (
		value   int64
		padding int
	)
	err = tx.QueryRow(ctx, `UPDATE number_series SET next_value = next_value + 1
		WHERE tenant_id = $1 AND business_entity_id = $2 AND doc_kind = $3 AND fy_id = $4
		RETURNING next_value - 1, prefix, padding`, tenantID, entityID, kind, fyID).Scan(&value, &prefix, &padding)
	if err != nil {
		return "", fmt.Errorf("numbering: allocate: %w", err)
	}
	return Format(prefix, fy.Short, value, padding), nil
}

func yearFor(ctx context.Context, tx pgx.Tx, tenantID uuid.UUID, date time.Time) (uuid.UUID, FinancialYear, error) {
	var startMonth int
	if err := tx.QueryRow(ctx, `SELECT fy_start_month FROM tenant_settings WHERE tenant_id = $1`, tenantID).
		Scan(&startMonth); err != nil {
		return uuid.Nil, FinancialYear{}, fmt.Errorf("numbering: settings: %w", err)
	}
	fy := YearOf(date, startMonth)
	for attempt := 0; attempt < 2; attempt++ {
		var (
			id     uuid.UUID
			name   string
			status string
		)
		err := tx.QueryRow(ctx, `SELECT id, name, status FROM financial_years
			WHERE tenant_id = $1 AND start_date <= $2 AND end_date >= $2`, tenantID, date).Scan(&id, &name, &status)
		switch {
		case err == nil:
			if status == "closed" {
				return uuid.Nil, fy, ErrYearClosed(name)
			}
			return id, fy, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return uuid.Nil, fy, fmt.Errorf("numbering: financial year: %w", err)
		}
		// ON CONFLICT DO NOTHING (no target) also covers the no-overlap
		// exclusion constraint, so a concurrent creator wins quietly.
		if _, err := tx.Exec(ctx, `INSERT INTO financial_years (id, tenant_id, name, start_date, end_date)
			VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`,
			uuid.Must(uuid.NewV7()), tenantID, fy.Name, fy.Start, fy.End); err != nil {
			return uuid.Nil, fy, fmt.Errorf("numbering: create financial year: %w", err)
		}
	}
	return uuid.Nil, fy, fmt.Errorf("numbering: no financial year for %s", date.Format(time.DateOnly))
}
