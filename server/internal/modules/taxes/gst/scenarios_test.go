package gst

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
)

// The GST scenario pack (doc 13, R8). Each case is also rendered into
// docs/compliance/gst-scenarios.md for the practitioner; the test fails when
// the committed sheet is out of date. Regenerate with:
//
//	UPDATE_GST_SHEET=1 go test ./internal/modules/taxes/gst/

func s(v string) *string { return &v }

// Supplier fixtures: registered in Maharashtra (27).
var (
	regular     = Supplier{Regime: "gst_regular", GSTIN: "27AAACN1234F1Z5", StateCode: "27"}
	composition = Supplier{Regime: "gst_composition", GSTIN: "27AAACN1234F2Z4", StateCode: "27"}
	unregSupp   = Supplier{Regime: "unregistered", StateCode: "27"}
)

type scenario struct {
	area, name string
	facts      Facts
	rows       string // e.g. "T1+T3+S1"
	pos        string
	split      string // CGST+SGST | IGST | none
	docKind    string
	errCode    string // expected error code instead of a decision
	errField   string // for VALIDATION_FAILED: the missing fact
}

func goods(sup Supplier, recipient string) Facts {
	return Facts{SupplyKind: "goods", Supplier: sup, RecipientRegistration: recipient}
}

func with(f Facts, mod func(*Facts)) Facts { mod(&f); return f }

