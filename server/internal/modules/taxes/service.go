// Package taxes evaluates the tax on a supply (A10, R6–R8). It gathers the
// facts the engine needs from the tenant's records (supplier registration from
// the branch's business entity, recipient from the customer, rates from the
// tax class in effect on the supply date), loads the rule set in effect on the
// supply date, and runs the engine registered for that rule-set version.
package taxes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/org"
	"github.com/nexusos/nexusos/server/internal/modules/taxes/gst"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

const (
	jurisdiction = "IN-GST"
	dateLayout   = "2006-01-02"
	maxLines     = 500

	CodeNotReleased = "TAX_RULES_NOT_RELEASED"
)

// engine evaluates one rule-set version. A rule set stored in the database is
// only usable when the binary has an engine for its version (R7): an old
// invoice is always recomputed by the code it was issued under.
type engine struct {
	decide  func(gst.RuleSet, gst.Facts) (gst.Decision, error)
	compute func(gst.RuleSet, gst.Facts, []gst.Line) (gst.Result, error)
}

var engines = map[string]engine{
	"in-gst/2017-07": {decide: gst.Decide, compute: gst.Compute},
}

type Service struct {
	tx *database.TxManager
	// requireReleased enforces the R8 gate: only fully signed-off rule sets
	// may run. True in production.
	requireReleased bool
}

func NewService(tx *database.TxManager, requireReleased bool) *Service {
	return &Service{tx: tx, requireReleased: requireReleased}
}

// ───────────────────────────── Rule sets ─────────────────────────────

// RuleSetInfo describes a stored rule set.
type RuleSetInfo struct {
	ID               uuid.UUID  `json:"id"`
	Jurisdiction     string     `json:"jurisdiction"`
	Version          string     `json:"version"`
	EffectiveFrom    string     `json:"effective_from"`
	EffectiveTo      *string    `json:"effective_to"`
	ValidationStatus string     `json:"validation_status"`
	Released         bool       `json:"released"`
	EngineAvailable  bool       `json:"engine_available"`
	SignedOffBy      *string    `json:"signed_off_by"`
	SignedOffAt      *time.Time `json:"signed_off_at"`
	Notes            string     `json:"notes"`
	Rows             []gst.Row  `json:"rows"`
}

