package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const maxLines = 200

var (
	phonePattern = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	maxQty       = decimal.NewFromInt(1_000_000_000)
	cashSpec     = money.Spec{MaxScale: 2}
)

// LineInput is one order line as the client wants it. A line with an id
// keeps its stored price (R4) on a confirmed order; drafts are re-priced on
// every save except for manual prices. unit_price sets a manual price;
// reset_price drops one.
type LineInput struct {
	ID              *uuid.UUID `json:"id"`
	VariantID       uuid.UUID  `json:"variant_id"`
	Qty             string     `json:"qty"`
	UnitPrice       *string    `json:"unit_price"`
	ResetPrice      bool       `json:"reset_price"`
	DiscountAmount  *string    `json:"discount_amount"`
	DiscountPercent *string    `json:"discount_percent"`
}

// OrderInput creates a draft.
type OrderInput struct {
	OrderTypeID     uuid.UUID   `json:"order_type_id"`
	BranchID        uuid.UUID   `json:"branch_id"`
	CustomerID      *uuid.UUID  `json:"customer_id"`
	CustomerName    string      `json:"customer_name"`
	CustomerPhone   *string     `json:"customer_phone"`
	ShipToAddressID *uuid.UUID  `json:"ship_to_address_id"`
	RequiredByAt    *time.Time  `json:"required_by_at"`
	Notes           string      `json:"notes"`
	Lines           []LineInput `json:"lines"`
}

// OrderPatch edits an order. Type, branch and customer change only on drafts.
// Absent fields are kept.
type OrderPatch struct {
	OrderTypeID     httpx.Optional[uuid.UUID]   `json:"order_type_id"`
	BranchID        httpx.Optional[uuid.UUID]   `json:"branch_id"`
	CustomerID      httpx.Optional[uuid.UUID]   `json:"customer_id"`
	CustomerName    httpx.Optional[string]      `json:"customer_name"`
	CustomerPhone   httpx.Optional[string]      `json:"customer_phone"`
	ShipToAddressID httpx.Optional[uuid.UUID]   `json:"ship_to_address_id"`
	RequiredByAt    httpx.Optional[time.Time]   `json:"required_by_at"`
	Notes           httpx.Optional[string]      `json:"notes"`
	Lines           httpx.Optional[[]LineInput] `json:"lines"`
	// OverrideCreditLimit lets a larger confirmed order go past a credit limit
	// (needs billing.credit.override).
	OverrideCreditLimit bool `json:"override_credit_limit"`
	Version             *int `json:"version"`
}

// state is an order's editable fields after merging a create or a patch.
type state struct {
	typeID        uuid.UUID
	branchID      uuid.UUID
	customerID    *uuid.UUID
	customerName  string
	customerPhone *string
	shipTo        *Address
	shipToID      *uuid.UUID // a newly chosen address to snapshot
	requiredBy    *time.Time
	notes         string
	quotationID   *uuid.UUID
	lines         []LineInput
}

type parsedLine struct {
	in       LineInput
	qty      decimal.Decimal
	price    *decimal.Decimal
	discAmt  *decimal.Decimal
	discPct  *decimal.Decimal
	existing *snapshotLine
}

type snapshotLine struct {
	id               uuid.UUID
	variantID        uuid.UUID
	unitPrice        string
	standardPrice    string
	priceSource      string
	priceSourceRefID *uuid.UUID
	priceOverridden  bool
	discountPercent  *string
	discount         string
}

func orderSnapshots(lines []Line) []snapshotLine {
	out := make([]snapshotLine, len(lines))
	for i, l := range lines {
		out[i] = snapshotLine{
			id: l.ID, variantID: l.VariantID, unitPrice: l.UnitPrice, standardPrice: l.StandardPrice,
			priceSource: l.PriceSource, priceSourceRefID: l.PriceSourceRefID, priceOverridden: l.PriceOverridden,
			discountPercent: l.DiscountPercent, discount: l.Discount,
		}
	}
	return out
}

func validateState(st *state, f httpx.FieldErrors) []parsedLine {
	return validateBody(st, true, f)
}