var scenarios = []scenario{
	// Registered recipient.
	{area: "Registered recipient", name: "delivery within the state",
		facts: with(goods(regular, "registered"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("27") }),
		rows:  "T3+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Registered recipient", name: "delivery to another state",
		facts: with(goods(regular, "registered"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("29") }),
		rows:  "T3+S1", pos: "29", split: "IGST", docKind: "tax_invoice"},
	{area: "Registered recipient", name: "over the counter",
		facts: with(goods(regular, "registered"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		rows:  "T4+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Registered recipient", name: "out-of-state buyer collects at the counter (location of goods governs)",
		facts: with(goods(regular, "registered"), func(f *Facts) {
			f.RecipientGSTIN = "29AABCT1332L1ZU"
			f.GoodsLocationState = s("27")
			f.BillingAddressState = s("29")
		}),
		rows: "T4+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Registered recipient", name: "composition-registered recipient is treated as registered",
		facts: with(goods(regular, "composition"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("24") }),
		rows:  "T3+S1", pos: "24", split: "IGST", docKind: "tax_invoice"},
	{area: "Registered recipient", name: "delivery without a termination state",
		facts:   with(goods(regular, "registered"), func(f *Facts) { f.SupplierMovesGoods = true }),
		errCode: "VALIDATION_FAILED", errField: "movement_termination_state"},
	{area: "Registered recipient", name: "over the counter without the goods location",
		facts:   goods(regular, "registered"),
		errCode: "VALIDATION_FAILED", errField: "goods_location_state"},

	// Unregistered recipient (s.10(1)(ca)).
	{area: "Unregistered recipient", name: "address in the state",
		facts: with(goods(regular, "unregistered"), func(f *Facts) { f.BillingAddressState = s("27") }),
		rows:  "T5+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Unregistered recipient", name: "address in another state",
		facts: with(goods(regular, "unregistered"), func(f *Facts) { f.BillingAddressState = s("29") }),
		rows:  "T5+S1", pos: "29", split: "IGST", docKind: "tax_invoice"},
	{area: "Unregistered recipient", name: "billing ≠ delivery address: delivery address governs",
		facts: with(goods(regular, "unregistered"), func(f *Facts) {
			f.BillingAddressState = s("27")
			f.DeliveryAddressState = s("29")
			f.SupplierMovesGoods = true
			f.MovementTerminationState = s("29")
		}),
		rows: "T5+S1", pos: "29", split: "IGST", docKind: "tax_invoice"},
	{area: "Unregistered recipient", name: "no address recorded: supplier's location",
		facts: with(goods(regular, "unregistered"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("29") }),
		rows:  "T5+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Unregistered recipient", name: "over the counter, no address",
		facts: with(goods(regular, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		rows:  "T5+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Unregistered recipient", name: "over the counter, out-of-state address recorded ((ca) overrides (c))",
		facts: with(goods(regular, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27"); f.BillingAddressState = s("29") }),
		rows:  "T5+S1", pos: "29", split: "IGST", docKind: "tax_invoice"},

	// Bill-to-ship-to.
	{area: "Bill-to-ship-to", name: "registered, third party in the supplier's state, goods shipped out of state",
		facts: with(goods(regular, "registered"), func(f *Facts) {
			f.ThirdPartyDirection = true
			f.ThirdPartyStateCode = s("27")
			f.SupplierMovesGoods = true
			f.MovementTerminationState = s("29")
		}),
		rows: "T2+S1", pos: "27", split: "CGST+SGST", docKind: "tax_invoice"},
	{area: "Bill-to-ship-to", name: "registered, third party in another state",
		facts: with(goods(regular, "registered"), func(f *Facts) {
			f.ThirdPartyDirection = true
			f.ThirdPartyStateCode = s("29")
			f.SupplierMovesGoods = true
			f.MovementTerminationState = s("27")
		}),
		rows: "T2+S1", pos: "29", split: "IGST", docKind: "tax_invoice"},
	{area: "Bill-to-ship-to", name: "unregistered recipient with third-party direction",
		facts: with(goods(regular, "unregistered"), func(f *Facts) {
			f.ThirdPartyDirection = true
			f.ThirdPartyStateCode = s("27")
			f.BillingAddressState = s("27")
		}),
		errCode: CodeUnresolved},
	{area: "Bill-to-ship-to", name: "third party's state missing",
		facts:   with(goods(regular, "registered"), func(f *Facts) { f.ThirdPartyDirection = true }),
		errCode: "VALIDATION_FAILED", errField: "third_party_state_code"},

	// SEZ.
	{area: "SEZ", name: "SEZ unit in the same state: always IGST",
		facts: with(goods(regular, "sez"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("27") }),
		rows:  "T1+T3+S1", pos: "27", split: "IGST", docKind: "tax_invoice"},
	{area: "SEZ", name: "SEZ unit collects at the counter",
		facts: with(goods(regular, "sez"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		rows:  "T1+T4+S1", pos: "27", split: "IGST", docKind: "tax_invoice"},
	{area: "SEZ", name: "composition supplier to an SEZ unit",
		facts:   with(goods(composition, "sez"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		errCode: CodeBlocked},

	// Composition supplier.
	{area: "Composition dealer", name: "intra-state sale: Bill of Supply, no tax",
		facts: with(goods(composition, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		rows:  "T5+S2", pos: "27", split: "none", docKind: "bill_of_supply"},
	{area: "Composition dealer", name: "inter-state delivery: blocked",
		facts:   with(goods(composition, "registered"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("29") }),
		errCode: CodeBlocked},
	{area: "Composition dealer", name: "fact correction to an out-of-state address re-runs and is blocked",
		facts:   with(goods(composition, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27"); f.DeliveryAddressState = s("29") }),
		errCode: CodeBlocked},

	// Unregistered supplier.
	{area: "Unregistered supplier", name: "local sale: no GST",
		facts: with(goods(unregSupp, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27") }),
		rows:  "T5+S3", pos: "27", split: "none", docKind: "bill_of_supply"},
	{area: "Unregistered supplier", name: "inter-state sale: blocked (registration required)",
		facts:   with(goods(unregSupp, "registered"), func(f *Facts) { f.SupplierMovesGoods = true; f.MovementTerminationState = s("29") }),
		errCode: CodeBlocked},

	// Scope.
	{area: "Scope", name: "services are out of V1",
		facts:   Facts{SupplyKind: "services", Supplier: regular, RecipientRegistration: "registered"},
		errCode: CodeUnresolved},
}

func code(err error) (string, map[string]any) {
	var ae *apperr.Error
	if errors.As(err, &ae) {
		return ae.Code, ae.Details
	}
	return "", nil
}

func splitOf(d Decision) string {
	switch {
	case !d.ChargeTax:
		return "none"
	case d.InterState:
		return "IGST"
	default:
		return "CGST+SGST"
	}
}

func TestScenarioPack(t *testing.T) {
	rs := Version2017()
	for _, sc := range scenarios {
		t.Run(sc.area+"/"+sc.name, func(t *testing.T) {
			d, err := Decide(rs, sc.facts)
			if sc.errCode != "" {
				c, details := code(err)
				if c != sc.errCode {
					t.Fatalf("got %v (%s), want error %s", err, d.Summary(), sc.errCode)
				}
				if sc.errField != "" {
					fields, _ := details["fields"].(map[string]any)
					if fields[sc.errField] == nil {
						t.Fatalf("missing field %s in %v", sc.errField, details)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v %v", err, func() any { _, d := code(err); return d }())
			}
			if got := strings.Join(d.Rows, "+"); got != sc.rows || d.PlaceOfSupply != sc.pos || splitOf(d) != sc.split || d.DocKind != sc.docKind {
				t.Fatalf("got %s, want %s → PoS %s (%s, %s)", d.Summary(), sc.rows, sc.pos, sc.split, sc.docKind)
			}
			if d.RuleVersion != "in-gst/2017-07" || d.ValidationStatus != StatusProvisional || d.SupplierState != "27" {
				t.Fatalf("decision metadata: %+v", d)
			}
		})
	}
}

func dec(v string) decimal.Decimal { return decimal.RequireFromString(v) }

func TestComputeAmountsAndRounding(t *testing.T) {
	rs := Version2017()
	intra := with(goods(regular, "unregistered"), func(f *Facts) { f.BillingAddressState = s("27") })
	inter := with(goods(regular, "unregistered"), func(f *Facts) { f.BillingAddressState = s("29") })

	cases := []struct {
		name  string
		facts Facts
		line  Line
		want  map[string]string // component kind → amount
		total string
	}{
		{"intra 18% splits 9+9", intra, Line{TaxableValue: dec("1000"), Rate: dec("18")}, map[string]string{"cgst": "90", "sgst": "90"}, "180"},
		{"inter 18% is IGST", inter, Line{TaxableValue: dec("1000"), Rate: dec("18")}, map[string]string{"igst": "180"}, "180"},
		{"each half rounded per line", intra, Line{TaxableValue: dec("99.99"), Rate: dec("18")}, map[string]string{"cgst": "9", "sgst": "9"}, "18"},
		{"half-up, not banker's", inter, Line{TaxableValue: dec("0.50"), Rate: dec("5")}, map[string]string{"igst": "0.03"}, "0.03"},
		{"intra half-up on each half", intra, Line{TaxableValue: dec("0.50"), Rate: dec("10")}, map[string]string{"cgst": "0.03", "sgst": "0.03"}, "0.06"},
		{"cess on top", inter, Line{TaxableValue: dec("1000"), Rate: dec("28"), CessRate: dec("12")}, map[string]string{"igst": "280", "cess": "120"}, "400"},
		{"zero-rated line has zero components", intra, Line{TaxableValue: dec("500"), Rate: dec("0")}, map[string]string{"cgst": "0", "sgst": "0"}, "0"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res, err := Compute(rs, c.facts, []Line{c.line})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]string{}
			for _, comp := range res.Lines[0].Components {
				got[comp.Kind] = comp.Amount.String()
			}
			if fmt.Sprint(got) != fmt.Sprint(c.want) || res.TotalTax.String() != c.total {
				t.Fatalf("got %v total %s, want %v total %s", got, res.TotalTax, c.want, c.total)
			}
		})
	}

	t.Run("bill of supply has no components", func(t *testing.T) {
		f := with(goods(composition, "unregistered"), func(f *Facts) { f.GoodsLocationState = s("27") })
		res, err := Compute(rs, f, []Line{{TaxableValue: dec("1000"), Rate: dec("18")}})
		if err != nil || len(res.Lines[0].Components) != 0 || !res.TotalTax.IsZero() || res.Decision.Declaration == "" {
			t.Fatalf("%+v %v", res, err)
		}
	})
	t.Run("multi-line totals add rounded line taxes", func(t *testing.T) {
		res, err := Compute(rs, intra, []Line{
			{Key: "a", TaxableValue: dec("99.99"), Rate: dec("18")},
			{Key: "b", TaxableValue: dec("0.50"), Rate: dec("10")},
		})
		if err != nil || res.TotalTax.String() != "18.06" || res.Lines[1].Key != "b" {
			t.Fatalf("%+v %v", res, err)
		}
	})
	t.Run("negative values and bad rates are rejected", func(t *testing.T) {
		_, err := Compute(rs, intra, []Line{{TaxableValue: dec("-1"), Rate: dec("18")}, {TaxableValue: dec("1"), Rate: dec("101")}})
		if c, _ := code(err); c != "VALIDATION_FAILED" {
			t.Fatalf("got %v", err)
		}
	})
	t.Run("cess above 100% is allowed up to 400%", func(t *testing.T) {
		res, err := Compute(rs, inter, []Line{{TaxableValue: dec("100"), Rate: dec("28"), CessRate: dec("290")}})
		if err != nil || res.TotalTax.String() != "318" {
			t.Fatalf("%+v %v", res, err)
		}
		_, err = Compute(rs, inter, []Line{{TaxableValue: dec("100"), Rate: dec("28"), CessRate: dec("401")}})
		if c, _ := code(err); c != "VALIDATION_FAILED" {
			t.Fatalf("got %v", err)
		}
	})
}

// The table is data: changing a row's status or adding an overlapping row
// changes behaviour without code changes, and the engine never guesses.
func TestDecisionTableIsData(t *testing.T) {
	f := with(goods(regular, "unregistered"), func(f *Facts) { f.BillingAddressState = s("27") })

	t.Run("an unresolved row blocks", func(t *testing.T) {
		rs := Version2017()
		for i := range rs.Rows {
			if rs.Rows[i].Key == "T5" {
				rs.Rows[i].ValidationStatus = StatusUnresolved
			}
		}
		if c, d := code(mustErr(t, rs, f)); c != CodeUnresolved || d["row"] != "T5" {
			t.Fatalf("got %s %v", c, d)
		}
	})
	t.Run("two matching rows are ambiguous, not first-wins", func(t *testing.T) {
		rs := Version2017()
		dup := rs.Rows[4]
		dup.Key = "T5b"
		rs.Rows = append(rs.Rows, dup)
		if c, _ := code(mustErr(t, rs, f)); c != CodeUnresolved {
			t.Fatalf("got %s", c)
		}
	})
	t.Run("a missing row is unresolved", func(t *testing.T) {
		rs := Version2017()
		rs.Rows = rs.Rows[:4] // drop T5, T6 and supplier rows
		if c, _ := code(mustErr(t, rs, f)); c != CodeUnresolved {
			t.Fatalf("got %s", c)
		}
	})
	t.Run("signed-off rows report signed_off", func(t *testing.T) {
		rs := Version2017()
		rs.ValidationStatus = StatusSignedOff
		for i := range rs.Rows {
			rs.Rows[i].ValidationStatus = StatusSignedOff
		}
		d, err := Decide(rs, f)
		if err != nil || d.ValidationStatus != StatusSignedOff || !rs.Released() {
			t.Fatalf("%+v %v", d, err)
		}
		if Version2017().Released() {
			t.Fatal("the provisional rule set must not count as released")
		}
	})
}

func mustErr(t *testing.T, rs RuleSet, f Facts) error {
	t.Helper()
	d, err := Decide(rs, f)
	if err == nil {
		t.Fatalf("expected an error, got %s", d.Summary())
	}
	return err
}

// ───────────────────────────── Practitioner sheet ─────────────────────────────

func renderSheet() string {
	var b strings.Builder
	b.WriteString("# GST scenario pack — rule set in-gst/2017-07\n\n")
	b.WriteString("_Generated from `server/internal/modules/taxes/gst/scenarios_test.go`. Do not edit by hand;\n")
	b.WriteString("run `UPDATE_GST_SHEET=1 go test ./internal/modules/taxes/gst/` after changing a case._\n\n")
	b.WriteString("Status: **provisional — not signed off** (R8). Supplier fixture: registered in state 27 (Maharashtra).\n")
	b.WriteString("Rows refer to [gst-decision-table.md](gst-decision-table.md).\n\n")
	b.WriteString("| # | Area | Case | Facts | Expected rows | Place of supply | Tax | Document |\n")
	b.WriteString("|---|---|---|---|---|---|---|---|\n")
	for i, sc := range scenarios {
		outcome := []string{sc.rows, sc.pos, sc.split, sc.docKind}
		if sc.errCode != "" {
			reason := sc.errCode
			if sc.errField != "" {
				reason += " (missing " + sc.errField + ")"
			}
			outcome = []string{"—", "—", reason, "—"}
		}
		fmt.Fprintf(&b, "| %d | %s | %s | %s | %s | %s | %s | %s |\n", i+1, sc.area, sc.name, describe(sc.facts),
			outcome[0], outcome[1], outcome[2], outcome[3])
	}
	b.WriteString("\nRounding (A9): each component is computed per line and rounded half-up to 2 decimals;\n")
	b.WriteString("CGST and SGST are each rounded separately. See `TestComputeAmountsAndRounding` for the amounts checked.\n")
	return b.String()
}

func describe(f Facts) string {
	parts := []string{"supplier " + f.Supplier.Regime, "recipient " + f.RecipientRegistration}
	if f.SupplyKind != "goods" {
		parts = append(parts, f.SupplyKind)
	}
	if f.ThirdPartyDirection {
		parts = append(parts, "bill-to-ship-to, third party in "+deref(f.ThirdPartyStateCode))
	}
	if f.SupplierMovesGoods {
		parts = append(parts, "supplier moves goods to "+deref(f.MovementTerminationState))
	} else {
		parts = append(parts, "no movement")
	}
	if f.GoodsLocationState != nil {
		parts = append(parts, "goods at "+*f.GoodsLocationState)
	}
	if f.BillingAddressState != nil {
		parts = append(parts, "billing "+*f.BillingAddressState)
	}
	if f.DeliveryAddressState != nil {
		parts = append(parts, "delivery "+*f.DeliveryAddressState)
	}
	return strings.Join(parts, "; ")
}

func deref(p *string) string {
	if p == nil {
		return "(not given)"
	}
	return *p
}

func TestPractitionerSheetIsCurrent(t *testing.T) {
	path := filepath.Join("..", "..", "..", "..", "..", "docs", "compliance", "gst-scenarios.md")
	want := renderSheet()
	if os.Getenv("UPDATE_GST_SHEET") == "1" {
		if err := os.WriteFile(path, []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v (run with UPDATE_GST_SHEET=1)", path, err)
	}
	if strings.ReplaceAll(string(got), "\r\n", "\n") != want {
		t.Fatalf("%s is out of date; run UPDATE_GST_SHEET=1 go test ./internal/modules/taxes/gst/", path)
	}
}
