package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/modules/taxes"
	"github.com/nexusos/nexusos/server/internal/modules/taxes/gst"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const (
	maxSaleLines    = 200
	maxSalePayments = 10
)

var phonePattern = regexp.MustCompile(`^\+?[0-9]{7,15}$`)

// QuoteInput is a cart: who buys, where, and what.
type QuoteInput struct {
	BranchID   uuid.UUID  `json:"branch_id"`
	CustomerID *uuid.UUID `json:"customer_id"` // null = walk-in
	Lines      []SaleLine `json:"lines"`
}

type SaleLine struct {
	VariantID uuid.UUID `json:"variant_id"`
	Qty       string    `json:"qty"`
	// UnitPrice overrides the resolved price (needs pos.price.override).
	UnitPrice *string `json:"unit_price"`
	// A line discount, as an amount off the line or a percentage of it
	// (needs pos.discount.apply). At most one of the two.
	DiscountAmount  *string `json:"discount_amount"`
	DiscountPercent *string `json:"discount_percent"`
}

// CheckoutInput completes a retail sale (A3): the cart plus how it was paid.
type CheckoutInput struct {
	QuoteInput
	// Walk-in details printed on the invoice (ignored when a customer is chosen).
	CustomerName  string      `json:"customer_name"`
	CustomerPhone *string     `json:"customer_phone"`
	Payments      []PaymentIn `json:"payments"`
	// ExpectedTotal is the total the customer was shown; if prices or tax
	// changed since, the sale is refused with PRICE_CHANGED.
	ExpectedTotal *string `json:"expected_total"`
	Notes         string  `json:"notes"`
	// AllowNegativeStock confirms a NEGATIVE_STOCK_WARNING (A2).
	AllowNegativeStock bool `json:"allow_negative_stock"`
	// OverrideCreditLimit sells on account past a credit limit; needs billing.credit.override.
	OverrideCreditLimit bool `json:"override_credit_limit"`
	// SendToCounter puts the sale on the counter board as "preparing".
	SendToCounter bool `json:"send_to_counter"`
}

type PaymentIn struct {
	PaymentModeID uuid.UUID `json:"payment_mode_id"`
	Amount        string    `json:"amount"`
	// Tendered is the cash handed over (cash modes only); change = tendered − amount.
	Tendered  *string `json:"tendered"`
	Reference string  `json:"reference"`
}

// InvoiceLine is a priced and taxed line, on a quote or an invoice.
type InvoiceLine struct {
	Position         int        `json:"position"`
	VariantID        uuid.UUID  `json:"variant_id"`
	SKU              string     `json:"sku"`
	Name             string     `json:"name"`
	HSNCode          *string    `json:"hsn_code"`
	Unit             UnitRef    `json:"unit"`
	Qty              string     `json:"qty"`
	UnitPrice        string     `json:"unit_price"`
	StandardPrice    string     `json:"standard_price"`
	PriceSource      string     `json:"price_source"`
	PriceSourceRefID *uuid.UUID `json:"price_source_ref_id"`
	PriceOverridden  bool       `json:"price_overridden"`
	Discount         string     `json:"discount"`
	ReturnedQty      string     `json:"returned_qty"`
	TaxClassID       *uuid.UUID `json:"tax_class_id"`
	TaxRate          string     `json:"tax_rate"`
	CessRate         string     `json:"cess_rate"`
	TaxableValue     string     `json:"taxable_value"`
	CGST             string     `json:"cgst"`
	SGST             string     `json:"sgst"`
	IGST             string     `json:"igst"`
	Cess             string     `json:"cess"`
	TaxTotal         string     `json:"tax_total"`
	LineTotal        string     `json:"line_total"`
}

type UnitRef struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
}

type Totals struct {
	// DiscountTotal is already taken off the subtotal.
	DiscountTotal string `json:"discount_total"`
	Subtotal      string `json:"subtotal"`
	CGSTTotal     string `json:"cgst_total"`
	SGSTTotal     string `json:"sgst_total"`
	IGSTTotal     string `json:"igst_total"`
	CessTotal     string `json:"cess_total"`
	TaxTotal      string `json:"tax_total"`
	RoundOff      string `json:"round_off"`
	GrandTotal    string `json:"grand_total"`
}

