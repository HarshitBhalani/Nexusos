package numbering

import (
	"testing"
	"time"
)

func TestYearOf(t *testing.T) {
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }
	tests := []struct {
		date        time.Time
		startMonth  int
		name, short string
		start, end  time.Time
	}{
		{day(2026, 12, 5), 4, "2026-27", "2627", day(2026, 4, 1), day(2027, 3, 31)},
		{day(2027, 3, 31), 4, "2026-27", "2627", day(2026, 4, 1), day(2027, 3, 31)},
		{day(2027, 4, 1), 4, "2027-28", "2728", day(2027, 4, 1), day(2028, 3, 31)},
		{day(2099, 6, 1), 4, "2099-00", "9900", day(2099, 4, 1), day(2100, 3, 31)},
		{day(2026, 1, 1), 1, "2026", "26", day(2026, 1, 1), day(2026, 12, 31)},
		{day(2028, 2, 29), 3, "2027-28", "2728", day(2027, 3, 1), day(2028, 2, 29)},
	}
	for _, tt := range tests {
		fy := YearOf(tt.date, tt.startMonth)
		if fy.Name != tt.name || fy.Short != tt.short || !fy.Start.Equal(tt.start) || !fy.End.Equal(tt.end) {
			t.Errorf("YearOf(%s, %d) = %+v", tt.date.Format(time.DateOnly), tt.startMonth, fy)
		}
	}
}

func TestFormat(t *testing.T) {
	if got := Format("INV", "2627", 42, 5); got != "INV2627-00042" {
		t.Fatalf("got %q", got)
	}
	if got := Format("ST", "26", 123456, 5); got != "ST26-123456" {
		t.Fatalf("got %q", got)
	}
	// GST: an invoice number has at most 16 characters.
	if got := Format(defaultPrefix[TaxInvoice], "2627", 99999, 5); len(got) > 16 {
		t.Fatalf("%q is longer than 16", got)
	}
}
