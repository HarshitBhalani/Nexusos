package billing

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestRoundOff(t *testing.T) {
	d := decimal.RequireFromString
	step := func(s string) *decimal.Decimal { v := d(s); return &v }
	tests := []struct {
		total string
		step  *decimal.Decimal
		want  string
	}{
		{"267.50", step("1.00"), "0.5"}, // halves round up (A9)
		{"267.49", step("1.00"), "-0.49"},
		{"151.64", step("0.50"), "-0.14"},
		{"151.75", step("0.50"), "0.25"},
		{"10.12", step("0.05"), "-0.02"},
		{"10.13", step("0.05"), "0.02"},
		{"99.99", nil, "0"},
		{"0", step("1.00"), "0"},
	}
	for _, tt := range tests {
		if got := roundOff(d(tt.total), tt.step); !got.Equal(d(tt.want)) {
			t.Errorf("roundOff(%s) = %s, want %s", tt.total, got, tt.want)
		}
	}
}

func TestPaymentStatus(t *testing.T) {
	d := decimal.RequireFromString
	for _, tt := range []struct{ total, paid, want string }{
		{"100", "0", "unpaid"}, {"100", "40", "partial"}, {"100", "100", "paid"}, {"0", "0", "paid"},
	} {
		if got := paymentStatus(d(tt.total), d(tt.paid)); got != tt.want {
			t.Errorf("paymentStatus(%s, %s) = %s, want %s", tt.total, tt.paid, got, tt.want)
		}
	}
}