// Quote is what a cart would be invoiced at right now. Nothing is saved.
type Quote struct {
	DocKind             string        `json:"doc_kind"`
	InvoiceDate         string        `json:"invoice_date"`
	PricingTaxMode      string        `json:"pricing_tax_mode"`
	PlaceOfSupplyState  string        `json:"place_of_supply_state"`
	InterState          bool          `json:"inter_state"`
	Declaration         string        `json:"declaration"`
	TaxRuleVersion      string        `json:"tax_rule_version"`
	TaxValidationStatus string        `json:"tax_validation_status"`
	Lines               []InvoiceLine `json:"lines"`
	Totals
}

// ───────────────────────────── Computation ─────────────────────────────

type billLine struct {
	variantID     uuid.UUID
	sku, name     string
	unitID        uuid.UUID
	unitCode      string
	qty           decimal.Decimal
	price         pricing.ResolvedLine
	tax           taxes.PreparedLine
	taxable       decimal.Decimal
	cgst, sgst    decimal.Decimal
	igst, cess    decimal.Decimal
	taxTotal      decimal.Decimal
	lineTotal     decimal.Decimal
	unitPrice     decimal.Decimal
	standardPrice decimal.Decimal
	discount      decimal.Decimal
	overridden    bool
}

type bill struct {
	branch   branchInfo
	settings billingSettings
	prep     taxes.Prepared
	lines    []billLine

	subtotal, cgst, sgst, igst, cess, tax, roundOff, total, discount decimal.Decimal
}

type cleanSaleLine struct {
	variantID   uuid.UUID
	qty         decimal.Decimal
	price       *decimal.Decimal // override
	discountAmt *decimal.Decimal
	discountPct *decimal.Decimal
	// snapshot keeps a price taken earlier (an order line, R4); never re-resolved.
	snapshot *PriceSnapshot
}

// buildOpts says how a cart is priced: the channel price lists apply to and
// the pricing date (nil = the branch's business date).
type buildOpts struct {
	branchID   uuid.UUID
	customerID *uuid.UUID
	channel    string
	date       *time.Time
	// deliveryState is set when the supplier moves the goods to the
	// customer (bulk delivery orders): place of supply is where the
	// movement ends (R6), not the branch.
	deliveryState *string
}

// needs reports which special permissions a cart uses.
func cartNeeds(lines []cleanSaleLine) (discount, override bool) {
	for _, l := range lines {
		if l.discountAmt != nil || l.discountPct != nil {
			discount = true
		}
		if l.price != nil {
			override = true
		}
	}
	return
}

// checkCartPerms refuses discounts and price overrides the caller can't give.
func checkCartPerms(ctx context.Context, branchID uuid.UUID, lines []cleanSaleLine) error {
	discount, override := cartNeeds(lines)
	if discount && !allowedIn(ctx, permissions.PosDiscount, branchID) {
		return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You can't give discounts.")
	}
	if override && !allowedIn(ctx, permissions.PosPriceOverride, branchID) {
		return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You can't change selling prices.")
	}
	return nil
}

// validateCart checks the shape of a cart before any database work.
func validateCart(in QuoteInput, f httpx.FieldErrors) []cleanSaleLine {
	if in.BranchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if len(in.Lines) == 0 || len(in.Lines) > maxSaleLines {
		f.Add("lines", fmt.Sprintf("Add 1–%d items.", maxSaleLines))
		return nil
	}
	out := make([]cleanSaleLine, len(in.Lines))
	for i, l := range in.Lines {
		if l.VariantID == uuid.Nil {
			f.Add(fmt.Sprintf("lines[%d].variant_id", i), "Choose an item.")
		}
		q, err := money.Parse(l.Qty, money.Price)
		switch {
		case err != nil:
			f.Add(fmt.Sprintf("lines[%d].qty", i), err.Error())
		case !q.IsPositive():
			f.Add(fmt.Sprintf("lines[%d].qty", i), "Enter a quantity above zero.")
		}
		cl := cleanSaleLine{variantID: l.VariantID, qty: q}
		parse := func(v *string, name string, spec money.Spec) *decimal.Decimal {
			if v == nil {
				return nil
			}
			d, err := money.Parse(*v, spec)
			if err != nil {
				f.Add(fmt.Sprintf("lines[%d].%s", i, name), err.Error())
				return nil
			}
			return &d
		}
		cl.price = parse(l.UnitPrice, "unit_price", money.Price)
		cl.discountAmt = parse(l.DiscountAmount, "discount_amount", cashSpec)
		cl.discountPct = parse(l.DiscountPercent, "discount_percent", money.Rate)
		if l.DiscountAmount != nil && l.DiscountPercent != nil {
			f.Add(fmt.Sprintf("lines[%d].discount_percent", i), "Give the discount as an amount or a percentage, not both.")
		}
		out[i] = cl
	}
	return out
}

