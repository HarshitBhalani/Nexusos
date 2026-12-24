package orders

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

	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const defaultQuotationValidityDays = 14

// Quotation statuses.
const (
	QStatusDraft     = "draft"
	QStatusSent      = "sent"
	QStatusApproved  = "approved"
	QStatusRejected  = "rejected"
	QStatusExpired   = "expired"
	QStatusConverted = "converted"
)

// QuotationStatuses lists every quotation status.
var QuotationStatuses = []string{QStatusDraft, QStatusSent, QStatusApproved, QStatusRejected, QStatusExpired, QStatusConverted}

type QuotationLine struct {
	ID               uuid.UUID  `json:"id"`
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
	DiscountPercent  *string    `json:"discount_percent"`
	Discount         string     `json:"discount"`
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

type Quotation struct {
	ID                 uuid.UUID `json:"id"`
	Number             *string   `json:"number"`
	DraftRef           string    `json:"draft_ref"`
	Branch             BranchRef `json:"branch"`
	Customer           *Ref      `json:"customer"`
	CustomerName       string    `json:"customer_name"`
	CustomerPhone      *string   `json:"customer_phone"`
	ShipTo             *Address  `json:"ship_to"`
	QuotationDate      string    `json:"quotation_date"`
	ValidUntil         string    `json:"valid_until"`
	ExpiresAt          time.Time `json:"expires_at"`
	Status             string    `json:"status"`
	Expired            bool      `json:"expired"`
	DocKind            string    `json:"doc_kind"`
	PlaceOfSupplyState string    `json:"place_of_supply_state"`
	InterState         bool      `json:"inter_state"`
	PricingTaxMode     string    `json:"pricing_tax_mode"`
	TaxRuleVersion     string    `json:"tax_rule_version"`
	billing.Totals
	Notes                string          `json:"notes"`
	LineCount            int             `json:"line_count"`
	CreatedBy            Ref             `json:"created_by"`
	CreatedAt            time.Time       `json:"created_at"`
	SentBy               *Ref            `json:"sent_by"`
	SentAt               *time.Time      `json:"sent_at"`
	DecidedBy            *Ref            `json:"decided_by"`
	DecidedAt            *time.Time      `json:"decided_at"`
	DecisionNote         string          `json:"decision_note"`
	ConvertedOrderID     *uuid.UUID      `json:"converted_order_id"`
	ConvertedOrderNumber *string         `json:"converted_order_number"`
	UpdatedAt            time.Time       `json:"updated_at"`
	Version              int             `json:"version"`
	Lines                []QuotationLine `json:"lines,omitempty"`
	History              []StatusChange  `json:"history,omitempty"`
}

// QuotationInput creates a draft quotation.
type QuotationInput struct {
	BranchID        uuid.UUID   `json:"branch_id"`
	CustomerID      *uuid.UUID  `json:"customer_id"`
	CustomerName    string      `json:"customer_name"`
	CustomerPhone   *string     `json:"customer_phone"`
	ShipToAddressID *uuid.UUID  `json:"ship_to_address_id"`
	ValidUntil      *string     `json:"valid_until"`
	Notes           string      `json:"notes"`
	Lines           []LineInput `json:"lines"`
}

// QuotationPatch edits a draft quotation. Absent fields are kept.
type QuotationPatch struct {
	BranchID        httpx.Optional[uuid.UUID]   `json:"branch_id"`
	CustomerID      httpx.Optional[uuid.UUID]   `json:"customer_id"`
	CustomerName    httpx.Optional[string]      `json:"customer_name"`
	CustomerPhone   httpx.Optional[string]      `json:"customer_phone"`
	ShipToAddressID httpx.Optional[uuid.UUID]   `json:"ship_to_address_id"`
	ValidUntil      httpx.Optional[string]      `json:"valid_until"`
	Notes           httpx.Optional[string]      `json:"notes"`
	Lines           httpx.Optional[[]LineInput] `json:"lines"`
	Version         *int                        `json:"version"`
}

func errQuotationNotFound() error { return apperr.NotFound("Quotation not found.") }

func errQuotationStatus(q Quotation, action string) error {
	return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This quotation is %s, so it can't be %s.",
		q.Status, action))
}

func errQuotationExpired() error {
	return apperr.Conflict("QUOTATION_EXPIRED", "This quotation has expired.")
}

