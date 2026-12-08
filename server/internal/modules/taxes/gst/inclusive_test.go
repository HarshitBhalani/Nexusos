package gst

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestInclusiveTaxable(t *testing.T) {
	d := func(s string) decimal.Decimal { return decimal.RequireFromString(s) }
	intra := Decision{ChargeTax: true}
	inter := Decision{ChargeTax: true, InterState: true}
	tests := []struct {
		name     string
		dec      Decision
		gross    string
		rate     string
		cess     string
		taxable  string
		exactSum bool
	}{
		{"18% intra, round shelf price", intra, "118.00", "18", "0", "100.00", true},
		{"18% intra, ₹100", intra, "100.00", "18", "0", "84.74", true},
		{"5% inter, ₹99", inter, "99.00", "5", "0", "94.29", true},
		{"28% + 12% cess", intra, "1000.00", "28", "12", "714.29", true},
		{"no tax (bill of supply)", Decision{}, "250.00", "18", "0", "250.00", true},
		{"zero rate", intra, "40.00", "0", "0", "40.00", true},
	}
	for _, tt := range tests {
		got := InclusiveTaxable(tt.dec, d(tt.gross), d(tt.rate), d(tt.cess))
		if !got.Equal(d(tt.taxable)) {
			t.Errorf("%s: taxable %s, want %s", tt.name, got, tt.taxable)
		}
		lr := LineTax(tt.dec, Line{TaxableValue: got, Rate: d(tt.rate), CessRate: d(tt.cess)})
		if tt.exactSum && !got.Add(lr.TotalTax).Equal(d(tt.gross)) {
			t.Errorf("%s: %s + %s != %s", tt.name, got, lr.TotalTax, tt.gross)
		}
	}
}

// Every shelf price from ₹1 to ₹200 (in paise steps of 7) splits within a paisa.
func TestInclusiveTaxableNeverOffByMoreThanAPaisa(t *testing.T) {
	cent := decimal.New(1, -2)
	for _, dec := range []Decision{{ChargeTax: true}, {ChargeTax: true, InterState: true}} {
		for _, rate := range []string{"5", "12", "18", "28"} {
			r := decimal.RequireFromString(rate)
			for p := int64(100); p <= 20000; p += 7 {
				gross := decimal.New(p, -2)
				taxable := InclusiveTaxable(dec, gross, r, decimal.Zero)
				lr := LineTax(dec, Line{TaxableValue: taxable, Rate: r})
				if gap := taxable.Add(lr.TotalTax).Sub(gross).Abs(); gap.GreaterThan(cent) {
					t.Fatalf("%s at %s%% (inter=%v): off by %s", gross, rate, dec.InterState, gap)
				}
			}
		}
	}
}
