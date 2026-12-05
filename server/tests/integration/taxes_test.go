//go:build integration

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/modules/taxes"
	"github.com/nexusos/nexusos/server/internal/modules/taxes/gst"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type evaluation struct {
	SupplyDate string `json:"supply_date"`
	RuleSet    struct {
		Version          string `json:"version"`
		ValidationStatus string `json:"validation_status"`
		Released         bool   `json:"released"`
	} `json:"rule_set"`
	Supplier struct {
		Regime    string `json:"regime"`
		StateCode string `json:"state_code"`
	} `json:"supplier"`
	Decision struct {
		Rows          []string `json:"rows"`
		PlaceOfSupply string   `json:"place_of_supply"`
		InterState    bool     `json:"inter_state"`
		DocKind       string   `json:"doc_kind"`
		ChargeTax     bool     `json:"charge_tax"`
		Declaration   string   `json:"declaration"`
	} `json:"decision"`
	Lines []struct {
		Key        string  `json:"key"`
		HSNCode    *string `json:"hsn_code"`
		Rate       string  `json:"rate"`
		Components []struct {
			Kind   string `json:"kind"`
			Rate   string `json:"rate"`
			Amount string `json:"amount"`
		} `json:"components"`
		TotalTax string `json:"total_tax"`
	} `json:"lines"`
	TotalTax string `json:"total_tax"`
}

// split renders "rows → components" for compact assertions.
func (e evaluation) split() string {
	s := ""
	for _, r := range e.Decision.Rows {
		s += r + " "
	}
	s += "PoS " + e.Decision.PlaceOfSupply + ":"
	for _, l := range e.Lines {
		for _, c := range l.Components {
			s += " " + c.Kind + "@" + c.Rate + "=" + c.Amount
		}
	}
	return s + " total " + e.TotalTax
}

func tenantCtx(o session) context.Context {
	return tenancy.With(context.Background(), tenancy.Context{TenantID: o.Tenant.ID, UserID: o.User.ID})
}

func TestTaxRuleSeedMatchesCode(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("taxseed"), "Seed Co")

	// The migration seed must be exactly gst.Version2017(): the scenario pack
	// tests the code definition, production runs the database copy.
	stored, err := taxes.NewService(a.appDB, false).LoadRuleSet(tenantCtx(o), "in-gst/2017-07")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := json.MarshalIndent(gst.Version2017(), "", " ")
	got, _ := json.MarshalIndent(stored, "", " ")
	if string(want) != string(got) {
		t.Fatalf("seed differs from gst.Version2017()\nseed: %s\ncode: %s", got, want)
	}

	var list struct {
		Items []struct {
			Version         string    `json:"version"`
			Released        bool      `json:"released"`
			EngineAvailable bool      `json:"engine_available"`
			Rows            []gst.Row `json:"rows"`
		}
	}
	a.do(t, "GET", "/tax/rule-sets", nil, call{token: o.AccessToken}).must(t, 200).into(t, &list.Items)
	if len(list.Items) != 1 || list.Items[0].Version != "in-gst/2017-07" || list.Items[0].Released ||
		!list.Items[0].EngineAvailable || len(list.Items[0].Rows) != 9 {
		t.Fatalf("rule sets: %+v", list)
	}
}

