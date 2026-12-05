// Package gst is the India GST engine (A10, R6, R7). It is pure: it takes a
// versioned rule set (the R6 decision table as data) and the supply facts, and
// returns the place of supply, the selected row(s) and provision, the
// document kind and per-line tax components. It never reads the database.
package gst

import "time"

// Row kinds.
const (
	KindPlaceOfSupply = "place_of_supply" // R6 decision table rows T1–T6
	KindSupplier      = "supplier"        // supplier-regime treatment rows S1–S3
)

// Validation statuses (R6, R8).
const (
	StatusDraft       = "draft"
	StatusProvisional = "provisional"
	StatusSignedOff   = "signed_off"
	StatusUnresolved  = "unresolved"
)

// Place-of-supply methods (row outcome "place_of_supply").
const (
	PoSAsRegistered     = "as_registered"               // T1: evaluate the s.10 rows as a registered recipient
	PoSThirdParty       = "third_party_principal_place" // T2
	PoSMovementEnd      = "movement_termination"        // T3
	PoSGoodsLocation    = "goods_location_at_delivery"  // T4
	PoSRecipientAddress = "recipient_address"           // T5
)

// Row is one decision-table row. Conditions are matched by equality on fact
// names (see Facts.conditionValue); every key must match.
type Row struct {
	Key              string         `json:"row_key"`
	Kind             string         `json:"kind"`
	Position         int            `json:"position"`
	Conditions       map[string]any `json:"conditions"`
	Provision        string         `json:"provision"`
	Outcome          map[string]any `json:"outcome"`
	ValidationStatus string         `json:"validation_status"`
	Notes            string         `json:"notes"`
}

// RuleSet is one version of the rules (R7).
type RuleSet struct {
	Jurisdiction     string     `json:"jurisdiction"`
	Version          string     `json:"version"`
	EffectiveFrom    time.Time  `json:"effective_from"`
	EffectiveTo      *time.Time `json:"effective_to"`
	ValidationStatus string     `json:"validation_status"`
	Rows             []Row      `json:"rows"`
}

// Released reports whether every row is signed off and none is unresolved
// (the R8 release gate).
func (rs RuleSet) Released() bool {
	if rs.ValidationStatus != StatusSignedOff {
		return false
	}
	for _, r := range rs.Rows {
		if r.ValidationStatus != StatusSignedOff {
			return false
		}
	}
	return true
}

// Version2017 is the canonical content of rule set in-gst/2017-07, seeded by
// migration 000006. An integration test checks that the database seed equals
// this definition, so the scenario pack tests exactly what production runs.
//
// Every row is provisional (T6 unresolved) until a GST practitioner signs off
// (R8). See docs/compliance/gst-decision-table.md.
func Version2017() RuleSet {
	return RuleSet{
		Jurisdiction:     "IN-GST",
		Version:          "in-gst/2017-07",
		EffectiveFrom:    time.Date(2017, 7, 1, 0, 0, 0, 0, time.UTC),
		ValidationStatus: StatusProvisional,
		Rows: []Row{
			{Key: "T1", Kind: KindPlaceOfSupply, Position: 10,
				Conditions:       map[string]any{"recipient": "sez"},
				Provision:        "IGST Act s.7(5)(b) + s.10",
				Outcome:          map[string]any{"place_of_supply": PoSAsRegistered, "force_inter_state": true},
				ValidationStatus: StatusProvisional,
				Notes:            "Supply to an SEZ developer/unit is always inter-state; place of supply per the s.10 rows."},
			{Key: "T2", Kind: KindPlaceOfSupply, Position: 20,
				Conditions:       map[string]any{"recipient": "registered", "third_party_direction": true},
				Provision:        "IGST Act s.10(1)(b)",
				Outcome:          map[string]any{"place_of_supply": PoSThirdParty},
				ValidationStatus: StatusProvisional,
				Notes:            "Bill-to-ship-to: principal place of business of the third person."},
			{Key: "T3", Kind: KindPlaceOfSupply, Position: 30,
				Conditions:       map[string]any{"recipient": "registered", "third_party_direction": false, "supplier_moves_goods": true},
				Provision:        "IGST Act s.10(1)(a)",
				Outcome:          map[string]any{"place_of_supply": PoSMovementEnd},
				ValidationStatus: StatusProvisional,
				Notes:            "Where movement terminates for delivery to the recipient."},
			{Key: "T4", Kind: KindPlaceOfSupply, Position: 40,
				Conditions:       map[string]any{"recipient": "registered", "third_party_direction": false, "supplier_moves_goods": false},
				Provision:        "IGST Act s.10(1)(c)",
				Outcome:          map[string]any{"place_of_supply": PoSGoodsLocation},
				ValidationStatus: StatusProvisional,
				Notes:            "No movement (over the counter / pickup): location of the goods at delivery."},
			{Key: "T5", Kind: KindPlaceOfSupply, Position: 50,
				Conditions:       map[string]any{"recipient": "unregistered", "third_party_direction": false},
				Provision:        "IGST Act s.10(1)(ca), overriding (a) and (c)",
				Outcome:          map[string]any{"place_of_supply": PoSRecipientAddress},
				ValidationStatus: StatusProvisional,
				Notes: "Recipient address recorded on the invoice; the delivery address where billing and delivery differ " +
					"(CBIC 2024 clarification); the supplier's location when no address is recorded. Starting hypothesis."},
			{Key: "T6", Kind: KindPlaceOfSupply, Position: 60,
				Conditions:       map[string]any{"recipient": "unregistered", "third_party_direction": true},
				Provision:        "Interaction of IGST Act s.10(1)(ca) and s.10(1)(b) not settled",
				Outcome:          map[string]any{},
				ValidationStatus: StatusUnresolved,
				Notes:            "Blocks finalisation with TAX_RULE_UNRESOLVED until resolved by a GST practitioner."},

			{Key: "S1", Kind: KindSupplier, Position: 110,
				Conditions:       map[string]any{"supplier_regime": "gst_regular"},
				Provision:        "CGST Act s.31",
				Outcome:          map[string]any{"doc_kind": "tax_invoice", "charge_tax": true},
				ValidationStatus: StatusProvisional,
				Notes:            "Regular registered supplier issues a tax invoice."},
			{Key: "S2", Kind: KindSupplier, Position: 120,
				Conditions: map[string]any{"supplier_regime": "gst_composition"},
				Provision:  "CGST Act s.10, s.31(3)(c)",
				Outcome: map[string]any{"doc_kind": "bill_of_supply", "charge_tax": false,
					"declaration": "composition taxable person, not eligible to collect tax on supplies"},
				ValidationStatus: StatusProvisional,
				Notes:            "Composition supplier issues a Bill of Supply; no tax charged. Inter-state goods supplies are blocked in code."},
			{Key: "S3", Kind: KindSupplier, Position: 130,
				Conditions:       map[string]any{"supplier_regime": "unregistered"},
				Provision:        "Supplier not registered under GST",
				Outcome:          map[string]any{"doc_kind": "bill_of_supply", "charge_tax": false},
				ValidationStatus: StatusProvisional,
				Notes:            "Unregistered supplier charges no GST. Inter-state taxable supply requires registration (CGST s.24) — blocked in code."},
		},
	}
}