// customerFacts checks the buyer of a sale and returns the bill-to snapshot.
type buyer struct {
	name           string
	gstin          *string
	approvalStatus string
}

func loadBuyer(ctx context.Context, tx pgx.Tx, id uuid.UUID) (buyer, error) {
	var (
		b             buyer
		legal, status string
		archived      bool
	)
	err := tx.QueryRow(ctx, `SELECT name, legal_name, gstin, approval_status, status, archived_at IS NOT NULL
		FROM customers WHERE id = $1`, id).Scan(&b.name, &legal, &b.gstin, &b.approvalStatus, &status, &archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, rowops.FieldErr("customer_id", "Customer not found.")
	}
	if err != nil {
		return b, err
	}
	switch {
	case archived:
		return b, rowops.FieldErr("customer_id", "This customer is archived.")
	case status != "active":
		return b, rowops.FieldErr("customer_id", "This customer is inactive.")
	case b.approvalStatus == "rejected":
		return b, rowops.FieldErr("customer_id", "This customer was rejected; you can't sell to them.")
	}
	if legal != "" {
		b.name = legal
	}
	return b, nil
}

// build prices and taxes a cart on the branch's business date, in the
// caller's transaction (R4, R6, A9).
func (s *Service) build(ctx context.Context, tx pgx.Tx, in buildOpts, lines []cleanSaleLine) (bill, error) {
	var b bill
	branch, err := loadBranch(ctx, tx, in.branchID, "branch_id")
	if err != nil {
		return b, err
	}
	if !branch.Active {
		return b, rowops.FieldErr("branch_id", "This branch is inactive or archived.")
	}
	b.branch = branch
	if b.settings, err = loadSettings(ctx, tx); err != nil {
		return b, err
	}

	// Items: active, with their unit's decimals respected.
	ids := make([]uuid.UUID, len(lines))
	for i, l := range lines {
		ids[i] = l.variantID
	}
	type item struct {
		sku, name, unitCode string
		unitID              uuid.UUID
		decimals            int32
		sellable            bool
	}
	items := map[uuid.UUID]item{}
	rows, err := tx.Query(ctx, `SELECT v.id, v.sku, p.name || CASE WHEN v.name <> '' THEN ' — ' || v.name ELSE '' END,
			u.id, u.code, u.decimals_allowed,
			v.archived_at IS NULL AND p.archived_at IS NULL AND v.status = 'active' AND p.status = 'active'
		FROM product_variants v JOIN products p ON p.id = v.product_id JOIN units u ON u.id = p.unit_id
		WHERE v.id = ANY($1)`, ids)
	if err != nil {
		return b, err
	}
	var (
		id uuid.UUID
		it item
	)
	if _, err := pgx.ForEachRow(rows, []any{&id, &it.sku, &it.name, &it.unitID, &it.unitCode, &it.decimals, &it.sellable},
		func() error { items[id] = it; return nil }); err != nil {
		return b, err
	}
	f := httpx.FieldErrors{}
	for i, l := range lines {
		it, ok := items[l.variantID]
		switch {
		case !ok:
			f.Add(fmt.Sprintf("lines[%d].variant_id", i), "Item not found.")
		case !it.sellable:
			f.Add(fmt.Sprintf("lines[%d].variant_id", i), "This item is inactive or archived.")
		case !l.qty.Equal(l.qty.Truncate(it.decimals)):
			if it.decimals == 0 {
				f.Add(fmt.Sprintf("lines[%d].qty", i), "This item is sold in whole units.")
			} else {
				f.Add(fmt.Sprintf("lines[%d].qty", i), fmt.Sprintf("Use at most %d decimals for this unit.", it.decimals))
			}
		}
	}
	if err := f.Err(); err != nil {
		return b, err
	}

	date := branch.Today
	if in.date != nil {
		date = *in.date
	}
	prices, err := s.pricing.ResolveTx(ctx, tx, pricing.ResolveInput{CustomerID: in.customerID, BranchID: in.branchID,
		Channel: in.channel, VariantIDs: ids}, &date)
	if err != nil {
		return b, err
	}
	evalLines := make([]taxes.EvaluateLine, len(lines))
	for i, l := range lines {
		evalLines[i] = taxes.EvaluateLine{Key: fmt.Sprint(i), VariantID: l.variantID, TaxableValue: "0"}
	}
	evalIn := taxes.EvaluateInput{BranchID: in.branchID, CustomerID: in.customerID, Lines: evalLines}
	if in.deliveryState != nil {
		evalIn.SupplierMovesGoods = true
		evalIn.MovementTerminationState = in.deliveryState
		evalIn.DeliveryAddressState = in.deliveryState
	}
	b.prep, err = s.taxes.PrepareTx(ctx, tx, evalIn, date)
	if err != nil {
		return b, err
	}

	d := b.prep.Decision
	b.subtotal, b.cgst, b.sgst, b.igst, b.cess, b.discount = decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
	b.lines = make([]billLine, len(lines))
	for i, l := range lines {
		it := items[l.variantID]
		pl := prices.Lines[i]
		tl := b.prep.Lines[i]
		price := decimal.RequireFromString(pl.UnitPrice)
		overridden := l.price != nil
		switch {
		case l.price != nil:
			price = *l.price
			pl.PriceSource, pl.PriceSourceRefID, pl.PriceSourceOwner = "manual", nil, nil
		case l.snapshot != nil:
			price, overridden = l.snapshot.UnitPrice, l.snapshot.Overridden
			pl.PriceSource, pl.PriceSourceRefID, pl.PriceSourceOwner = l.snapshot.Source, l.snapshot.RefID, nil
			pl.StandardPrice = money.Format(l.snapshot.StandardPrice)
		}
		gross := l.qty.Mul(price).Round(2)
		discount := decimal.Zero
		switch {
		case l.discountAmt != nil:
			discount = *l.discountAmt
		case l.discountPct != nil:
			discount = gross.Mul(*l.discountPct).Div(decimal.NewFromInt(100)).Round(2)
		}
		if discount.GreaterThan(gross) {
			f.Add(fmt.Sprintf("lines[%d].discount_amount", i), fmt.Sprintf("The discount can't exceed the line's %s.", money.Format(gross)))
			continue
		}
		net := gross.Sub(discount)
		taxable := net
		if b.settings.PricingTaxMode == "inclusive" {
			taxable = gst.InclusiveTaxable(d, net, tl.Rate, tl.CessRate)
		}
		lr := gst.LineTax(d, gst.Line{TaxableValue: taxable, Rate: tl.Rate, CessRate: tl.CessRate})
		bl := billLine{variantID: l.variantID, sku: it.sku, name: it.name, unitID: it.unitID, unitCode: it.unitCode,
			qty: l.qty, price: pl, tax: tl, taxable: taxable, unitPrice: price,
			standardPrice: decimal.RequireFromString(pl.StandardPrice), discount: discount, overridden: overridden,
			cgst: decimal.Zero, sgst: decimal.Zero, igst: decimal.Zero, cess: decimal.Zero, taxTotal: lr.TotalTax}
		for _, c := range lr.Components {
			switch c.Kind {
			case "cgst":
				bl.cgst = c.Amount
			case "sgst":
				bl.sgst = c.Amount
			case "igst":
				bl.igst = c.Amount
			case "cess":
				bl.cess = c.Amount
			}
		}
		bl.lineTotal = taxable.Add(bl.taxTotal)
		b.lines[i] = bl
		b.subtotal = b.subtotal.Add(taxable)
		b.cgst, b.sgst, b.igst, b.cess = b.cgst.Add(bl.cgst), b.sgst.Add(bl.sgst), b.igst.Add(bl.igst), b.cess.Add(bl.cess)
		b.discount = b.discount.Add(discount)
	}
	if err := f.Err(); err != nil {
		return b, err
	}
	b.tax = b.cgst.Add(b.sgst).Add(b.igst).Add(b.cess)
	exact := b.subtotal.Add(b.tax)
	b.roundOff = roundOff(exact, b.settings.RoundOffStep)
	b.total = exact.Add(b.roundOff)
	return b, nil
}