func TestTaxEvaluate(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("tax"), "Tax Co")
	tok := call{token: o.AccessToken}

	var regEnt, compEnt, unregEnt, regBr, compBr, unregBr idv
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Tax Co Pvt Ltd", "tax_regime": "gst_regular",
		"tax_id": validGSTIN(t, "27AABCT1332L1Z")}, tok).must(t, 201).into(t, &regEnt)
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Tax Co Sweets", "tax_regime": "gst_composition",
		"tax_id": validGSTIN(t, "27AAFCS1234K1Z")}, tok).must(t, 201).into(t, &compEnt)
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Tax Co Stall", "tax_regime": "unregistered"}, tok).
		must(t, 201).into(t, &unregEnt)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": regEnt.ID, "name": "Pune", "code": "PUNE", "state_code": "27"}, tok).
		must(t, 201).into(t, &regBr)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": compEnt.ID, "name": "Sweets", "code": "SWEET", "state_code": "27"}, tok).
		must(t, 201).into(t, &compBr)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": unregEnt.ID, "name": "Stall", "code": "STALL", "state_code": "27"}, tok).
		must(t, 201).into(t, &unregBr)

	// Tax class: 18% from the GST start, 12% from 2025-01-01 (R7).
	unit, tax := catalogBasics(t, a, o.AccessToken)
	a.do(t, "POST", "/tax-classes/"+tax.ID+"/rates", map[string]any{"rate": "12", "effective_from": "2025-01-01"}, tok).must(t, 201)
	var taxed, untaxed productDTO
	a.do(t, "POST", "/products", map[string]any{"name": "Laptop", "unit_id": unit.ID, "tax_class_id": tax.ID,
		"variants": []map[string]any{{"sku": "LAP-1", "standard_price": "1000"}}}, tok).must(t, 201).into(t, &taxed)
	a.do(t, "POST", "/products", map[string]any{"name": "Loose sweets", "unit_id": unit.ID,
		"variants": []map[string]any{{"sku": "SWT-1", "standard_price": "100"}}}, tok).must(t, 201).into(t, &untaxed)
	laptop := taxed.Variants[0].ID
	sweets := untaxed.Variants[0].ID

	var b2b, consumer customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Karnataka Traders", "type": "business",
		"gst_registration": "registered", "gstin": validGSTIN(t, "29AABCK1234M1Z")}, tok).must(t, 201).into(t, &b2b)
	a.do(t, "POST", "/customers", map[string]any{"name": "Ravi",
		"addresses": []map[string]any{{"line1": "1 Residency Rd", "city": "Bengaluru", "state_code": "29"}}}, tok).
		must(t, 201).into(t, &consumer)

	line := func(v string) []map[string]any {
		return []map[string]any{{"key": "l1", "variant_id": v, "taxable_value": "1000"}}
	}
	eval := func(t *testing.T, body map[string]any) evaluation {
		t.Helper()
		if body["lines"] == nil {
			body["lines"] = line(laptop)
		}
		var e evaluation
		a.do(t, "POST", "/tax/evaluate", body, tok).must(t, 200).into(t, &e)
		return e
	}
	expect := func(t *testing.T, e evaluation, want string) {
		t.Helper()
		if got := e.split(); got != want {
			t.Fatalf("got  %s\nwant %s", got, want)
		}
	}

	t.Run("walk-in over the counter: today's rate, intra-state", func(t *testing.T) {
		e := eval(t, map[string]any{"branch_id": regBr.ID})
		expect(t, e, "T5 S1 PoS 27: cgst@6=60.00 sgst@6=60.00 total 120.00")
		if e.RuleSet.Version != "in-gst/2017-07" || e.RuleSet.Released || e.RuleSet.ValidationStatus != "provisional" ||
			e.Decision.DocKind != "tax_invoice" || e.Supplier.Regime != "gst_regular" || *e.Lines[0].HSNCode != "8471" {
			t.Fatalf("%+v", e)
		}
	})
	t.Run("rate picked by supply date (R7)", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "supply_date": "2024-12-31"}),
			"T5 S1 PoS 27: cgst@9=90.00 sgst@9=90.00 total 180.00")
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "supply_date": "2025-01-01"}),
			"T5 S1 PoS 27: cgst@6=60.00 sgst@6=60.00 total 120.00")
	})
	t.Run("no rule set before GST", func(t *testing.T) {
		a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": regBr.ID, "supply_date": "2017-06-30", "lines": line(laptop)}, tok).
			code(t, 422, gst.CodeUnresolved)
	})
	t.Run("registered customer, goods shipped out of state: IGST", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "customer_id": b2b.ID,
			"supplier_moves_goods": true, "movement_termination_state": "29"}),
			"T3 S1 PoS 29: igst@12=120.00 total 120.00")
	})
	t.Run("registered out-of-state customer collects at the counter: location of goods", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "customer_id": b2b.ID}),
			"T4 S1 PoS 27: cgst@6=60.00 sgst@6=60.00 total 120.00")
	})
	t.Run("unregistered customer: billing address from the customer record", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "customer_id": consumer.ID}),
			"T5 S1 PoS 29: igst@12=120.00 total 120.00")
		// A delivery address recorded on the sale takes precedence.
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "customer_id": consumer.ID, "delivery_address_state": "27"}),
			"T5 S1 PoS 27: cgst@6=60.00 sgst@6=60.00 total 120.00")
	})
	t.Run("bill-to-ship-to for a registered recipient", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "customer_id": b2b.ID, "third_party_direction": true,
			"third_party_state_code": "27", "supplier_moves_goods": true, "movement_termination_state": "29"}),
			"T2 S1 PoS 27: cgst@6=60.00 sgst@6=60.00 total 120.00")
	})
	t.Run("SEZ walk-in in the same state is inter-state", func(t *testing.T) {
		expect(t, eval(t, map[string]any{"branch_id": regBr.ID, "recipient_registration": "sez",
			"recipient_gstin": validGSTIN(t, "27AAACZ1234Q1Z")}),
			"T1 T4 S1 PoS 27: igst@12=120.00 total 120.00")
	})
	t.Run("unresolved row blocks: unregistered bill-to-ship-to (T6)", func(t *testing.T) {
		r := a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": regBr.ID, "third_party_direction": true,
			"third_party_state_code": "29", "lines": line(laptop)}, tok)
		r.code(t, 422, gst.CodeUnresolved)
	})
	t.Run("composition supplier: Bill of Supply, no tax, no tax class needed", func(t *testing.T) {
		e := eval(t, map[string]any{"branch_id": compBr.ID, "lines": line(sweets)})
		expect(t, e, "T5 S2 PoS 27: total 0.00")
		if e.Decision.DocKind != "bill_of_supply" || e.Decision.ChargeTax || e.Decision.Declaration == "" || e.Lines[0].Rate != "0" {
			t.Fatalf("%+v", e)
		}
	})
	t.Run("statutory blocks can't be bypassed", func(t *testing.T) {
		a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": compBr.ID, "customer_id": consumer.ID, "lines": line(sweets)}, tok).
			code(t, 422, gst.CodeBlocked)
		a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": unregBr.ID, "supplier_moves_goods": true,
			"movement_termination_state": "29", "recipient_registration": "registered",
			"recipient_gstin": validGSTIN(t, "29AABCK1234M1Z"), "lines": line(sweets)}, tok).code(t, 422, gst.CodeBlocked)
		expect(t, eval(t, map[string]any{"branch_id": unregBr.ID, "lines": line(sweets)}), "T5 S3 PoS 27: total 0.00")
	})
	t.Run("a taxed sale needs a tax class", func(t *testing.T) {
		a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": regBr.ID, "lines": line(sweets)}, tok).
			code(t, 422, "VALIDATION_FAILED")
	})
	t.Run("facts are validated; recipient comes from the customer", func(t *testing.T) {
		for _, body := range []map[string]any{
			{"branch_id": regBr.ID, "customer_id": b2b.ID, "recipient_registration": "unregistered"},
			{"branch_id": regBr.ID, "third_party_direction": true},
			{"branch_id": regBr.ID, "movement_termination_state": "29"},
			{"branch_id": regBr.ID, "recipient_registration": "registered"},
			{"branch_id": regBr.ID, "delivery_address_state": "Maharashtra"},
			{"branch_id": regBr.ID, "supply_date": "05/12/2026"},
			{"branch_id": regBr.ID, "lines": []map[string]any{{"variant_id": laptop, "taxable_value": "-5"}}},
			{"branch_id": regBr.ID, "lines": []map[string]any{}},
		} {
			if body["lines"] == nil {
				body["lines"] = line(laptop)
			}
			a.do(t, "POST", "/tax/evaluate", body, tok).code(t, 422, "VALIDATION_FAILED")
		}
	})
	t.Run("tenant isolation", func(t *testing.T) {
		other := a.signUp(t, uniqueEmail("tax-b"), "Other Co")
		// B's owner passes the branch check (all branches), but RLS hides A's
		// branch, customer and products.
		r := a.do(t, "POST", "/tax/evaluate", map[string]any{"branch_id": regBr.ID, "lines": line(laptop)},
			call{token: other.AccessToken})
		r.code(t, 422, "VALIDATION_FAILED")
		if fmt.Sprint(r.Error.Details["fields"]) != "map[branch_id:No such branch.]" {
			t.Fatalf("got %v", r.Error.Details)
		}
	})
	t.Run("R8 gate: production refuses unreleased rules", func(t *testing.T) {
		_, err := taxes.NewService(a.appDB, true).Evaluate(tenantCtx(o), taxes.EvaluateInput{
			BranchID: mustUUID(t, regBr.ID), Lines: []taxes.EvaluateLine{{VariantID: mustUUID(t, laptop), TaxableValue: "1000"}}})
		if e := apperr.From(err); e.Code != taxes.CodeNotReleased || e.Kind != apperr.KindUnavailable {
			t.Fatalf("got %v", err)
		}
	})
}

func mustUUID(t *testing.T, s string) uuid.UUID {
	t.Helper()
	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