func validateBody(st *state, requireType bool, f httpx.FieldErrors) []parsedLine {
	if requireType && st.typeID == uuid.Nil {
		f.Add("order_type_id", "Choose an order type.")
	}
	if st.branchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	st.customerName = strings.TrimSpace(st.customerName)
	if len([]rune(st.customerName)) > 200 {
		f.Add("customer_name", "Use at most 200 characters.")
	}
	if st.customerPhone != nil {
		p := strings.ReplaceAll(strings.TrimSpace(*st.customerPhone), " ", "")
		switch {
		case p == "":
			st.customerPhone = nil
		case !phonePattern.MatchString(p):
			f.Add("customer_phone", "Enter a phone number of 7–15 digits.")
		default:
			st.customerPhone = &p
		}
	}
	st.notes = strings.TrimSpace(st.notes)
	if len([]rune(st.notes)) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	if len(st.lines) == 0 || len(st.lines) > maxLines {
		f.Add("lines", fmt.Sprintf("Add 1–%d items.", maxLines))
		return nil
	}
	out := make([]parsedLine, len(st.lines))
	seenIDs := map[uuid.UUID]bool{}
	for i, l := range st.lines {
		field := func(name string) string { return fmt.Sprintf("lines[%d].%s", i, name) }
		if l.VariantID == uuid.Nil {
			f.Add(field("variant_id"), "Choose an item.")
		}
		if l.ID != nil {
			if seenIDs[*l.ID] {
				f.Add(field("id"), "This line is listed twice.")
			}
			seenIDs[*l.ID] = true
		}
		q, err := money.Parse(l.Qty, money.Spec{MaxScale: 4, Max: &maxQty})
		switch {
		case err != nil:
			f.Add(field("qty"), err.Error())
		case !q.IsPositive():
			f.Add(field("qty"), "Enter a quantity above zero.")
		}
		p := parsedLine{in: l, qty: q}
		parse := func(v *string, name string, spec money.Spec) *decimal.Decimal {
			if v == nil {
				return nil
			}
			d, err := money.Parse(*v, spec)
			if err != nil {
				f.Add(field(name), err.Error())
				return nil
			}
			return &d
		}
		p.price = parse(l.UnitPrice, "unit_price", money.Price)
		p.discAmt = parse(l.DiscountAmount, "discount_amount", cashSpec)
		p.discPct = parse(l.DiscountPercent, "discount_percent", money.Rate)
		if p.discAmt != nil && p.discAmt.IsZero() {
			p.discAmt = nil
		}
		if p.discPct != nil && p.discPct.IsZero() {
			p.discPct = nil
		}
		if p.discAmt != nil && p.discPct != nil {
			f.Add(field("discount_percent"), "Give the discount as an amount or a percentage, not both.")
		}
		if l.ResetPrice && l.UnitPrice != nil {
			f.Add(field("unit_price"), "Give a price or reset it, not both.")
		}
		out[i] = p
	}
	return out
}

// buyer is a customer's bill-to snapshot.
type buyer struct {
	name     string
	approval string
}

func loadBuyer(ctx context.Context, tx pgx.Tx, id uuid.UUID) (buyer, error) {
	var (
		b             buyer
		legal, status string
		archived      bool
	)
	err := tx.QueryRow(ctx, `SELECT name, legal_name, approval_status, status, archived_at IS NOT NULL
		FROM customers WHERE id = $1`, id).Scan(&b.name, &legal, &b.approval, &status, &archived)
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
	case b.approval == "rejected":
		return b, rowops.FieldErr("customer_id", "This customer was rejected; you can't take orders from them.")
	}
	if legal != "" {
		b.name = legal
	}
	return b, nil
}

