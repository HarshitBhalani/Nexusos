package billing

import (
	"testing"

	"github.com/shopspring/decimal"
)

// Returning a line in parts credits exactly the line's amount in total.
func TestShareAddsUpToTheLine(t *testing.T) {
	d := decimal.RequireFromString
	for _, tc := range []struct{ amount, qty string }{{"100.00", "3"}, {"16.20", "7"}, {"0.05", "3"}, {"1234.57", "1.5"}} {
		amount, qty := d(tc.amount), d(tc.qty)
		step := qty.Div(d("3")).Round(4)
		credited, returned := decimal.Zero, decimal.Zero
		for returned.LessThan(qty) {
			r := decimal.Min(step, qty.Sub(returned))
			after := returned.Add(r)
			credited = credited.Add(share(amount, credited, r, qty, after))
			returned = after
		}
		if !credited.Equal(amount) {
			t.Errorf("%s over %s: credited %s", tc.amount, tc.qty, credited)
		}
	}
}
