package gst

import (
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

// Supplier is the GST registration that legally makes the supply (R6): the
// business entity mapped to the selling branch, never the branch address.
type Supplier struct {
	Regime    string `json:"regime"` // gst_regular | gst_composition | unregistered
	GSTIN     string `json:"gstin,omitempty"`
	StateCode string `json:"state_code"` // registration state; for unregistered, the supplier's location
}

// Facts are the inputs captured on every sale (the tax_context snapshot, R6).
// The engine never accepts a place of supply or tax amount directly.
type Facts struct {
	SupplyKind string   `json:"supply_kind"` // goods (services are out of V1)
	Supplier   Supplier `json:"supplier"`
	// Recipient GST status: registered | unregistered | composition | sez.
	// Composition recipients are registered for place-of-supply purposes.
	RecipientRegistration string `json:"recipient_registration"`
	RecipientGSTIN        string `json:"recipient_gstin,omitempty"`
	// Bill-to-ship-to: goods delivered to another person on the direction of
	// a third person; ThirdPartyStateCode is that third person's principal
	// place of business.
	ThirdPartyDirection bool    `json:"third_party_direction"`
	ThirdPartyStateCode *string `json:"third_party_state_code,omitempty"`
	// Whether the supplier (or a carrier on its behalf) moves the goods, and
	// where that movement terminates.
	SupplierMovesGoods       bool    `json:"supplier_moves_goods"`
	MovementTerminationState *string `json:"movement_termination_state,omitempty"`
	// Location of the goods when delivered to the recipient (no movement).
	GoodsLocationState *string `json:"goods_location_state,omitempty"`
	// Addresses recorded on the invoice.
	BillingAddressState  *string `json:"billing_address_state,omitempty"`
	DeliveryAddressState *string `json:"delivery_address_state,omitempty"`
}

// recipientClass maps the registration to the decision-table vocabulary.
func (f Facts) recipientClass() string {
	switch f.RecipientRegistration {
	case "sez":
		return "sez"
	case "registered", "composition":
		return "registered"
	default:
		return "unregistered"
	}
}

// conditionValue returns the fact named by a row condition key.
func (f Facts) conditionValue(key string, recipient string) (any, bool) {
	switch key {
	case "recipient":
		return recipient, true
	case "third_party_direction":
		return f.ThirdPartyDirection, true
	case "supplier_moves_goods":
		return f.SupplierMovesGoods, true
	case "supplier_regime":
		return f.Supplier.Regime, true
	}
	return nil, false
}

// Line is one taxable line. Rates are percentages for the supply date (R7).
type Line struct {
	Key          string          `json:"key"`
	TaxableValue decimal.Decimal `json:"taxable_value"`
	Rate         decimal.Decimal `json:"rate"`      // total GST rate, e.g. 18
	CessRate     decimal.Decimal `json:"cess_rate"` // e.g. 0
}

// Component is one tax on a line.
type Component struct {
	Kind   string          `json:"kind"` // cgst | sgst | igst | cess
	Rate   decimal.Decimal `json:"rate"`
	Amount decimal.Decimal `json:"amount"`
}

type LineResult struct {
	Key          string          `json:"key"`
	TaxableValue decimal.Decimal `json:"taxable_value"`
	Components   []Component     `json:"components"`
	TotalTax     decimal.Decimal `json:"total_tax"`
}

// Decision is the outcome of evaluating the rule set on the facts.
type Decision struct {
	RuleVersion      string   `json:"rule_version"`
	Rows             []string `json:"rows"` // e.g. ["T1", "T3", "S1"]
	Provisions       []string `json:"provisions"`
	PlaceOfSupply    string   `json:"place_of_supply"` // state code
	SupplierState    string   `json:"supplier_state"`
	InterState       bool     `json:"inter_state"`
	DocKind          string   `json:"doc_kind"` // tax_invoice | bill_of_supply
	ChargeTax        bool     `json:"charge_tax"`
	Declaration      string   `json:"declaration,omitempty"`
	ValidationStatus string   `json:"validation_status"` // weakest status among the rows used
}

type Result struct {
	Decision Decision        `json:"decision"`
	Lines    []LineResult    `json:"lines"`
	TotalTax decimal.Decimal `json:"total_tax"`
}

// Error codes.
const (
	CodeUnresolved = "TAX_RULE_UNRESOLVED"
	CodeBlocked    = "TAX_STATUTORY_BLOCK"
)

func unresolved(msg string, details map[string]any) error {
	return apperr.Validation(CodeUnresolved, msg).WithDetails(details)
}

var statusRank = map[string]int{StatusUnresolved: 0, StatusDraft: 1, StatusProvisional: 2, StatusSignedOff: 3}

func weakest(a, b string) string {
	if statusRank[b] < statusRank[a] {
		return b
	}
	return a
}

// match returns the rows of kind whose every condition equals the facts,
// in position order.
func match(rs RuleSet, kind string, f Facts, recipient string, exclude func(Row) bool) []Row {
	var out []Row
	for _, r := range rs.Rows {
		if r.Kind != kind || (exclude != nil && exclude(r)) {
			continue
		}
		ok := true
		for k, want := range r.Conditions {
			got, known := f.conditionValue(k, recipient)
			if !known || got != want {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Position < out[j].Position })
	return out
}

// single picks exactly one matching row; none, several, or an unresolved
// row is TAX_RULE_UNRESOLVED. The engine never chooses between clauses.
func single(rows []Row, what string) (Row, error) {
	if len(rows) == 0 {
		return Row{}, unresolved("No "+what+" rule covers these supply facts.", nil)
	}
	if len(rows) > 1 {
		keys := make([]string, len(rows))
		for i, r := range rows {
			keys[i] = r.Key
		}
		return Row{}, unresolved("Several "+what+" rules match these supply facts.", map[string]any{"rows": keys})
	}
	if rows[0].ValidationStatus == StatusUnresolved {
		return Row{}, unresolved("The rule for these supply facts is unresolved: "+rows[0].Provision+".",
			map[string]any{"row": rows[0].Key})
	}
	return rows[0], nil
}

func needState(p *string, field string, f httpx.FieldErrors) string {
	if p == nil || len(*p) != 2 {
		f.Add(field, "Required for this supply: the two-digit GST state code.")
		return ""
	}
	return *p
}

// Decide evaluates the decision table (R6 steps 1–5) and the supplier
// treatment, then the statutory blocks, last.
func Decide(rs RuleSet, f Facts) (Decision, error) {
	if f.SupplyKind != "goods" {
		return Decision{}, unresolved("Only supplies of goods are covered in V1.", map[string]any{"supply_kind": f.SupplyKind})
	}
	if len(f.Supplier.StateCode) != 2 {
		return Decision{}, httpx.FieldErrors{"supplier.state_code": "The supplier's state is unknown."}.Err()
	}
	d := Decision{RuleVersion: rs.Version, SupplierState: f.Supplier.StateCode, ValidationStatus: rs.ValidationStatus}
	use := func(r Row) {
		d.Rows = append(d.Rows, r.Key)
		d.Provisions = append(d.Provisions, r.Provision)
		d.ValidationStatus = weakest(d.ValidationStatus, r.ValidationStatus)
	}

	// Place of supply.
	recipient := f.recipientClass()
	row, err := single(match(rs, KindPlaceOfSupply, f, recipient, nil), "place-of-supply")
	if err != nil {
		return Decision{}, err
	}
	use(row)
	forceInter, _ := row.Outcome["force_inter_state"].(bool)
	if row.Outcome["place_of_supply"] == PoSAsRegistered {
		row, err = single(match(rs, KindPlaceOfSupply, f, "registered", func(r Row) bool {
			return r.Outcome["place_of_supply"] == PoSAsRegistered
		}), "place-of-supply")
		if err != nil {
			return Decision{}, err
		}
		use(row)
	}
	missing := httpx.FieldErrors{}
	switch row.Outcome["place_of_supply"] {
	case PoSThirdParty:
		d.PlaceOfSupply = needState(f.ThirdPartyStateCode, "third_party_state_code", missing)
	case PoSMovementEnd:
		d.PlaceOfSupply = needState(f.MovementTerminationState, "movement_termination_state", missing)
	case PoSGoodsLocation:
		d.PlaceOfSupply = needState(f.GoodsLocationState, "goods_location_state", missing)
	case PoSRecipientAddress:
		switch {
		case f.DeliveryAddressState != nil:
			d.PlaceOfSupply = needState(f.DeliveryAddressState, "delivery_address_state", missing)
		case f.BillingAddressState != nil:
			d.PlaceOfSupply = needState(f.BillingAddressState, "billing_address_state", missing)
		default:
			d.PlaceOfSupply = f.Supplier.StateCode
		}
	default:
		return Decision{}, unresolved(fmt.Sprintf("Row %s has no place-of-supply outcome this engine knows.", row.Key),
			map[string]any{"row": row.Key})
	}
	if err := missing.Err(); err != nil {
		return Decision{}, err
	}
	d.InterState = forceInter || d.PlaceOfSupply != d.SupplierState

	// Supplier treatment.
	srow, err := single(match(rs, KindSupplier, f, recipient, nil), "supplier")
	if err != nil {
		return Decision{}, err
	}
	use(srow)
	d.DocKind, _ = srow.Outcome["doc_kind"].(string)
	d.ChargeTax, _ = srow.Outcome["charge_tax"].(bool)
	d.Declaration, _ = srow.Outcome["declaration"].(string)
	if d.DocKind == "" {
		return Decision{}, unresolved(fmt.Sprintf("Row %s has no document kind.", srow.Key), map[string]any{"row": srow.Key})
	}

	// Statutory blocks are evaluated last, on the final facts, and have no
	// override path: no permission, role or flag reaches past them.
	if d.InterState {
		switch f.Supplier.Regime {
		case "gst_composition":
			return Decision{}, apperr.Validation(CodeBlocked,
				"A composition dealer can't make inter-state supplies of goods, including supplies to SEZ units.").
				WithDetails(map[string]any{"block": "composition_inter_state", "provision": "CGST Act s.10(2)(c)",
					"place_of_supply": d.PlaceOfSupply, "supplier_state": d.SupplierState})
		case "unregistered":
			return Decision{}, apperr.Validation(CodeBlocked,
				"An unregistered supplier can't make inter-state taxable supplies of goods; GST registration is required.").
				WithDetails(map[string]any{"block": "unregistered_inter_state", "provision": "CGST Act s.24(i)",
					"place_of_supply": d.PlaceOfSupply, "supplier_state": d.SupplierState})
		}
	}
	return d, nil
}

var (
	hundred = decimal.NewFromInt(100)
	two     = decimal.NewFromInt(2)
	maxCess = decimal.NewFromInt(400)
)

// taxOn is value × rate%, rounded half-up to 2 decimals per line (A9).
func taxOn(value, rate decimal.Decimal) decimal.Decimal {
	return value.Mul(rate).Div(hundred).Round(2)
}

// Compute decides the treatment and computes per-line components.
// Intra-state: CGST and SGST at half the rate each, each rounded; inter-state:
// IGST at the full rate. Cess applies to both. No tax under a Bill of Supply.
func Compute(rs RuleSet, f Facts, lines []Line) (Result, error) {
	d, err := Decide(rs, f)
	if err != nil {
		return Result{}, err
	}
	bad := httpx.FieldErrors{}
	for i, l := range lines {
		if l.TaxableValue.IsNegative() {
			bad.Add(fmt.Sprintf("lines[%d].taxable_value", i), "Can't be negative.")
		}
		if l.Rate.IsNegative() || l.Rate.GreaterThan(hundred) {
			bad.Add(fmt.Sprintf("lines[%d].rate", i), "The GST rate must be 0–100.")
		}
		// Compensation cess can exceed 100% (e.g. some tobacco products);
		// the bound matches tax_class_rates.cess_rate.
		if l.CessRate.IsNegative() || l.CessRate.GreaterThan(maxCess) {
			bad.Add(fmt.Sprintf("lines[%d].cess_rate", i), "The cess rate must be 0–400.")
		}
	}
	if err := bad.Err(); err != nil {
		return Result{}, err
	}
	res := Result{Decision: d, Lines: make([]LineResult, len(lines)), TotalTax: decimal.Zero}
	for i, l := range lines {
		lr := LineTax(d, l)
		res.TotalTax = res.TotalTax.Add(lr.TotalTax)
		res.Lines[i] = lr
	}
	return res, nil
}

// LineTax computes one line's tax under a decision (A9: each component is
// rounded to 2 decimals, half-up). Inputs are assumed valid (see Compute).
func LineTax(d Decision, l Line) LineResult {
	lr := LineResult{Key: l.Key, TaxableValue: l.TaxableValue, Components: []Component{}, TotalTax: decimal.Zero}
	if d.ChargeTax {
		if d.InterState {
			lr.Components = append(lr.Components, Component{Kind: "igst", Rate: l.Rate, Amount: taxOn(l.TaxableValue, l.Rate)})
		} else {
			half := l.Rate.Div(two)
			amt := taxOn(l.TaxableValue, half)
			lr.Components = append(lr.Components,
				Component{Kind: "cgst", Rate: half, Amount: amt},
				Component{Kind: "sgst", Rate: half, Amount: amt})
		}
		if l.CessRate.IsPositive() {
			lr.Components = append(lr.Components, Component{Kind: "cess", Rate: l.CessRate, Amount: taxOn(l.TaxableValue, l.CessRate)})
		}
	}
	for _, c := range lr.Components {
		lr.TotalTax = lr.TotalTax.Add(c.Amount)
	}
	return lr
}

// InclusiveTaxable splits a tax-inclusive amount (2 decimals) into its
// taxable value, so that taxable value + LineTax equals gross whenever any
// 2-decimal taxable value achieves it. Per-component rounding can make an
// exact split impossible (e.g. 100.01 at 18% intra-state); then the closest
// taxable value is returned and the line total differs from gross by a paisa,
// which the caller shows as the line total.
func InclusiveTaxable(d Decision, gross, rate, cess decimal.Decimal) decimal.Decimal {
	if !d.ChargeTax {
		return gross
	}
	divisor := hundred.Add(rate).Add(cess)
	base := gross.Mul(hundred).Div(divisor).Round(2)
	best, bestGap := base, decimal.NewFromInt(-1)
	cent := decimal.New(1, -2)
	for step := int64(-3); step <= 3; step++ {
		taxable := base.Add(cent.Mul(decimal.NewFromInt(step)))
		if taxable.IsNegative() {
			continue
		}
		lr := LineTax(d, Line{TaxableValue: taxable, Rate: rate, CessRate: cess})
		gap := taxable.Add(lr.TotalTax).Sub(gross).Abs()
		if bestGap.IsNegative() || gap.LessThan(bestGap) || gap.Equal(bestGap) && taxable.LessThan(best) {
			best, bestGap = taxable, gap
		}
	}
	return best
}

// Summary renders a decision for logs and the compliance sheet.
func (d Decision) Summary() string {
	split := "CGST+SGST"
	if d.InterState {
		split = "IGST"
	}
	if !d.ChargeTax {
		split = "no tax"
	}
	return fmt.Sprintf("%s → PoS %s (%s, %s)", strings.Join(d.Rows, "+"), d.PlaceOfSupply, split, d.DocKind)
}