func loadShipTo(ctx context.Context, tx pgx.Tx, customerID, addressID uuid.UUID) (*Address, error) {
	a := Address{AddressID: addressID}
	var owner uuid.UUID
	err := tx.QueryRow(ctx, `SELECT customer_id, label, line1, line2, city, state, state_code, postal_code, country
		FROM customer_addresses WHERE id = $1`, addressID).Scan(&owner, &a.Label, &a.Line1, &a.Line2, &a.City, &a.State,
		&a.StateCode, &a.PostalCode, &a.Country)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && owner != customerID) {
		return nil, rowops.FieldErr("ship_to_address_id", "Choose one of the customer's addresses.")
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func loadType(ctx context.Context, tx pgx.Tx, id uuid.UUID) (OrderType, error) {
	t, err := scanType(tx.QueryRow(ctx, `SELECT `+typeColumns+` FROM order_types WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return t, rowops.FieldErr("order_type_id", "Order type not found.")
	}
	return t, err
}

func sameDec(a *decimal.Decimal, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(decimal.RequireFromString(*b))
}

// priceLines prices st.lines for an order (draft: live prices unless
// converted from a quotation; otherwise stored ones), checking who may
// discount or change prices. date nil means the branch's business date.
func (s *Service) priceLines(ctx context.Context, tx pgx.Tx, st state, parsed []parsedLine, existing *Order,
	date *time.Time) (billing.PricedCart, error) {
	var existingLines []snapshotLine
	keepSnapshots := false
	if existing != nil {
		existingLines = orderSnapshots(existing.Lines)
		keepSnapshots = existing.Status != StatusDraft || existing.QuotationID != nil
	}
	ot, err := loadType(ctx, tx, st.typeID)
	if err != nil {
		return billing.PricedCart{}, err
	}
	var deliveryState *string
	if ot.RequiresDelivery && st.shipTo != nil && st.shipTo.StateCode != nil && *st.shipTo.StateCode != "" {
		deliveryState = st.shipTo.StateCode
	}
	return s.priceCartLines(ctx, tx, st.branchID, st.customerID, deliveryState, parsed, existingLines, keepSnapshots, date)
}

func (s *Service) priceCartLines(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, customerID *uuid.UUID,
	deliveryState *string, parsed []parsedLine, existingLines []snapshotLine, keepSnapshots bool, date *time.Time) (billing.PricedCart, error) {
	byID := map[uuid.UUID]*snapshotLine{}
	for i := range existingLines {
		byID[existingLines[i].id] = &existingLines[i]
	}
	f := httpx.FieldErrors{}
	needDiscount, needOverride := false, false
	lines := make([]billing.CartLine, len(parsed))
	for i := range parsed {
		p := &parsed[i]
		if p.in.ID != nil {
			ex, ok := byID[*p.in.ID]
			switch {
			case !ok:
				f.Add(fmt.Sprintf("lines[%d].id", i), "This line isn't on the document.")
				continue
			case ex.variantID != p.in.VariantID:
				f.Add(fmt.Sprintf("lines[%d].variant_id", i), "To change the item, remove the line and add a new one.")
				continue
			}
			p.existing = ex
		}
		cl := billing.CartLine{VariantID: p.in.VariantID, Qty: p.qty, DiscountAmount: p.discAmt, DiscountPercent: p.discPct}
		ex := p.existing
		if ex != nil && !p.in.ResetPrice && (ex.priceOverridden || keepSnapshots) {
			cl.Snapshot = &billing.PriceSnapshot{UnitPrice: decimal.RequireFromString(ex.unitPrice),
				StandardPrice: decimal.RequireFromString(ex.standardPrice), Source: ex.priceSource,
				RefID: ex.priceSourceRefID, Overridden: ex.priceOverridden}
		}
		if p.price != nil {
			unchanged := ex != nil && p.price.Equal(decimal.RequireFromString(ex.unitPrice)) && (ex.priceOverridden || keepSnapshots)
			if !unchanged {
				cl.UnitPrice, cl.Snapshot = p.price, nil
				needOverride = true
			}
		}
		if p.discAmt != nil || p.discPct != nil {
			switch {
			case ex == nil:
				needDiscount = true
			case p.discPct != nil:
				needDiscount = needDiscount || !sameDec(p.discPct, ex.discountPercent)
			default:
				needDiscount = needDiscount || ex.discountPercent != nil || !p.discAmt.Equal(decimal.RequireFromString(ex.discount))
			}
		}
		lines[i] = cl
	}
	if err := f.Err(); err != nil {
		return billing.PricedCart{}, err
	}
	if needDiscount && !allowedIn(ctx, permissions.OrderDiscount, branchID) {
		return billing.PricedCart{}, errForbidden("You can't give discounts on orders.")
	}
	if needOverride && !allowedIn(ctx, permissions.OrderPriceOverride, branchID) {
		return billing.PricedCart{}, errForbidden("You can't change prices on orders.")
	}
	return s.billing.PriceCartTx(ctx, tx, billing.CartInput{BranchID: branchID, CustomerID: customerID,
		Channel: "bulk", Date: date, DeliveryState: deliveryState, Lines: lines})
}

// writeOrder stores the header and lines of a priced order: lines with an id
// are updated in place (their reservations follow them), new lines are
// inserted, and lines no longer listed are deleted.
func writeOrder(ctx context.Context, tx pgx.Tx, id uuid.UUID, create bool, st state, parsed []parsedLine,
	priced billing.PricedCart, existing *Order) error {
	t := rowops.Tenancy(ctx)
	var ship []byte
	if st.shipTo != nil {
		var err error
		if ship, err = json.Marshal(st.shipTo); err != nil {
			return err
		}
	}
	q := priced.Quote
	date := priced.BranchToday
	if existing != nil && existing.Status != StatusDraft {
		d, err := time.Parse(dateLayout, existing.OrderDate)
		if err != nil {
			return err
		}
		date = d
	}
	if create {
		if _, err := tx.Exec(ctx, `INSERT INTO orders (id, tenant_id, order_type_id, branch_id, business_entity_id,
				customer_id, customer_name, customer_phone, ship_to, order_date, required_by_at, doc_kind,
				place_of_supply_state, inter_state, pricing_tax_mode, tax_rule_version, discount_total, subtotal,
				cgst_total, sgst_total, igst_total, cess_total, tax_total, round_off, grand_total, notes, quotation_id, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
				$23, $24, $25, $26, $27, $28)`,
			id, t.TenantID, st.typeID, st.branchID, priced.BusinessEntityID, st.customerID, st.customerName,
			st.customerPhone, ship, date, st.requiredBy, q.DocKind, q.PlaceOfSupplyState, q.InterState,
			q.PricingTaxMode, q.TaxRuleVersion, q.DiscountTotal, q.Subtotal, q.CGSTTotal, q.SGSTTotal, q.IGSTTotal,
			q.CessTotal, q.TaxTotal, q.RoundOff, q.GrandTotal, st.notes, st.quotationID, t.UserID); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE orders SET order_type_id = $2, branch_id = $3, business_entity_id = $4,
				customer_id = $5, customer_name = $6, customer_phone = $7, ship_to = $8, order_date = $9,
				required_by_at = $10, doc_kind = $11, place_of_supply_state = $12, inter_state = $13,
				pricing_tax_mode = $14, tax_rule_version = $15, discount_total = $16, subtotal = $17, cgst_total = $18,
				sgst_total = $19, igst_total = $20, cess_total = $21, tax_total = $22, round_off = $23,
				grand_total = $24, notes = $25, version = version + 1
			WHERE id = $1`,
			id, st.typeID, st.branchID, priced.BusinessEntityID, st.customerID, st.customerName, st.customerPhone, ship,
			date, st.requiredBy, q.DocKind, q.PlaceOfSupplyState, q.InterState, q.PricingTaxMode, q.TaxRuleVersion,
			q.DiscountTotal, q.Subtotal, q.CGSTTotal, q.SGSTTotal, q.IGSTTotal, q.CessTotal, q.TaxTotal, q.RoundOff,
			q.GrandTotal, st.notes); err != nil {
			return err
		}
	}

	keep := map[uuid.UUID]bool{}
	for _, p := range parsed {
		if p.existing != nil {
			keep[p.existing.id] = true
		}
	}
	if existing != nil {
		for _, l := range existing.Lines {
			if keep[l.ID] {
				continue
			}
			if !isZero(l.DispatchedQty) || !isZero(l.InvoicedQty) {
				return apperr.Conflict("LINE_IN_USE", fmt.Sprintf("%s has been dispatched or invoiced, so it can't be removed.", l.SKU))
			}
			if _, err := tx.Exec(ctx, `DELETE FROM order_items WHERE id = $1`, l.ID); err != nil {
				return err
			}
		}
	}
	for i, p := range parsed {
		pl := q.Lines[i]
		ctxJSON, err := json.Marshal(map[string]any{"date": date.Format(dateLayout), "customer_id": st.customerID,
			"branch_id": st.branchID, "channel": "bulk", "unit_id": pl.Unit.ID})
		if err != nil {
			return err
		}
		var pct *decimal.Decimal
		if p.discPct != nil {
			pct = p.discPct
		}
		args := []any{i, pl.VariantID, pl.SKU, pl.Name, pl.HSNCode, pl.Unit.ID, pl.Unit.Code, pl.Qty, pl.UnitPrice,
			pl.StandardPrice, pl.PriceSource, pl.PriceSourceRefID, pl.PriceOverridden, pct, pl.Discount, ctxJSON,
			pl.TaxClassID, pl.TaxRate, pl.CessRate, pl.TaxableValue, pl.CGST, pl.SGST, pl.IGST, pl.Cess, pl.TaxTotal,
			pl.LineTotal}
		if !create && p.existing != nil {
			if existing != nil {
				for _, el := range existing.Lines {
					if el.ID == p.existing.id && decimal.RequireFromString(el.DispatchedQty).GreaterThan(p.qty) {
						return rowops.FieldErr(fmt.Sprintf("lines[%d].qty", i), "This is less than what was already dispatched.")
					}
				}
			}
			if _, err := tx.Exec(ctx, `UPDATE order_items SET position = $2, variant_id = $3, sku = $4, name = $5,
					hsn_code = $6, unit_id = $7, unit_code = $8, qty = $9, unit_price = $10, standard_price = $11,
					price_source = $12, price_source_ref_id = $13, price_overridden = $14, discount_percent = $15,
					discount = $16, pricing_context = $17, tax_class_id = $18, tax_rate = $19, cess_rate = $20,
					taxable_value = $21, cgst = $22, sgst = $23, igst = $24, cess = $25, tax_total = $26, line_total = $27
				WHERE id = $1`, append([]any{p.existing.id}, args...)...); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO order_items (id, tenant_id, order_id, position, variant_id, sku, name,
				hsn_code, unit_id, unit_code, qty, unit_price, standard_price, price_source, price_source_ref_id,
				price_overridden, discount_percent, discount, pricing_context, tax_class_id, tax_rate, cess_rate,
				taxable_value, cgst, sgst, igst, cess, tax_total, line_total)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
				$23, $24, $25, $26, $27, $28, $29)`,
			append([]any{uuid.Must(uuid.NewV7()), t.TenantID, id}, args...)...); err != nil {
			return err
		}
	}
	return nil
}

// resolveParty fills the bill-to snapshot and the delivery address.
func resolveParty(ctx context.Context, tx pgx.Tx, st *state) error {
	if st.customerID != nil {
		b, err := loadBuyer(ctx, tx, *st.customerID)
		if err != nil {
			return err
		}
		st.customerName, st.customerPhone = b.name, nil
	}
	if st.shipToID != nil {
		if st.customerID == nil {
			return rowops.FieldErr("ship_to_address_id", "Choose a customer first.")
		}
		a, err := loadShipTo(ctx, tx, *st.customerID, *st.shipToID)
		if err != nil {
			return err
		}
		st.shipTo = a
	}
	return nil
}

func checkBranch(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT status = 'active' AND archived_at IS NULL FROM branches WHERE id = $1`, branchID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return rowops.FieldErr("branch_id", "Branch not found.")
	}
	if err != nil {
		return err
	}
	if !active {
		return rowops.FieldErr("branch_id", "This branch is inactive or archived.")
	}
	return nil
}

// CreateOrder saves a draft priced at today's prices.
func (s *Service) CreateOrder(ctx context.Context, in OrderInput) (Order, error) {
	st := state{typeID: in.OrderTypeID, branchID: in.BranchID, customerID: in.CustomerID, customerName: in.CustomerName,
		customerPhone: in.CustomerPhone, shipToID: in.ShipToAddressID, requiredBy: in.RequiredByAt, notes: in.Notes,
		lines: in.Lines}
	f := httpx.FieldErrors{}
	parsed := validateState(&st, f)
	if err := f.Err(); err != nil {
		return Order{}, err
	}
	if !allowedIn(ctx, permissions.OrderManage, st.branchID) {
		return Order{}, errBranchDenied()
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkBranch(ctx, tx, st.branchID); err != nil {
			return err
		}
		ot, err := loadType(ctx, tx, st.typeID)
		if err != nil {
			return err
		}
		if !ot.Active {
			return rowops.FieldErr("order_type_id", "This order type is switched off.")
		}
		if err := resolveParty(ctx, tx, &st); err != nil {
			return err
		}
		priced, err := s.priceLines(ctx, tx, st, parsed, nil, nil)
		if err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		if err := writeOrder(ctx, tx, id, true, st, parsed, priced, nil); err != nil {
			return err
		}
		if err := recordStatus(ctx, tx, id, nil, StatusDraft, ""); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.created", "order", id, nil, map[string]any{"branch_id": st.branchID,
			"customer_id": st.customerID, "grand_total": out.GrandTotal, "lines": len(out.Lines)})
	})
	return out, err
}