func (b bill) quote() Quote {
	q := Quote{
		DocKind: b.prep.Decision.DocKind, InvoiceDate: b.branch.Today.Format(dateLayout),
		PricingTaxMode: b.settings.PricingTaxMode, PlaceOfSupplyState: b.prep.Decision.PlaceOfSupply,
		InterState: b.prep.Decision.InterState, Declaration: b.prep.Decision.Declaration,
		TaxRuleVersion: b.prep.RuleSet.Version, TaxValidationStatus: b.prep.Decision.ValidationStatus,
		Lines: make([]InvoiceLine, len(b.lines)), Totals: b.totals(),
	}
	for i, l := range b.lines {
		q.Lines[i] = InvoiceLine{Position: i, VariantID: l.variantID, SKU: l.sku, Name: l.name, HSNCode: l.tax.HSNCode,
			Unit: UnitRef{ID: l.unitID, Code: l.unitCode}, Qty: money.Format(l.qty), UnitPrice: money.Format(l.unitPrice),
			StandardPrice: money.Format(l.standardPrice), PriceSource: l.price.PriceSource,
			PriceSourceRefID: l.price.PriceSourceRefID, PriceOverridden: l.overridden, Discount: money.Format(l.discount),
			ReturnedQty: "0.00", TaxClassID: l.tax.TaxClassID,
			TaxRate: money.FormatRate(l.tax.Rate), CessRate: money.FormatRate(l.tax.CessRate),
			TaxableValue: money.Format(l.taxable), CGST: money.Format(l.cgst), SGST: money.Format(l.sgst),
			IGST: money.Format(l.igst), Cess: money.Format(l.cess), TaxTotal: money.Format(l.taxTotal),
			LineTotal: money.Format(l.lineTotal)}
	}
	return q
}