func scanRuleSets(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]RuleSetInfo, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, jurisdiction, version, effective_from, effective_to, validation_status,
		       signed_off_by, signed_off_at, notes
		FROM tax_rule_sets `+where+` ORDER BY effective_from`, args...)
	if err != nil {
		return nil, err
	}
	var out []RuleSetInfo
	for rows.Next() {
		var r RuleSetInfo
		var from time.Time
		var to *time.Time
		if err := rows.Scan(&r.ID, &r.Jurisdiction, &r.Version, &from, &to, &r.ValidationStatus,
			&r.SignedOffBy, &r.SignedOffAt, &r.Notes); err != nil {
			rows.Close()
			return nil, err
		}
		r.EffectiveFrom = from.Format(dateLayout)
		if to != nil {
			s := to.Format(dateLayout)
			r.EffectiveTo = &s
		}
		_, r.EngineAvailable = engines[r.Version]
		r.Rows = []gst.Row{}
		out = append(out, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Rows, err = loadRows(ctx, tx, out[i].ID); err != nil {
			return nil, err
		}
		out[i].Released = out[i].ruleSet().Released()
	}
	return out, nil
}

func loadRows(ctx context.Context, tx pgx.Tx, setID uuid.UUID) ([]gst.Row, error) {
	rows, err := tx.Query(ctx, `
		SELECT row_key, kind, position, conditions, provision, outcome, validation_status, notes
		FROM tax_rule_rows WHERE rule_set_id = $1 ORDER BY position`, setID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []gst.Row{}
	for rows.Next() {
		var r gst.Row
		var cond, outc []byte
		if err := rows.Scan(&r.Key, &r.Kind, &r.Position, &cond, &r.Provision, &outc, &r.ValidationStatus, &r.Notes); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(cond, &r.Conditions); err != nil {
			return nil, fmt.Errorf("rule row %s conditions: %w", r.Key, err)
		}
		if err := json.Unmarshal(outc, &r.Outcome); err != nil {
			return nil, fmt.Errorf("rule row %s outcome: %w", r.Key, err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (r RuleSetInfo) ruleSet() gst.RuleSet {
	from, _ := time.Parse(dateLayout, r.EffectiveFrom)
	rs := gst.RuleSet{Jurisdiction: r.Jurisdiction, Version: r.Version, EffectiveFrom: from,
		ValidationStatus: r.ValidationStatus, Rows: r.Rows}
	if r.EffectiveTo != nil {
		to, _ := time.Parse(dateLayout, *r.EffectiveTo)
		rs.EffectiveTo = &to
	}
	return rs
}

// RuleSets lists every stored rule set with its rows (transparency, R6).
func (s *Service) RuleSets(ctx context.Context) ([]RuleSetInfo, error) {
	var out []RuleSetInfo
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = scanRuleSets(ctx, tx, "")
		return err
	})
	if out == nil {
		out = []RuleSetInfo{}
	}
	return out, err
}

// LoadRuleSet returns the stored rule set with the given version. Used by
// tests to compare the seed with the code definition.
func (s *Service) LoadRuleSet(ctx context.Context, version string) (gst.RuleSet, error) {
	var rs gst.RuleSet
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		sets, err := scanRuleSets(ctx, tx, "WHERE version = $1", version)
		if err != nil {
			return err
		}
		if len(sets) == 0 {
			return apperr.NotFound("No rule set has this version.")
		}
		rs = sets[0].ruleSet()
		return nil
	})
	return rs, err
}

// ruleSetOn returns the rule set in effect on date and its engine, applying
// the R8 release gate.
func (s *Service) ruleSetOn(ctx context.Context, tx pgx.Tx, date time.Time) (RuleSetInfo, engine, error) {
	sets, err := scanRuleSets(ctx, tx,
		"WHERE jurisdiction = $1 AND effective_from <= $2 AND (effective_to IS NULL OR effective_to > $2)",
		jurisdiction, date)
	if err != nil {
		return RuleSetInfo{}, engine{}, err
	}
	if len(sets) == 0 {
		return RuleSetInfo{}, engine{}, apperr.Validation(gst.CodeUnresolved,
			"No GST rule set is in effect on the supply date.").
			WithDetails(map[string]any{"supply_date": date.Format(dateLayout)})
	}
	info := sets[0]
	eng, ok := engines[info.Version]
	if !ok {
		return RuleSetInfo{}, engine{}, apperr.Validation(gst.CodeUnresolved,
			"This server has no engine for the GST rule set in effect on the supply date.").
			WithDetails(map[string]any{"rule_version": info.Version})
	}
	if s.requireReleased && !info.Released {
		return RuleSetInfo{}, engine{}, apperr.New(apperr.KindUnavailable, CodeNotReleased,
			"GST calculation is not available: the rules in effect have not been signed off by a GST practitioner.").
			WithDetails(map[string]any{"rule_version": info.Version, "validation_status": info.ValidationStatus})
	}
	return info, eng, nil
}

// ───────────────────────────── Evaluation ─────────────────────────────

// EvaluateInput is a supply to evaluate. Supplier facts come from the branch's
// business entity, the recipient's registration from the customer, and rates
// from each product's tax class on the supply date; none can be supplied by
// the caller.
type EvaluateInput struct {
	BranchID   uuid.UUID  `json:"branch_id"`
	SupplyDate *string    `json:"supply_date"` // default: today in the tenant's timezone
	CustomerID *uuid.UUID `json:"customer_id"`
	// Walk-in recipient (only without customer_id). Default unregistered.
	RecipientRegistration *string `json:"recipient_registration"`
	RecipientGSTIN        *string `json:"recipient_gstin"`

	ThirdPartyDirection      bool    `json:"third_party_direction"`
	ThirdPartyStateCode      *string `json:"third_party_state_code"`
	SupplierMovesGoods       bool    `json:"supplier_moves_goods"`
	MovementTerminationState *string `json:"movement_termination_state"`
	// Default: the branch's state when the supplier does not move the goods.
	GoodsLocationState *string `json:"goods_location_state"`
	// Default: the customer's default billing address state, else the
	// customer's registered state.
	BillingAddressState  *string `json:"billing_address_state"`
	DeliveryAddressState *string `json:"delivery_address_state"`

	Lines []EvaluateLine `json:"lines"`
}

type EvaluateLine struct {
	Key          string    `json:"key"`
	VariantID    uuid.UUID `json:"variant_id"`
	TaxableValue string    `json:"taxable_value"`
}

type RuleSetRef struct {
	Version          string `json:"version"`
	ValidationStatus string `json:"validation_status"`
	Released         bool   `json:"released"`
}

type SupplierInfo struct {
	BusinessEntityID uuid.UUID `json:"business_entity_id"`
	Regime           string    `json:"regime"`
	GSTIN            *string   `json:"gstin"`
	StateCode        string    `json:"state_code"`
}

type ComponentOut struct {
	Kind   string `json:"kind"`
	Rate   string `json:"rate"`
	Amount string `json:"amount"`
}

type LineOut struct {
	Key          string         `json:"key"`
	VariantID    uuid.UUID      `json:"variant_id"`
	TaxClassID   *uuid.UUID     `json:"tax_class_id"`
	HSNCode      *string        `json:"hsn_code"`
	TaxableValue string         `json:"taxable_value"`
	Rate         string         `json:"rate"`
	CessRate     string         `json:"cess_rate"`
	Components   []ComponentOut `json:"components"`
	TotalTax     string         `json:"total_tax"`
}

// Evaluation is the tax_context snapshot for a supply (R6, R7): the facts used,
// the rule version and rows applied, and the amounts.
type Evaluation struct {
	SupplyDate string       `json:"supply_date"`
	RuleSet    RuleSetRef   `json:"rule_set"`
	Supplier   SupplierInfo `json:"supplier"`
	Facts      gst.Facts    `json:"facts"`
	Decision   gst.Decision `json:"decision"`
	Lines      []LineOut    `json:"lines"`
	TotalTax   string       `json:"total_tax"`
}

func stateCodeOK(p *string) bool {
	if p == nil {
		return true
	}
	v := *p
	return len(v) == 2 && v[0] >= '0' && v[0] <= '9' && v[1] >= '0' && v[1] <= '9'
}

// Evaluate computes the tax on a supply. It reads only; it records nothing.
func (s *Service) Evaluate(ctx context.Context, in EvaluateInput) (Evaluation, error) {
	bad := httpx.FieldErrors{}
	if in.BranchID == uuid.Nil {
		bad.Add("branch_id", "Required.")
	}
	if len(in.Lines) == 0 || len(in.Lines) > maxLines {
		bad.Add("lines", fmt.Sprintf("Send 1–%d lines.", maxLines))
	}
	for field, p := range map[string]*string{
		"third_party_state_code": in.ThirdPartyStateCode, "movement_termination_state": in.MovementTerminationState,
		"goods_location_state": in.GoodsLocationState, "billing_address_state": in.BillingAddressState,
		"delivery_address_state": in.DeliveryAddressState,
	} {
		if !stateCodeOK(p) {
			bad.Add(field, "Use the two-digit GST state code, e.g. 27.")
		}
	}
	if in.ThirdPartyDirection != (in.ThirdPartyStateCode != nil) {
		bad.Add("third_party_state_code", "Give the third person's state exactly when goods are delivered on a third person's direction.")
	}
	if !in.SupplierMovesGoods && in.MovementTerminationState != nil {
		bad.Add("movement_termination_state", "Only when the supplier moves the goods.")
	}
	if in.SupplierMovesGoods && in.GoodsLocationState != nil {
		bad.Add("goods_location_state", "Not used when the supplier moves the goods.")
	}
	recipient := "unregistered"
	var recipientGSTIN string
	if in.CustomerID != nil {
		if in.RecipientRegistration != nil {
			bad.Add("recipient_registration", "Comes from the customer record.")
		}
		if in.RecipientGSTIN != nil {
			bad.Add("recipient_gstin", "Comes from the customer record.")
		}
	} else {
		if in.RecipientRegistration != nil {
			recipient = *in.RecipientRegistration
		}
		switch recipient {
		case "unregistered":
			if in.RecipientGSTIN != nil {
				bad.Add("recipient_gstin", "An unregistered recipient has no GSTIN.")
			}
		case "registered", "composition", "sez":
			if in.RecipientGSTIN == nil {
				bad.Add("recipient_gstin", "Required for a registered recipient.")
			} else if _, ok := org.ValidGSTIN(strings.ToUpper(strings.TrimSpace(*in.RecipientGSTIN))); !ok {
				bad.Add("recipient_gstin", "Enter a valid GSTIN.")
			} else {
				recipientGSTIN = strings.ToUpper(strings.TrimSpace(*in.RecipientGSTIN))
			}
		default:
			bad.Add("recipient_registration", "Use registered, unregistered, composition or sez.")
		}
	}
	values := make([]decimal.Decimal, len(in.Lines))
	for i, l := range in.Lines {
		if l.VariantID == uuid.Nil {
			bad.Add(fmt.Sprintf("lines[%d].variant_id", i), "Required.")
		}
		v, err := money.Parse(l.TaxableValue, money.Price)
		if err != nil {
			bad.Add(fmt.Sprintf("lines[%d].taxable_value", i), err.Error())
		}
		values[i] = v
	}
	var supplyDate *time.Time
	if in.SupplyDate != nil {
		d, err := time.Parse(dateLayout, strings.TrimSpace(*in.SupplyDate))
		if err != nil {
			bad.Add("supply_date", "Use a date like 2026-04-01.")
		} else {
			supplyDate = &d
		}
	}
	if err := bad.Err(); err != nil {
		return Evaluation{}, err
	}

	var ev Evaluation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if supplyDate == nil {
			var d time.Time
			if err := tx.QueryRow(ctx,
				`SELECT (now() AT TIME ZONE timezone)::date FROM tenants WHERE id = app_current_tenant()`).Scan(&d); err != nil {
				return err
			}
			supplyDate = &d
		}
		prep, err := s.prepare(ctx, tx, in, recipient, recipientGSTIN, *supplyDate)
		if err != nil {
			return err
		}
		info, eng, rs, facts := prep.info, prep.eng, prep.rs, prep.Facts
		lines := prep.rates
		gl := make([]gst.Line, len(lines))
		for i, l := range lines {
			gl[i] = gst.Line{Key: l.out.Key, TaxableValue: values[i], Rate: l.rate, CessRate: l.cess}
		}
		res, err := eng.compute(rs, facts, gl)
		if err != nil {
			return err
		}

		ev = Evaluation{
			SupplyDate: supplyDate.Format(dateLayout),
			RuleSet:    RuleSetRef{Version: info.Version, ValidationStatus: info.ValidationStatus, Released: info.Released},
			Supplier:   prep.Supplier,
			Facts:      facts,
			Decision:   res.Decision,
			Lines:      make([]LineOut, len(lines)),
			TotalTax:   money.Format(res.TotalTax),
		}
		for i, l := range lines {
			o := l.out
			o.TaxableValue = money.Format(values[i])
			o.Rate = money.FormatRate(l.rate)
			o.CessRate = money.FormatRate(l.cess)
			o.TotalTax = money.Format(res.Lines[i].TotalTax)
			o.Components = make([]ComponentOut, len(res.Lines[i].Components))
			for j, c := range res.Lines[i].Components {
				o.Components[j] = ComponentOut{Kind: c.Kind, Rate: money.FormatRate(c.Rate), Amount: money.Format(c.Amount)}
			}
			ev.Lines[i] = o
		}
		return nil
	})
	return ev, err
}

// Prepared is the tax engine's view of a supply before amounts: who supplies,
// the facts, the rule version and decision (R6, R7), and each line's rate.
type Prepared struct {
	SupplyDate time.Time
	RuleSet    RuleSetRef
	Supplier   SupplierInfo
	Facts      gst.Facts
	Decision   gst.Decision
	Lines      []PreparedLine

	info  RuleSetInfo
	eng   engine
	rs    gst.RuleSet
	rates []lineRate
}

// PreparedLine is a line's tax class and rates on the supply date.
type PreparedLine struct {
	VariantID  uuid.UUID
	TaxClassID *uuid.UUID
	HSNCode    *string
	Rate       decimal.Decimal
	CessRate   decimal.Decimal
}

// PrepareTx decides the tax treatment of a supply inside the caller's
// transaction, so a document can snapshot exactly what was decided. Without
// a customer the recipient is an unregistered walk-in. Amounts are then
// computed per line with gst.LineTax.
func (s *Service) PrepareTx(ctx context.Context, tx pgx.Tx, in EvaluateInput, supplyDate time.Time) (Prepared, error) {
	return s.prepare(ctx, tx, in, "unregistered", "", supplyDate)
}

func (s *Service) prepare(ctx context.Context, tx pgx.Tx, in EvaluateInput, recipient, recipientGSTIN string,
	supplyDate time.Time) (Prepared, error) {
	// Supplier: the registration that legally makes the supply.
	var sup SupplierInfo
	var regState, branchState *string
	err := tx.QueryRow(ctx, `
		SELECT e.id, e.tax_regime, e.tax_id, e.registration_state_code, b.state_code
		FROM branches b JOIN business_entities e ON e.tenant_id = b.tenant_id AND e.id = b.business_entity_id
		WHERE b.id = $1 AND b.archived_at IS NULL`, in.BranchID).
		Scan(&sup.BusinessEntityID, &sup.Regime, &sup.GSTIN, &regState, &branchState)
	if errors.Is(err, pgx.ErrNoRows) {
		return Prepared{}, httpx.FieldErrors{"branch_id": "No such branch."}.Err()
	}
	if err != nil {
		return Prepared{}, err
	}
	switch {
	case regState != nil:
		sup.StateCode = *regState
	case branchState != nil:
		sup.StateCode = *branchState // unregistered supplier: its location
	default:
		return Prepared{}, httpx.FieldErrors{"branch_id": "The branch has no state set; set it before selling."}.Err()
	}

	facts := gst.Facts{
		SupplyKind:               "goods",
		Supplier:                 gst.Supplier{Regime: sup.Regime, StateCode: sup.StateCode},
		RecipientRegistration:    recipient,
		RecipientGSTIN:           recipientGSTIN,
		ThirdPartyDirection:      in.ThirdPartyDirection,
		ThirdPartyStateCode:      in.ThirdPartyStateCode,
		SupplierMovesGoods:       in.SupplierMovesGoods,
		MovementTerminationState: in.MovementTerminationState,
		GoodsLocationState:       in.GoodsLocationState,
		BillingAddressState:      in.BillingAddressState,
		DeliveryAddressState:     in.DeliveryAddressState,
	}
	if sup.GSTIN != nil {
		facts.Supplier.GSTIN = *sup.GSTIN
	}
	if !in.SupplierMovesGoods && facts.GoodsLocationState == nil {
		facts.GoodsLocationState = branchState // over the counter: goods are at the branch
	}

	if in.CustomerID != nil {
		var gstin, custState, billState *string
		err := tx.QueryRow(ctx, `
			SELECT c.gst_registration, c.gstin, c.state_code,
			       (SELECT a.state_code FROM customer_addresses a
			        WHERE a.tenant_id = c.tenant_id AND a.customer_id = c.id AND a.is_default_billing)
			FROM customers c WHERE c.id = $1`, *in.CustomerID).
			Scan(&facts.RecipientRegistration, &gstin, &custState, &billState)
		if errors.Is(err, pgx.ErrNoRows) {
			return Prepared{}, httpx.FieldErrors{"customer_id": "No such customer."}.Err()
		}
		if err != nil {
			return Prepared{}, err
		}
		if gstin != nil {
			facts.RecipientGSTIN = *gstin
		}
		if facts.BillingAddressState == nil {
			if billState != nil {
				facts.BillingAddressState = billState
			} else {
				facts.BillingAddressState = custState
			}
		}
	}

	info, eng, err := s.ruleSetOn(ctx, tx, supplyDate)
	if err != nil {
		return Prepared{}, err
	}
	rs := info.ruleSet()
	decision, err := eng.decide(rs, facts)
	if err != nil {
		return Prepared{}, err
	}

	rates, err := s.lineRates(ctx, tx, in.Lines, supplyDate, decision.ChargeTax)
	if err != nil {
		return Prepared{}, err
	}
	p := Prepared{
		SupplyDate: supplyDate,
		RuleSet:    RuleSetRef{Version: info.Version, ValidationStatus: info.ValidationStatus, Released: info.Released},
		Supplier:   sup, Facts: facts, Decision: decision,
		Lines: make([]PreparedLine, len(rates)),
		info:  info, eng: eng, rs: rs, rates: rates,
	}
	for i, r := range rates {
		p.Lines[i] = PreparedLine{VariantID: r.out.VariantID, TaxClassID: r.out.TaxClassID, HSNCode: r.out.HSNCode,
			Rate: r.rate, CessRate: r.cess}
	}
	return p, nil
}

type lineRate struct {
	out        LineOut
	rate, cess decimal.Decimal
}

// lineRates finds each line's tax class and the rate in effect on date (R7).
// A missing class or rate is an error only when the supply charges tax.
func (s *Service) lineRates(ctx context.Context, tx pgx.Tx, lines []EvaluateLine,
	date time.Time, chargeTax bool) ([]lineRate, error) {
	out := make([]lineRate, len(lines))
	bad := httpx.FieldErrors{}
	for i, l := range lines {
		key := l.Key
		if key == "" {
			key = fmt.Sprint(i)
		}
		lr := lineRate{out: LineOut{Key: key, VariantID: l.VariantID}, rate: decimal.Zero, cess: decimal.Zero}
		var supplyKind *string
		var rate, cess *string
		err := tx.QueryRow(ctx, `
			SELECT p.tax_class_id, tc.code, tc.supply_kind, r.rate::text, r.cess_rate::text
			FROM product_variants v
			JOIN products p ON p.tenant_id = v.tenant_id AND p.id = v.product_id
			LEFT JOIN tax_classes tc ON tc.tenant_id = p.tenant_id AND tc.id = p.tax_class_id
			LEFT JOIN tax_class_rates r ON r.tenant_id = tc.tenant_id AND r.tax_class_id = tc.id
			     AND r.effective_from <= $2 AND (r.effective_to IS NULL OR r.effective_to > $2)
			WHERE v.id = $1`, l.VariantID, date).
			Scan(&lr.out.TaxClassID, &lr.out.HSNCode, &supplyKind, &rate, &cess)
		field := fmt.Sprintf("lines[%d].variant_id", i)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			bad.Add(field, "No such product variant.")
		case err != nil:
			return nil, err
		case supplyKind != nil && *supplyKind != "goods":
			bad.Add(field, "Services are not covered in V1.")
		case !chargeTax:
			// Bill of Supply: no rate needed.
		case lr.out.TaxClassID == nil:
			bad.Add(field, "This product has no tax class; set one before selling it under a tax invoice.")
		case rate == nil:
			bad.Add(field, "The product's tax class has no rate in effect on the supply date.")
		default:
			lr.rate, lr.cess = decimal.RequireFromString(*rate), decimal.RequireFromString(*cess)
		}
		out[i] = lr
	}
	if err := bad.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