// existingState turns an order back into editable fields.
func existingState(o Order) state {
	st := state{typeID: o.Type.ID, branchID: o.Branch.ID, customerName: o.CustomerName, customerPhone: o.CustomerPhone,
		shipTo: o.ShipTo, requiredBy: o.RequiredByAt, notes: o.Notes}
	if o.Customer != nil {
		id := o.Customer.ID
		st.customerID = &id
	}
	st.lines = make([]LineInput, len(o.Lines))
	for i, l := range o.Lines {
		id := l.ID
		li := LineInput{ID: &id, VariantID: l.VariantID, Qty: l.Qty}
		switch {
		case l.DiscountPercent != nil:
			p := *l.DiscountPercent
			li.DiscountPercent = &p
		case !isZero(l.Discount):
			d := l.Discount
			li.DiscountAmount = &d
		}
		st.lines[i] = li
	}
	return st
}

// UpdateOrder edits a draft, or the lines, dates and notes of a confirmed
// order that has nothing dispatched or invoiced yet. A confirmed order keeps
// its stored prices (R4); its reservations follow the new quantities (R1).
func (s *Service) UpdateOrder(ctx context.Context, id uuid.UUID, in OrderPatch) (Order, error) {
	if in.Version == nil {
		return Order{}, rowops.FieldErr("version", "Send the version you edited.")
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := loadOrder(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canView(ctx, before) {
			return errNotFound()
		}
		if !allowedIn(ctx, permissions.OrderManage, before.Branch.ID) {
			return errBranchDenied()
		}
		if before.Version != *in.Version {
			return rowops.ErrVersion()
		}
		draft := before.Status == StatusDraft
		if !draft && !open(before.Status) {
			return errStatus(before, "edited")
		}
		if !draft && (before.InvoiceStatus != "none" || before.SupplyStatus != "not_supplied") {
			return apperr.Conflict("ORDER_LOCKED", "This order has been dispatched or invoiced, so it can't be edited.")
		}
		st := existingState(before)
		f := httpx.FieldErrors{}
		if !draft {
			for name, set := range map[string]bool{"order_type_id": in.OrderTypeID.Set, "branch_id": in.BranchID.Set,
				"customer_id": in.CustomerID.Set} {
				if set {
					f.Add(name, "This can only be changed while the order is a draft.")
				}
			}
		}
		if v := in.OrderTypeID.Ptr(); in.OrderTypeID.Set && v != nil {
			st.typeID = *v
		}
		if in.OrderTypeID.Set && in.OrderTypeID.Ptr() == nil {
			f.Add("order_type_id", "Choose an order type.")
		}
		if v := in.BranchID.Ptr(); in.BranchID.Set && v != nil {
			st.branchID = *v
		}
		if in.BranchID.Set && in.BranchID.Ptr() == nil {
			f.Add("branch_id", "Choose a branch.")
		}
		customerChanged := false
		if in.CustomerID.Set {
			customerChanged = !sameID(in.CustomerID.Ptr(), st.customerID)
			st.customerID = in.CustomerID.Ptr()
			if customerChanged {
				st.shipTo = nil
				if st.customerID == nil {
					st.customerName, st.customerPhone = "", nil
				}
			}
		}
		if v := in.CustomerName.Ptr(); in.CustomerName.Set && st.customerID == nil {
			st.customerName = ""
			if v != nil {
				st.customerName = *v
			}
		}
		if in.CustomerPhone.Set && st.customerID == nil {
			st.customerPhone = in.CustomerPhone.Ptr()
		}
		if in.ShipToAddressID.Set {
			st.shipTo, st.shipToID = nil, in.ShipToAddressID.Ptr()
		}
		if in.RequiredByAt.Set {
			st.requiredBy = in.RequiredByAt.Ptr()
		}
		if v := in.Notes.Ptr(); in.Notes.Set {
			st.notes = ""
			if v != nil {
				st.notes = *v
			}
		}
		if v := in.Lines.Ptr(); in.Lines.Set && v != nil {
			st.lines = *v
		}
		parsed := validateState(&st, f)
		if err := f.Err(); err != nil {
			return err
		}
		if st.branchID != before.Branch.ID {
			if !allowedIn(ctx, permissions.OrderManage, st.branchID) {
				return errBranchDenied()
			}
			if err := checkBranch(ctx, tx, st.branchID); err != nil {
				return err
			}
		}
		if st.typeID != before.Type.ID {
			ot, err := loadType(ctx, tx, st.typeID)
			if err != nil {
				return err
			}
			if !ot.Active {
				return rowops.FieldErr("order_type_id", "This order type is switched off.")
			}
		}
		if customerChanged || st.shipToID != nil {
			if err := resolveParty(ctx, tx, &st); err != nil {
				return err
			}
		}
		var date *time.Time
		if !draft {
			d, err := time.Parse(dateLayout, before.OrderDate)
			if err != nil {
				return err
			}
			date = &d
		}
		priced, err := s.priceLines(ctx, tx, st, parsed, &before, date)
		if err != nil {
			return err
		}
		if !draft && st.customerID != nil && priced.Total.GreaterThan(decimal.RequireFromString(before.GrandTotal)) {
			if err := checkCredit(ctx, tx, id, *st.customerID, before.Branch.ID, priced.Total, in.OverrideCreditLimit); err != nil {
				return err
			}
		}
		if err := writeOrder(ctx, tx, id, false, st, parsed, priced, &before); err != nil {
			return err
		}
		if !draft {
			if err := syncReservations(ctx, tx, id); err != nil {
				return err
			}
		}
		if out, err = loadOrder(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.updated", "order", id,
			map[string]any{"grand_total": before.GrandTotal, "lines": len(before.Lines), "required_by_at": before.RequiredByAt},
			map[string]any{"grand_total": out.GrandTotal, "lines": len(out.Lines), "required_by_at": out.RequiredByAt})
	})
	return out, err
}