func (b bill) totals() Totals {
	return Totals{DiscountTotal: money.Format(b.discount), Subtotal: money.Format(b.subtotal), CGSTTotal: money.Format(b.cgst), SGSTTotal: money.Format(b.sgst),
		IGSTTotal: money.Format(b.igst), CessTotal: money.Format(b.cess), TaxTotal: money.Format(b.tax),
		RoundOff: money.Format(b.roundOff), GrandTotal: money.Format(b.total)}
}

// Quote prices and taxes a cart without saving anything, for the POS to show.
func (s *Service) Quote(ctx context.Context, in QuoteInput) (Quote, error) {
	f := httpx.FieldErrors{}
	lines := validateCart(in, f)
	if err := f.Err(); err != nil {
		return Quote{}, err
	}
	if !allowedIn(ctx, permissions.PosSell, in.BranchID) {
		return Quote{}, errBranchDenied()
	}
	if err := checkCartPerms(ctx, in.BranchID, lines); err != nil {
		return Quote{}, err
	}
	var q Quote
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if in.CustomerID != nil {
			if _, err := loadBuyer(ctx, tx, *in.CustomerID); err != nil {
				return err
			}
		}
		b, err := s.build(ctx, tx, buildOpts{branchID: in.BranchID, customerID: in.CustomerID, channel: "retail"}, lines)
		if err != nil {
			return err
		}
		q = b.quote()
		return nil
	})
	return q, err
}

// ───────────────────────────── Checkout ─────────────────────────────

type cleanPayment struct {
	modeID    uuid.UUID
	amount    decimal.Decimal
	tendered  *decimal.Decimal
	reference string
}

func validatePayments(in []PaymentIn, f httpx.FieldErrors) []cleanPayment {
	if len(in) > maxSalePayments {
		f.Add("payments", fmt.Sprintf("Use at most %d payments.", maxSalePayments))
		return nil
	}
	out := make([]cleanPayment, len(in))
	for i, p := range in {
		field := func(name string) string { return fmt.Sprintf("payments[%d].%s", i, name) }
		if p.PaymentModeID == uuid.Nil {
			f.Add(field("payment_mode_id"), "Choose a payment mode.")
		}
		amt, err := money.Parse(p.Amount, cashSpec)
		switch {
		case err != nil:
			f.Add(field("amount"), err.Error())
		case !amt.IsPositive():
			f.Add(field("amount"), "Enter an amount above zero.")
		}
		cp := cleanPayment{modeID: p.PaymentModeID, amount: amt, reference: strings.TrimSpace(p.Reference)}
		if len([]rune(cp.reference)) > 100 {
			f.Add(field("reference"), "Use at most 100 characters.")
		}
		if p.Tendered != nil {
			t, err := money.Parse(*p.Tendered, cashSpec)
			switch {
			case err != nil:
				f.Add(field("tendered"), err.Error())
			case t.LessThan(amt):
				f.Add(field("tendered"), "The cash handed over can't be less than the amount.")
			default:
				cp.tendered = &t
			}
		}
		out[i] = cp
	}
	return out
}