func canViewQuotation(ctx context.Context, q Quotation) bool {
	return allowedIn(ctx, permissions.QuotationView, q.Branch.ID)
}

func quotationSnapshots(lines []QuotationLine) []snapshotLine {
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

const quotationSelect = `SELECT q.id, q.number, b.id, b.name, b.code, c.id, c.name,
	q.customer_name, q.customer_phone, q.ship_to, q.quotation_date, q.valid_until, q.expires_at, q.status,
	(q.status = 'expired' OR (q.status IN ('sent', 'approved') AND q.expires_at <= now())),
	q.doc_kind, q.place_of_supply_state, q.inter_state, q.pricing_tax_mode, q.tax_rule_version,
	q.discount_total::text, q.subtotal::text, q.cgst_total::text, q.sgst_total::text, q.igst_total::text,
	q.cess_total::text, q.tax_total::text, q.round_off::text, q.grand_total::text, q.notes,
	(SELECT count(*) FROM quotation_items i WHERE i.quotation_id = q.id),
	cu.id, cu.name, q.created_at, su.id, su.name, q.sent_at, du.id, du.name, q.decided_at, q.decision_note,
	o.id, o.number, q.updated_at, q.version
	FROM quotations q
	JOIN branches b ON b.id = q.branch_id
	LEFT JOIN customers c ON c.id = q.customer_id
	LEFT JOIN orders o ON o.id = q.converted_order_id
	JOIN users cu ON cu.id = q.created_by
	LEFT JOIN users su ON su.id = q.sent_by
	LEFT JOIN users du ON du.id = q.decided_by`

func scanQuotation(row pgx.Row) (Quotation, error) {
	var (
		q                      Quotation
		cID, sID, dID          *uuid.UUID
		cName, sName, dName    *string
		shipTo                 []byte
		qDate, validUntil      time.Time
		disc, sub, cg, sg      string
		ig, cs, tax, ro, grand string
	)
	err := row.Scan(&q.ID, &q.Number, &q.Branch.ID, &q.Branch.Name, &q.Branch.Code, &cID, &cName,
		&q.CustomerName, &q.CustomerPhone, &shipTo, &qDate, &validUntil, &q.ExpiresAt, &q.Status, &q.Expired,
		&q.DocKind, &q.PlaceOfSupplyState, &q.InterState, &q.PricingTaxMode, &q.TaxRuleVersion,
		&disc, &sub, &cg, &sg, &ig, &cs, &tax, &ro, &grand, &q.Notes, &q.LineCount,
		&q.CreatedBy.ID, &q.CreatedBy.Name, &q.CreatedAt, &sID, &sName, &q.SentAt, &dID, &dName, &q.DecidedAt,
		&q.DecisionNote, &q.ConvertedOrderID, &q.ConvertedOrderNumber, &q.UpdatedAt, &q.Version)
	if err != nil {
		return q, err
	}
	q.QuotationDate = qDate.Format(dateLayout)
	q.ValidUntil = validUntil.Format(dateLayout)
	q.DraftRef = draftRef(q.ID)
	q.Customer, q.SentBy, q.DecidedBy = optRef(cID, cName), optRef(sID, sName), optRef(dID, dName)
	if len(shipTo) > 0 {
		var a Address
		if err := json.Unmarshal(shipTo, &a); err != nil {
			return q, err
		}
		q.ShipTo = &a
	}
	f := money.FormatDB
	q.Totals = billing.Totals{DiscountTotal: f(disc), Subtotal: f(sub), CGSTTotal: f(cg), SGSTTotal: f(sg),
		IGSTTotal: f(ig), CessTotal: f(cs), TaxTotal: f(tax), RoundOff: f(ro), GrandTotal: f(grand)}
	return q, nil
}

const quotationLineSelect = `SELECT i.id, i.position, i.variant_id, i.sku, i.name, i.hsn_code, i.unit_id, i.unit_code,
	i.qty::text, i.unit_price::text, i.standard_price::text, i.price_source, i.price_source_ref_id, i.price_overridden,
	i.discount_percent::text, i.discount::text, i.tax_rate::text, i.cess_rate::text, i.taxable_value::text,
	i.cgst::text, i.sgst::text, i.igst::text, i.cess::text, i.tax_total::text, i.line_total::text
	FROM quotation_items i WHERE i.quotation_id = $1 ORDER BY i.position`

func loadQuotationLines(ctx context.Context, tx pgx.Tx, quotationID uuid.UUID) ([]QuotationLine, error) {
	rows, err := tx.Query(ctx, quotationLineSelect, quotationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (QuotationLine, error) {
		var (
			l                      QuotationLine
			qty, up, sp, disc      string
			tr, cr, tv, cg, sg, ig string
			cs, tt, lt             string
			pct                    *string
		)
		err := r.Scan(&l.ID, &l.Position, &l.VariantID, &l.SKU, &l.Name, &l.HSNCode, &l.Unit.ID, &l.Unit.Code, &qty,
			&up, &sp, &l.PriceSource, &l.PriceSourceRefID, &l.PriceOverridden, &pct, &disc, &tr, &cr, &tv,
			&cg, &sg, &ig, &cs, &tt, &lt)
		f := money.FormatDB
		l.Qty, l.UnitPrice, l.StandardPrice, l.Discount = f(qty), f(up), f(sp), f(disc)
		l.TaxRate, l.CessRate, l.TaxableValue = fmtRate(tr), fmtRate(cr), f(tv)
		l.CGST, l.SGST, l.IGST, l.Cess, l.TaxTotal, l.LineTotal = f(cg), f(sg), f(ig), f(cs), f(tt), f(lt)
		if pct != nil {
			p := fmtRate(*pct)
			l.DiscountPercent = &p
		}
		return l, err
	})
}

func loadQuotationHistory(ctx context.Context, tx pgx.Tx, quotationID uuid.UUID) ([]StatusChange, error) {
	rows, err := tx.Query(ctx, `SELECT h.from_status, h.to_status, u.id, u.name, h.reason, h.at
		FROM quotation_status_history h LEFT JOIN users u ON u.id = h.actor_id
		WHERE h.quotation_id = $1 ORDER BY h.at, h.id`, quotationID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (StatusChange, error) {
		var (
			c    StatusChange
			id   *uuid.UUID
			name *string
		)
		err := r.Scan(&c.From, &c.To, &id, &name, &c.Reason, &c.At)
		c.Actor = optRef(id, name)
		return c, err
	})
}

func loadQuotation(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Quotation, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM quotations WHERE id = $1 FOR UPDATE`, id); err != nil {
			return Quotation{}, err
		}
	}
	q, err := scanQuotation(tx.QueryRow(ctx, quotationSelect+` WHERE q.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return q, errQuotationNotFound()
	}
	if err != nil {
		return q, err
	}
	if q.Lines, err = loadQuotationLines(ctx, tx, id); err != nil {
		return q, err
	}
	q.History, err = loadQuotationHistory(ctx, tx, id)
	return q, err
}

