package money

import (
	"testing"

	"github.com/shopspring/decimal"
)

func TestParse(t *testing.T) {
	ok := map[string]string{"0": "0", "120.5": "120.5", "99999999999999.9999": "99999999999999.9999", " 7.10 ": "7.1", "1.2300": "1.23"}
	for in, want := range ok {
		d, err := Parse(in, Price)
		if err != nil || !d.Equal(decimal.RequireFromString(want)) {
			t.Errorf("Parse(%q) = %v, %v; want %s", in, d, err, want)
		}
	}
	for _, in := range []string{"", "-1", "1.23456", "1e3", "0x10", "1,000", "NaN", "123456789012345", "."} {
		if _, err := Parse(in, Price); err == nil {
			t.Errorf("Parse(%q) accepted", in)
		}
	}
	if _, err := Parse("100.0001", Rate); err == nil {
		t.Error("rate above 100 accepted")
	}
	if _, err := Parse("-5", Spec{MaxScale: 2, AllowNegative: true}); err != nil {
		t.Errorf("negative rejected: %v", err)
	}
}

func TestFormat(t *testing.T) {
	cases := map[string]string{"0": "0.00", "120.5": "120.50", "0.125": "0.125", "3.33335": "3.3334", "100": "100.00", "-2.5": "-2.50"}
	for in, want := range cases {
		if got := Format(decimal.RequireFromString(in)); got != want {
			t.Errorf("Format(%s) = %s, want %s", in, got, want)
		}
	}
	if got := FormatDB("18.0000"); got != "18.00" {
		t.Errorf("FormatDB = %s", got)
	}
	if got := FormatRate(decimal.RequireFromString("18.0000")); got != "18" {
		t.Errorf("FormatRate = %s", got)
	}
}