// Checkout completes a retail sale in one transaction (A3, C2): it issues a
// finalised invoice (numbered gap-free, R2), takes the stock out of the
// branch, records the payments, and puts any unpaid balance on the
// customer's account after checking credit limits (A6). Retries with the
// same Idempotency-Key return the same sale.
func (s *Service) Checkout(ctx context.Context, in CheckoutInput) (InvoiceDetail, error) {
	f := httpx.FieldErrors{}
	lines := validateCart(in.QuoteInput, f)
	pays := validatePayments(in.Payments, f)
	name := strings.TrimSpace(in.CustomerName)
	var phone *string
	if in.CustomerID == nil {
		if len([]rune(name)) > 200 {
			f.Add("customer_name", "Use at most 200 characters.")
		}
		if in.CustomerPhone != nil && strings.TrimSpace(*in.CustomerPhone) != "" {
			p := strings.ReplaceAll(strings.TrimSpace(*in.CustomerPhone), " ", "")
			if !phonePattern.MatchString(p) {
				f.Add("customer_phone", "Enter a phone number of 7–15 digits.")
			}
			phone = &p
		}
	}
	notes := strings.TrimSpace(in.Notes)
	if len([]rune(notes)) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	var expected *decimal.Decimal
	if in.ExpectedTotal != nil {
		e, err := money.Parse(*in.ExpectedTotal, cashSpec)
		if err != nil {
			f.Add("expected_total", err.Error())
		}
		expected = &e
	}
	if err := f.Err(); err != nil {
		return InvoiceDetail{}, err
	}
	if !allowedIn(ctx, permissions.PosSell, in.BranchID) {
		return InvoiceDetail{}, errBranchDenied()
	}
	if err := checkCartPerms(ctx, in.BranchID, lines); err != nil {
		return InvoiceDetail{}, err
	}
	if in.OverrideCreditLimit && !allowedIn(ctx, permissions.CreditOverride, in.BranchID) {
		return InvoiceDetail{}, apperr.New(apperr.KindAuthorization, "FORBIDDEN",
			"You can't sell past a credit limit; ask someone with credit override permission.")
	}

	var out InvoiceDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var (
			buy     buyer
			account receivables.Account
		)
		// The till session comes first: closing it waits for this sale.
		sessionID, err := openSessionID(ctx, tx, in.BranchID)
		if err != nil {
			return err
		}
		if sessionID == nil {
			return errSessionRequired()
		}
		if in.CustomerID != nil {
			var err error
			if buy, err = loadBuyer(ctx, tx, *in.CustomerID); err != nil {
				return err
			}
			// Customer locks come first, before stock and numbering.
			if account, err = receivables.Lock(ctx, tx, *in.CustomerID, "customer_id"); err != nil {
				return err
			}
			name, phone = buy.name, nil
		}
		b, err := s.build(ctx, tx, buildOpts{branchID: in.BranchID, customerID: in.CustomerID, channel: "retail"}, lines)
		if err != nil {
			return err
		}
		if expected != nil && !expected.Equal(b.total) {
			return apperr.Conflict("PRICE_CHANGED", "Prices or tax changed since the total was shown. Review the new total.").
				WithDetails(map[string]any{"expected_total": money.Format(*expected), "grand_total": money.Format(b.total)})
		}

		// Payments.
		modes, err := loadModes(ctx, tx, pays)
		if err != nil {
			return err
		}
		paid := decimal.Zero
		for i, p := range pays {
			m := modes[p.modeID]
			if p.tendered != nil && m.Type != "cash" {
				f.Add(fmt.Sprintf("payments[%d].tendered", i), "Only cash takes a tendered amount.")
			}
			paid = paid.Add(p.amount)
		}
		if err := f.Err(); err != nil {
			return err
		}
		if paid.GreaterThan(b.total) {
			return apperr.Validation("PAYMENT_EXCEEDS_TOTAL", "The payments add up to more than the total; give change instead.").
				WithDetails(map[string]any{"grand_total": money.Format(b.total), "paid": money.Format(paid)})
		}
		due := b.total.Sub(paid)
		if due.IsPositive() {
			switch {
			case in.CustomerID == nil:
				return apperr.Validation("PAYMENT_INCOMPLETE", "Take the full amount, or choose a customer to sell on account.").
					WithDetails(map[string]any{"grand_total": money.Format(b.total), "paid": money.Format(paid)})
			case buy.approvalStatus != "approved":
				return apperr.Validation("CUSTOMER_NOT_APPROVED", "Only approved customers can buy on account. Take the full amount.")
			}
			if err := account.CheckCredit(due); err != nil && !in.OverrideCreditLimit {
				return err
			}
		}

		invoiceID := uuid.Must(uuid.NewV7())
		// Stock leaves the branch at checkout (C2).
		moves := saleMovements(b, in.BranchID)
		if err := inventory.Post(ctx, tx, inventory.Source{Type: "invoice", ID: invoiceID}, moves,
			inventory.PostOptions{AllowNegative: in.AllowNegativeStock}); err != nil {
			return err
		}
		number, err := numbering.Next(ctx, tx, t.TenantID, b.prep.Supplier.BusinessEntityID, b.prep.Decision.DocKind, b.branch.Today)
		if err != nil {
			return err
		}
		var dueDate *time.Time
		if in.CustomerID != nil {
			d := b.branch.Today
			if days := account.EffectiveCreditDays(); days != nil {
				d = d.AddDate(0, 0, *days)
			}
			dueDate = &d
		}
		if err := insertInvoice(ctx, tx, invoiceID, number, b, in, name, phone, buy.gstin, dueDate, paid, notes, *sessionID); err != nil {
			return err
		}

		entries := []receivables.Entry{}
		if in.CustomerID != nil && b.total.IsPositive() {
			entries = append(entries, receivables.Entry{CustomerID: *in.CustomerID, BranchID: in.BranchID, Date: b.branch.Today,
				DocType: receivables.DocInvoice, DocID: invoiceID, DocNumber: number, Debit: b.total, Credit: decimal.Zero})
		}
		for _, p := range pays {
			payID := uuid.Must(uuid.NewV7())
			if _, err := tx.Exec(ctx, `INSERT INTO payments (id, tenant_id, source, business_entity_id, branch_id, customer_id,
					payment_mode_id, amount, tendered, received_on, reference, unallocated_amount, created_by, pos_session_id)
				VALUES ($1, $2, 'pos_sale', $3, $4, $5, $6, $7, $8, $9, $10, 0, $11, $12)`,
				payID, t.TenantID, b.prep.Supplier.BusinessEntityID, in.BranchID, in.CustomerID, p.modeID, p.amount,
				p.tendered, b.branch.Today, p.reference, t.UserID, *sessionID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO payment_allocations (id, tenant_id, payment_id, invoice_id, amount, created_by)
				VALUES ($1, $2, $3, $4, $5, $6)`, uuid.Must(uuid.NewV7()), t.TenantID, payID, invoiceID, p.amount, t.UserID); err != nil {
				return err
			}
			if in.CustomerID != nil {
				entries = append(entries, receivables.Entry{CustomerID: *in.CustomerID, BranchID: in.BranchID,
					Date: b.branch.Today, DocType: receivables.DocPayment, DocID: payID, DocNumber: number,
					Debit: decimal.Zero, Credit: p.amount})
			}
		}
		if err := rowops.CheckOpenPeriod(ctx, tx, b.branch.Today); err != nil {
			return err
		}
		if err := receivables.Post(ctx, tx, entries); err != nil {
			return err
		}

		out, err = loadInvoice(ctx, tx, invoiceID)
		if err != nil {
			return err
		}
		auditAfter := map[string]any{"number": number, "grand_total": out.GrandTotal, "amount_paid": out.AmountPaid,
			"customer_id": in.CustomerID, "lines": len(b.lines), "discount_total": out.DiscountTotal,
			"pos_session_id": sessionID}
		overridden := []string{}
		for _, l := range b.lines {
			if l.overridden {
				overridden = append(overridden, l.sku)
			}
		}
		if len(overridden) > 0 {
			auditAfter["price_overridden"] = overridden
		}
		if due.IsPositive() && in.OverrideCreditLimit {
			auditAfter["credit_limit_overridden"] = account.CheckCredit(due) != nil
		}
		return rowops.Record(ctx, tx, "pos.sale_completed", "invoice", invoiceID, nil, auditAfter)
	})
	return out, err
}

// saleMovements takes each item's total quantity out of the branch.
func saleMovements(b bill, branchID uuid.UUID) []inventory.Movement {
	qty := map[uuid.UUID]decimal.Decimal{}
	order := []uuid.UUID{}
	for _, l := range b.lines {
		if _, ok := qty[l.variantID]; !ok {
			order = append(order, l.variantID)
			qty[l.variantID] = decimal.Zero
		}
		qty[l.variantID] = qty[l.variantID].Add(l.qty)
	}
	moves := make([]inventory.Movement, len(order))
	for i, v := range order {
		moves[i] = inventory.Movement{BranchID: branchID, VariantID: v, Qty: qty[v].Neg(), Type: inventory.MoveSale}
	}
	return moves
}

func loadModes(ctx context.Context, tx pgx.Tx, pays []cleanPayment) (map[uuid.UUID]PaymentMode, error) {
	ids := make([]uuid.UUID, 0, len(pays))
	for _, p := range pays {
		if !slices.Contains(ids, p.modeID) {
			ids = append(ids, p.modeID)
		}
	}
	out := map[uuid.UUID]PaymentMode{}
	rows, err := tx.Query(ctx, `SELECT `+modeColumns+` FROM payment_modes WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	modes, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (PaymentMode, error) { return scanMode(r) })
	if err != nil {
		return nil, err
	}
	for _, m := range modes {
		out[m.ID] = m
	}
	f := httpx.FieldErrors{}
	for i, p := range pays {
		m, ok := out[p.modeID]
		switch {
		case !ok:
			f.Add(fmt.Sprintf("payments[%d].payment_mode_id", i), "Payment mode not found.")
		case !m.Active:
			f.Add(fmt.Sprintf("payments[%d].payment_mode_id", i), "This payment mode is switched off.")
		}
	}
	return out, f.Err()
}

func insertInvoice(ctx context.Context, tx pgx.Tx, id uuid.UUID, number string, b bill, in CheckoutInput,
	name string, phone, gstin *string, dueDate *time.Time, paid decimal.Decimal, notes string, sessionID uuid.UUID) error {
	t := rowops.Tenancy(ctx)
	factsJSON, err := json.Marshal(b.prep.Facts)
	if err != nil {
		return err
	}
	d := b.prep.Decision
	var counter *string
	if in.SendToCounter {
		c := "preparing"
		counter = &c
	}
	rows := d.Rows
	if rows == nil {
		rows = []string{}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO invoices (id, tenant_id, doc_kind, channel, number, business_entity_id, branch_id,
			customer_id, customer_name, customer_phone, customer_gstin, invoice_date, due_date,
			supplier_gstin, supplier_state, supplier_regime, place_of_supply_state, inter_state,
			tax_rule_version, tax_rule_rows, tax_validation_status, tax_context, declaration, pricing_tax_mode,
			subtotal, cgst_total, sgst_total, igst_total, cess_total, tax_total, round_off, grand_total,
			amount_paid, payment_status, status, notes, created_by, finalised_by, finalised_at,
			pos_session_id, discount_total, counter_status, counter_updated_at)
		VALUES ($1, $2, $3, 'retail', $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21,
			$22, $23, $24, $25, $26, $27, $28, $29, $30, $31, $32, $33, 'finalised', $34, $35, $35, now(),
			$36, $37, $38, CASE WHEN $38::text IS NULL THEN NULL ELSE now() END)`,
		id, t.TenantID, d.DocKind, number, b.prep.Supplier.BusinessEntityID, in.BranchID,
		in.CustomerID, name, phone, gstin, b.branch.Today, dueDate,
		b.prep.Supplier.GSTIN, b.prep.Supplier.StateCode, b.prep.Supplier.Regime, d.PlaceOfSupply, d.InterState,
		b.prep.RuleSet.Version, rows, d.ValidationStatus, factsJSON, d.Declaration, b.settings.PricingTaxMode,
		b.subtotal, b.cgst, b.sgst, b.igst, b.cess, b.tax, b.roundOff, b.total,
		paid, paymentStatus(b.total, paid), notes, t.UserID, sessionID, b.discount, counter); err != nil {
		return err
	}
	for i, l := range b.lines {
		if _, err := tx.Exec(ctx, `INSERT INTO invoice_items (id, tenant_id, invoice_id, position, variant_id, sku, name,
				hsn_code, unit_id, unit_code, qty, unit_price, standard_price, price_source, price_source_ref_id,
				tax_class_id, tax_rate, cess_rate, taxable_value, cgst, sgst, igst, cess, tax_total, line_total,
				discount, price_overridden)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
				$23, $24, $25, $26, $27)`,
			uuid.Must(uuid.NewV7()), t.TenantID, id, i, l.variantID, l.sku, l.name, l.tax.HSNCode, l.unitID, l.unitCode,
			l.qty, l.unitPrice, l.standardPrice, l.price.PriceSource, l.price.PriceSourceRefID,
			l.tax.TaxClassID, l.tax.Rate, l.tax.CessRate, l.taxable, l.cgst, l.sgst, l.igst, l.cess, l.taxTotal,
			l.lineTotal, l.discount, l.overridden); err != nil {
			return err
		}
	}
	return nil
}