func recordQuotationStatus(ctx context.Context, tx pgx.Tx, quotationID uuid.UUID, from *string, to, reason string) error {
	t := rowops.Tenancy(ctx)
	_, err := tx.Exec(ctx, `INSERT INTO quotation_status_history (id, tenant_id, quotation_id, from_status, to_status, actor_id, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, uuid.Must(uuid.NewV7()), t.TenantID, quotationID, from, to, t.UserID, reason)
	return err
}

// revertConvertedQuotation moves a quotation back to approved (or expired if
// its validity date passed) when its converted draft order is deleted.
func revertConvertedQuotation(ctx context.Context, tx pgx.Tx, quotationID uuid.UUID) error {
	var status string
	var expired bool
	if err := tx.QueryRow(ctx, `SELECT status, expires_at <= now() FROM quotations WHERE id = $1 FOR UPDATE`, quotationID).
		Scan(&status, &expired); err != nil {
		return err
	}
	if status != QStatusConverted {
		return nil
	}
	next := QStatusApproved
	if expired {
		next = QStatusExpired
	}
	if _, err := tx.Exec(ctx, `UPDATE quotations SET status = $2, converted_order_id = NULL, converted_by = NULL,
			converted_at = NULL, version = version + 1 WHERE id = $1`, quotationID, next); err != nil {
		return err
	}
	return recordQuotationStatus(ctx, tx, quotationID, &status, next, "Converted draft order deleted.")
}

func parseValidUntil(raw *string, f httpx.FieldErrors) *time.Time {
	if raw == nil {
		return nil
	}
	v := strings.TrimSpace(*raw)
	if v == "" {
		f.Add("valid_until", "Use a date like 2026-12-31.")
		return nil
	}
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		f.Add("valid_until", "Use a date like 2026-12-31.")
		return nil
	}
	return &d
}

func quotationExpiresAt(ctx context.Context, tx pgx.Tx, branchID uuid.UUID, validUntil time.Time) (time.Time, error) {
	var at time.Time
	err := tx.QueryRow(ctx, `SELECT (($1::date + 1)::timestamp AT TIME ZONE timezone) FROM branches WHERE id = $2`,
		validUntil, branchID).Scan(&at)
	return at, err
}

func branchToday(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (time.Time, error) {
	var d time.Time
	err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM branches WHERE id = $1`, branchID).Scan(&d)
	return d, err
}