func isZero(v string) bool { return decimal.RequireFromString(v).IsZero() }

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// DeleteOrder removes an unused draft (A19). Confirmed orders are cancelled instead.
func (s *Service) DeleteOrder(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		o, err := loadOrder(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canView(ctx, o) {
			return errNotFound()
		}
		if !allowedIn(ctx, permissions.OrderManage, o.Branch.ID) {
			return errBranchDenied()
		}
		if o.Status != StatusDraft {
			return apperr.Conflict("INVALID_TRANSITION", "Only drafts can be deleted; cancel a confirmed order instead.")
		}
		if o.QuotationID != nil {
			if err := revertConvertedQuotation(ctx, tx, *o.QuotationID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM orders WHERE id = $1`, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.draft_deleted", "order", id,
			map[string]any{"draft_ref": o.DraftRef, "grand_total": o.GrandTotal}, nil)
	})
}

// ─────────────────────────────── Reading ───────────────────────────────

var OrderListSpec = listq.Spec{
	Sorts: map[string]string{
		"created_at": "o.created_at", "order_date": "o.order_date", "required_by_at": "o.required_by_at",
		"number": "o.number", "grand_total": "o.grand_total", "status": "o.status",
	},
	DefaultSort: "-created_at",
	IDColumn:    "o.id",
}

type OrderFilter struct {
	Statuses    []string
	BranchID    *uuid.UUID
	CustomerID  *uuid.UUID
	OrderTypeID *uuid.UUID
	From, To    *time.Time
	Late        bool
	CreatedByMe bool
}

func (s *Service) Orders(ctx context.Context, p listq.Params, f OrderFilter) ([]Order, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("o.branch_id = ANY(?)", ids)
	}
	if len(f.Statuses) > 0 {
		w.Add("o.status = ANY(?)", f.Statuses)
	}
	if f.BranchID != nil {
		w.Add("o.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("o.customer_id = ?", *f.CustomerID)
	}
	if f.OrderTypeID != nil {
		w.Add("o.order_type_id = ?", *f.OrderTypeID)
	}
	if f.From != nil {
		w.Add("o.order_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("o.order_date <= ?", *f.To)
	}
	if f.Late {
		w.Add("o.status IN ('confirmed', 'in_progress', 'ready') AND o.required_by_at < now()")
	}
	if f.CreatedByMe {
		w.Add("o.created_by = ?", rowops.Tenancy(ctx).UserID)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(o.number ILIKE ? OR o.customer_name ILIKE ?)", like, like)
	}
	out := []Order{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM orders o `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, orderSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Order, error) { return scanOrder(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) Order(ctx context.Context, id uuid.UUID) (Order, error) {
	var o Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		o, err = loadOrder(ctx, tx, id, false)
		if err == nil && !canView(ctx, o) {
			err = errNotFound()
		}
		return err
	})
	return o, err
}

// ─────────────────────────────── Credit ───────────────────────────────

// checkCredit refuses an order that would take the customer (or the group)
// over the credit limit (A6), counting what is owed plus every other open
// order not yet invoiced. It locks the account, so concurrent confirmations
// for one customer are checked one at a time.
func checkCredit(ctx context.Context, tx pgx.Tx, orderID, customerID, branchID uuid.UUID, total decimal.Decimal,
	override bool) error {
	if override && !allowedIn(ctx, permissions.CreditOverride, branchID) {
		return errForbidden("You can't take an order past a credit limit; ask someone with credit override permission.")
	}
	acct, err := receivables.Lock(ctx, tx, customerID, "customer_id")
	if err != nil {
		return err
	}
	var mine, group string
	if err := tx.QueryRow(ctx, `SELECT
			COALESCE(sum(o.grand_total) FILTER (WHERE o.customer_id = $2), 0)::text,
			COALESCE(sum(o.grand_total) FILTER (WHERE $3::uuid IS NOT NULL AND c.group_id = $3), 0)::text
		FROM orders o JOIN customers c ON c.id = o.customer_id
		WHERE o.id <> $1 AND o.status IN ('confirmed', 'in_progress', 'ready') AND o.invoice_status = 'none'
		  AND (o.customer_id = $2 OR ($3::uuid IS NOT NULL AND c.group_id = $3))`,
		orderID, customerID, acct.GroupID).Scan(&mine, &group); err != nil {
		return err
	}
	acct.Outstanding = acct.Outstanding.Add(decimal.RequireFromString(mine))
	acct.GroupOutstanding = acct.GroupOutstanding.Add(decimal.RequireFromString(group))
	if err := acct.CheckCredit(total); err != nil && !override {
		return err
	}
	return nil
}

// ─────────────────────────────── Reservations ───────────────────────────────

// reservationExpiry is when an order's reservations lapse (R1): required-by
// plus the grace period, or the original confirmation plus the fallback.
func reservationExpiry(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) (time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT CASE WHEN o.required_by_at IS NOT NULL
			THEN o.required_by_at + make_interval(hours => s.reservation_grace_hours)
			ELSE o.confirmed_at + make_interval(hours => s.reservation_fallback_hours) END
		FROM orders o JOIN tenant_settings s ON s.tenant_id = o.tenant_id WHERE o.id = $1`, orderID).Scan(&at)
	return at, err
}

// syncReservations makes a confirmed order's reservations match its open
// line quantities (ordered − dispatched).
func syncReservations(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) error {
	var branchID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT branch_id FROM orders WHERE id = $1`, orderID).Scan(&branchID); err != nil {
		return err
	}
	expires, err := reservationExpiry(ctx, tx, orderID)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, variant_id, (qty - dispatched_qty)::text FROM order_items WHERE order_id = $1`, orderID)
	if err != nil {
		return err
	}
	var (
		lines []inventory.ReserveLine
		l     inventory.ReserveLine
		qty   string
	)
	if _, err := pgx.ForEachRow(rows, []any{&l.OrderItemID, &l.VariantID, &qty}, func() error {
		l.Qty = decimal.RequireFromString(qty)
		lines = append(lines, l)
		return nil
	}); err != nil {
		return err
	}
	return inventory.SyncReservations(ctx, tx, orderID, branchID, lines, expires)
}

// Quote prices a would-be order without saving it, so the screen can show
// totals while the user builds the order.
func (s *Service) Quote(ctx context.Context, in OrderInput) (billing.Quote, error) {
	st := state{typeID: in.OrderTypeID, branchID: in.BranchID, customerID: in.CustomerID, customerName: in.CustomerName,
		customerPhone: in.CustomerPhone, notes: in.Notes, lines: in.Lines}
	f := httpx.FieldErrors{}
	parsed := validateState(&st, f)
	if err := f.Err(); err != nil {
		return billing.Quote{}, err
	}
	if !allowedIn(ctx, permissions.OrderManage, st.branchID) {
		return billing.Quote{}, errBranchDenied()
	}
	var q billing.Quote
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkBranch(ctx, tx, st.branchID); err != nil {
			return err
		}
		if err := resolveParty(ctx, tx, &st); err != nil {
			return err
		}
		priced, err := s.priceLines(ctx, tx, st, parsed, nil, nil)
		q = priced.Quote
		return err
	})
	return q, err
}
