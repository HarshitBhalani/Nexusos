// Package money parses and formats decimal amounts (A15). Amounts travel as
// JSON strings and are stored as NUMERIC; floats are never used.
package money

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/shopspring/decimal"
)

var amountPattern = regexp.MustCompile(`^-?[0-9]{1,14}(\.[0-9]{1,4})?$`)

// Spec constrains a parsed amount.
type Spec struct {
	MaxScale      int32 // digits after the decimal point (≤ 4)
	AllowNegative bool
	Max           *decimal.Decimal
}

var (
	// Price is a non-negative amount with up to 4 decimals (NUMERIC(18,4)).
	Price = Spec{MaxScale: 4}
	// Rate is a percentage 0–100 with up to 4 decimals (NUMERIC(7,4)).
	Rate = Spec{MaxScale: 4, Max: ptr(decimal.NewFromInt(100))}
)

func ptr(d decimal.Decimal) *decimal.Decimal { return &d }

// Parse validates s against spec. The message is safe to show users.
func Parse(s string, spec Spec) (decimal.Decimal, error) {
	s = strings.TrimSpace(s)
	if !amountPattern.MatchString(s) {
		return decimal.Zero, fmt.Errorf("Enter a number like 120.50 (up to %d decimals).", spec.MaxScale)
	}
	d, err := decimal.NewFromString(s)
	if err != nil {
		return decimal.Zero, fmt.Errorf("Enter a valid number.")
	}
	if !spec.AllowNegative && d.IsNegative() {
		return decimal.Zero, fmt.Errorf("The amount can't be negative.")
	}
	if -d.Exponent() > spec.MaxScale && !d.Equal(d.Truncate(spec.MaxScale)) {
		return decimal.Zero, fmt.Errorf("Use at most %d decimals.", spec.MaxScale)
	}
	if spec.Max != nil && d.GreaterThan(*spec.Max) {
		return decimal.Zero, fmt.Errorf("The value can't exceed %s.", spec.Max.String())
	}
	return d, nil
}

// Format renders an amount with at least 2 and at most 4 decimals, e.g.
// "120.00", "0.125", "3.3333".
func Format(d decimal.Decimal) string {
	s := d.StringFixed(4)
	s = strings.TrimRight(s, "0")
	if i := strings.IndexByte(s, '.'); i >= 0 && len(s)-i-1 < 2 {
		s += strings.Repeat("0", 2-(len(s)-i-1))
	}
	return s
}

// FormatDB normalises a NUMERIC text value read from Postgres.
func FormatDB(s string) string {
	d, err := decimal.NewFromString(s)
	if err != nil {
		return s
	}
	return Format(d)
}

// FormatRate renders a percentage without trailing zeros, e.g. "18", "0.25".
func FormatRate(d decimal.Decimal) string {
	return d.Truncate(4).String()
}