func writeQuotation(ctx context.Context, tx pgx.Tx, id uuid.UUID, create bool, st state, parsed []parsedLine,
	priced billing.PricedCart, validUntil time.Time, existing *Quotation) error {
	t := rowops.Tenancy(ctx)
	var ship []byte
	if st.shipTo != nil {
		var err error
		if ship, err = json.Marshal(st.shipTo); err != nil {
			return err
		}
	}
	expiresAt, err := quotationExpiresAt(ctx, tx, st.branchID, validUntil)
	if err != nil {
		return err
	}
	q := priced.Quote
	date := priced.BranchToday
	if create {
		if _, err := tx.Exec(ctx, `INSERT INTO quotations (id, tenant_id, branch_id, business_entity_id,
				customer_id, customer_name, customer_phone, ship_to, quotation_date, valid_until, expires_at, doc_kind,
				place_of_supply_state, inter_state, pricing_tax_mode, tax_rule_version, discount_total, subtotal,
				cgst_total, sgst_total, igst_total, cess_total, tax_total, round_off, grand_total, notes, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22,
				$23, $24, $25, $26, $27)`,
			id, t.TenantID, st.branchID, priced.BusinessEntityID, st.customerID, st.customerName,
			st.customerPhone, ship, date, validUntil, expiresAt, q.DocKind, q.PlaceOfSupplyState, q.InterState,
			q.PricingTaxMode, q.TaxRuleVersion, q.DiscountTotal, q.Subtotal, q.CGSTTotal, q.SGSTTotal, q.IGSTTotal,
			q.CessTotal, q.TaxTotal, q.RoundOff, q.GrandTotal, st.notes, t.UserID); err != nil {
			return err
		}
	} else {
		if _, err := tx.Exec(ctx, `UPDATE quotations SET branch_id = $2, business_entity_id = $3,
				customer_id = $4, customer_name = $5, customer_phone = $6, ship_to = $7, quotation_date = $8,
				valid_until = $9, expires_at = $10, doc_kind = $11, place_of_supply_state = $12, inter_state = $13,
				pricing_tax_mode = $14, tax_rule_version = $15, discount_total = $16, subtotal = $17, cgst_total = $18,
				sgst_total = $19, igst_total = $20, cess_total = $21, tax_total = $22, round_off = $23,
				grand_total = $24, notes = $25, version = version + 1
			WHERE id = $1`,
			id, st.branchID, priced.BusinessEntityID, st.customerID, st.customerName, st.customerPhone, ship,
			date, validUntil, expiresAt, q.DocKind, q.PlaceOfSupplyState, q.InterState, q.PricingTaxMode,
			q.TaxRuleVersion, q.DiscountTotal, q.Subtotal, q.CGSTTotal, q.SGSTTotal, q.IGSTTotal, q.CessTotal,
			q.TaxTotal, q.RoundOff, q.GrandTotal, st.notes); err != nil {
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
			if _, err := tx.Exec(ctx, `DELETE FROM quotation_items WHERE id = $1`, l.ID); err != nil {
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
		if p.existing != nil {
			if _, err := tx.Exec(ctx, `UPDATE quotation_items SET position = $2, variant_id = $3, sku = $4, name = $5,
					hsn_code = $6, unit_id = $7, unit_code = $8, qty = $9, unit_price = $10, standard_price = $11,
					price_source = $12, price_source_ref_id = $13, price_overridden = $14, discount_percent = $15,
					discount = $16, pricing_context = $17, tax_class_id = $18, tax_rate = $19, cess_rate = $20,
					taxable_value = $21, cgst = $22, sgst = $23, igst = $24, cess = $25, tax_total = $26, line_total = $27
				WHERE id = $1`, append([]any{p.existing.id}, args...)...); err != nil {
				return err
			}
			continue
		}
		if _, err := tx.Exec(ctx, `INSERT INTO quotation_items (id, tenant_id, quotation_id, position, variant_id, sku, name,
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

// CreateQuotation saves a draft quotation priced at today's bulk prices.
func (s *Service) CreateQuotation(ctx context.Context, in QuotationInput) (Quotation, error) {
	st := state{branchID: in.BranchID, customerID: in.CustomerID, customerName: in.CustomerName,
		customerPhone: in.CustomerPhone, shipToID: in.ShipToAddressID, notes: in.Notes, lines: in.Lines}
	f := httpx.FieldErrors{}
	parsed := validateBody(&st, false, f)
	validUntil := parseValidUntil(in.ValidUntil, f)
	if err := f.Err(); err != nil {
		return Quotation{}, err
	}
	if !allowedIn(ctx, permissions.QuotationManage, st.branchID) {
		return Quotation{}, errBranchDenied()
	}
	var out Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkBranch(ctx, tx, st.branchID); err != nil {
			return err
		}
		if err := resolveParty(ctx, tx, &st); err != nil {
			return err
		}
		priced, err := s.priceCartLines(ctx, tx, st.branchID, st.customerID, nil, parsed, nil, false, nil)
		if err != nil {
			return err
		}
		vu := priced.BranchToday.AddDate(0, 0, defaultQuotationValidityDays)
		if validUntil != nil {
			if validUntil.Before(priced.BranchToday) {
				return rowops.FieldErr("valid_until", "Choose today or a future date.")
			}
			vu = *validUntil
		}
		id := uuid.Must(uuid.NewV7())
		if err := writeQuotation(ctx, tx, id, true, st, parsed, priced, vu, nil); err != nil {
			return err
		}
		if err := recordQuotationStatus(ctx, tx, id, nil, QStatusDraft, ""); err != nil {
			return err
		}
		if out, err = loadQuotation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "quotation.created", "quotation", id, nil, map[string]any{
			"branch_id": st.branchID, "customer_id": st.customerID, "grand_total": out.GrandTotal, "lines": len(out.Lines),
		})
	})
	return out, err
}

func existingQuotationState(q Quotation) state {
	st := state{branchID: q.Branch.ID, customerName: q.CustomerName, customerPhone: q.CustomerPhone,
		shipTo: q.ShipTo, notes: q.Notes}
	if q.Customer != nil {
		id := q.Customer.ID
		st.customerID = &id
	}
	st.lines = make([]LineInput, len(q.Lines))
	for i, l := range q.Lines {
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

// UpdateQuotation edits a draft quotation, re-pricing non-manual lines.
func (s *Service) UpdateQuotation(ctx context.Context, id uuid.UUID, in QuotationPatch) (Quotation, error) {
	if in.Version == nil {
		return Quotation{}, rowops.FieldErr("version", "Send the version you edited.")
	}
	var out Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := loadQuotation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canViewQuotation(ctx, before) {
			return errQuotationNotFound()
		}
		if !allowedIn(ctx, permissions.QuotationManage, before.Branch.ID) {
			return errBranchDenied()
		}
		if before.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if before.Status != QStatusDraft {
			return errQuotationStatus(before, "edited")
		}
		st := existingQuotationState(before)
		f := httpx.FieldErrors{}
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
		var validUntil *time.Time
		if in.ValidUntil.Set {
			if in.ValidUntil.Ptr() == nil {
				f.Add("valid_until", "Choose a valid_until date.")
			} else {
				validUntil = parseValidUntil(in.ValidUntil.Ptr(), f)
			}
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
		parsed := validateBody(&st, false, f)
		if err := f.Err(); err != nil {
			return err
		}
		if st.branchID != before.Branch.ID {
			if !allowedIn(ctx, permissions.QuotationManage, st.branchID) {
				return errBranchDenied()
			}
			if err := checkBranch(ctx, tx, st.branchID); err != nil {
				return err
			}
		}
		if customerChanged || st.shipToID != nil {
			if err := resolveParty(ctx, tx, &st); err != nil {
				return err
			}
		}
		priced, err := s.priceCartLines(ctx, tx, st.branchID, st.customerID, nil, parsed, quotationSnapshots(before.Lines), false, nil)
		if err != nil {
			return err
		}
		vu := time.Time{}
		if validUntil != nil {
			vu = *validUntil
		} else {
			vu, err = time.Parse(dateLayout, before.ValidUntil)
			if err != nil {
				return err
			}
		}
		if vu.Before(priced.BranchToday) {
			return rowops.FieldErr("valid_until", "Choose today or a future date.")
		}
		if err := writeQuotation(ctx, tx, id, false, st, parsed, priced, vu, &before); err != nil {
			return err
		}
		if out, err = loadQuotation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "quotation.updated", "quotation", id,
			map[string]any{"grand_total": before.GrandTotal, "lines": len(before.Lines), "valid_until": before.ValidUntil},
			map[string]any{"grand_total": out.GrandTotal, "lines": len(out.Lines), "valid_until": out.ValidUntil})
	})
	return out, err
}

// DeleteQuotation removes an unused draft quotation (A19).
func (s *Service) DeleteQuotation(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		q, err := loadQuotation(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canViewQuotation(ctx, q) {
			return errQuotationNotFound()
		}
		if !allowedIn(ctx, permissions.QuotationManage, q.Branch.ID) {
			return errBranchDenied()
		}
		if q.Status != QStatusDraft {
			return apperr.Conflict("INVALID_TRANSITION", "Only draft quotations can be deleted.")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM quotations WHERE id = $1`, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "quotation.draft_deleted", "quotation", id,
			map[string]any{"draft_ref": q.DraftRef, "grand_total": q.GrandTotal}, nil)
	})
}

// ─────────────────────────────── Reading ───────────────────────────────

var QuotationListSpec = listq.Spec{
	Sorts: map[string]string{
		"created_at": "q.created_at", "quotation_date": "q.quotation_date", "valid_until": "q.valid_until",
		"number": "q.number", "grand_total": "q.grand_total", "status": "q.status",
	},
	DefaultSort: "-created_at",
	IDColumn:    "q.id",
}

type QuotationFilter struct {
	Statuses    []string
	BranchID    *uuid.UUID
	CustomerID  *uuid.UUID
	From, To    *time.Time
	CreatedByMe bool
}

func (s *Service) Quotations(ctx context.Context, p listq.Params, f QuotationFilter) ([]Quotation, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("q.branch_id = ANY(?)", ids)
	}
	if len(f.Statuses) > 0 {
		w.Add("q.status = ANY(?)", f.Statuses)
	}
	if f.BranchID != nil {
		w.Add("q.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("q.customer_id = ?", *f.CustomerID)
	}
	if f.From != nil {
		w.Add("q.quotation_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("q.quotation_date <= ?", *f.To)
	}
	if f.CreatedByMe {
		w.Add("q.created_by = ?", rowops.Tenancy(ctx).UserID)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(q.number ILIKE ? OR q.customer_name ILIKE ?)", like, like)
	}
	out := []Quotation{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM quotations q `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, quotationSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Quotation, error) { return scanQuotation(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) Quotation(ctx context.Context, id uuid.UUID) (Quotation, error) {
	var q Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		q, err = loadQuotation(ctx, tx, id, false)
		if err == nil && !canViewQuotation(ctx, q) {
			err = errQuotationNotFound()
		}
		return err
	})
	return q, err
}

// QuoteQuotation prices a would-be quotation without saving it.
func (s *Service) QuoteQuotation(ctx context.Context, in QuotationInput) (billing.Quote, error) {
	st := state{branchID: in.BranchID, customerID: in.CustomerID, customerName: in.CustomerName,
		customerPhone: in.CustomerPhone, notes: in.Notes, lines: in.Lines}
	f := httpx.FieldErrors{}
	parsed := validateBody(&st, false, f)
	if err := f.Err(); err != nil {
		return billing.Quote{}, err
	}
	if !allowedIn(ctx, permissions.QuotationManage, st.branchID) {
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
		priced, err := s.priceCartLines(ctx, tx, st.branchID, st.customerID, nil, parsed, nil, false, nil)
		q = priced.Quote
		return err
	})
	return q, err
}
