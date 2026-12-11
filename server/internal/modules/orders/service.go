// Package orders runs bulk orders (Phase 6, doc 05 §5): order types (C2,
// R9), orders priced with stored snapshots (R4), their status history, and
// the soft stock reservations confirmed orders hold (A1, R1). Prices and tax
// are worked out by the billing package exactly as at the till.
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

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const dateLayout = time.DateOnly

type Service struct {
	tx      *database.TxManager
	billing *billing.Service
}

func NewService(tx *database.TxManager, b *billing.Service) *Service {
	return &Service{tx: tx, billing: b}
}

// Order statuses. Completed is reached through dispatch and handover (6D).
const (
	StatusDraft      = "draft"
	StatusConfirmed  = "confirmed"
	StatusInProgress = "in_progress"
	StatusReady      = "ready"
	StatusCompleted  = "completed"
	StatusCancelled  = "cancelled"
)

// Statuses lists every order status.
var Statuses = []string{StatusDraft, StatusConfirmed, StatusInProgress, StatusReady, StatusCompleted, StatusCancelled}

// open reports a confirmed order that is still being worked on.
func open(status string) bool {
	return status == StatusConfirmed || status == StatusInProgress || status == StatusReady
}

type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type BranchRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Code string    `json:"code"`
}

type TypeRef struct {
	ID   uuid.UUID `json:"id"`
	Key  string    `json:"key"`
	Name string    `json:"name"`
}

type UnitRef struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
}

// Address is the delivery address snapshot taken from the customer.
type Address struct {
	AddressID  uuid.UUID `json:"address_id"`
	Label      string    `json:"label"`
	Line1      string    `json:"line1"`
	Line2      string    `json:"line2"`
	City       string    `json:"city"`
	State      string    `json:"state"`
	StateCode  *string   `json:"state_code"`
	PostalCode string    `json:"postal_code"`
	Country    string    `json:"country"`
}

type Line struct {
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
	DispatchedQty    string     `json:"dispatched_qty"`
	InvoicedQty      string     `json:"invoiced_qty"`
	// Reservation is the line's hold on stock (A1, R1); null before confirmation
	// and for products that don't track stock.
	Reservation *inventory.Reservation `json:"reservation"`
	// Available is the branch's stock available now (on hand − reserved);
	// null for products that don't track stock.
	Available *string `json:"available"`
}

type StatusChange struct {
	From   *string   `json:"from_status"`
	To     string    `json:"to_status"`
	Actor  *Ref      `json:"actor"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
}

type Order struct {
	ID                 uuid.UUID  `json:"id"`
	Number             *string    `json:"number"`
	DraftRef           string     `json:"draft_ref"`
	Type               TypeRef    `json:"order_type"`
	Branch             BranchRef  `json:"branch"`
	Customer           *Ref       `json:"customer"`
	CustomerName       string     `json:"customer_name"`
	CustomerPhone      *string    `json:"customer_phone"`
	ShipTo             *Address   `json:"ship_to"`
	OrderDate          string     `json:"order_date"`
	RequiredByAt       *time.Time `json:"required_by_at"`
	Status             string     `json:"status"`
	SupplyStatus       string     `json:"supply_status"`
	InvoiceStatus      string     `json:"invoice_status"`
	Late               bool       `json:"late"`
	DocKind            string     `json:"doc_kind"`
	PlaceOfSupplyState string     `json:"place_of_supply_state"`
	InterState         bool       `json:"inter_state"`
	PricingTaxMode     string     `json:"pricing_tax_mode"`
	TaxRuleVersion     string     `json:"tax_rule_version"`
	billing.Totals
	Notes           string         `json:"notes"`
	LineCount       int            `json:"line_count"`
	QuotationID     *uuid.UUID     `json:"quotation_id"`
	QuotationNumber *string        `json:"quotation_number"`
	CreatedBy       Ref            `json:"created_by"`
	CreatedAt       time.Time      `json:"created_at"`
	ConfirmedBy     *Ref           `json:"confirmed_by"`
	ConfirmedAt     *time.Time     `json:"confirmed_at"`
	CancelledBy     *Ref           `json:"cancelled_by"`
	CancelledAt     *time.Time     `json:"cancelled_at"`
	CancelReason    string         `json:"cancel_reason"`
	UpdatedAt       time.Time      `json:"updated_at"`
	Version         int            `json:"version"`
	Lines           []Line         `json:"lines,omitempty"`
	History         []StatusChange `json:"history,omitempty"`
}

func errNotFound() error { return apperr.NotFound("Order not found.") }

func errBranchDenied() error {
	return apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to this branch.")
}

func errForbidden(msg string) error { return apperr.New(apperr.KindAuthorization, "FORBIDDEN", msg) }

func errStatus(o Order, action string) error {
	return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This order is %s, so it can't be %s.",
		strings.ReplaceAll(o.Status, "_", " "), action))
}

func allowedIn(ctx context.Context, key string, branchID uuid.UUID) bool {
	a, ok := access.From(ctx)
	return ok && a.Perms.HasInBranch(key, branchID.String())
}

// branchFilter returns the branches the caller may see, or nil for all.
func branchFilter(ctx context.Context) []uuid.UUID {
	a, _ := access.From(ctx)
	if a.Perms.AllBranches() {
		return nil
	}
	ids := []uuid.UUID{}
	for _, s := range a.Perms.BranchIDs() {
		if id, err := uuid.Parse(s); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func draftRef(id uuid.UUID) string {
	s := strings.ReplaceAll(id.String(), "-", "")
	return "DRAFT-" + strings.ToUpper(s[len(s)-6:])
}

func optRef(id *uuid.UUID, name *string) *Ref {
	if id == nil || name == nil {
		return nil
	}
	return &Ref{ID: *id, Name: *name}
}

const orderSelect = `SELECT o.id, o.number, ot.id, ot.key, ot.name, b.id, b.name, b.code, c.id, c.name,
	o.customer_name, o.customer_phone, o.ship_to, o.order_date, o.required_by_at, o.status, o.supply_status,
	o.invoice_status, COALESCE(o.status IN ('confirmed', 'in_progress', 'ready') AND o.required_by_at < now(), false),
	o.doc_kind, o.place_of_supply_state, o.inter_state, o.pricing_tax_mode, o.tax_rule_version,
	o.discount_total::text, o.subtotal::text, o.cgst_total::text, o.sgst_total::text, o.igst_total::text,
	o.cess_total::text, o.tax_total::text, o.round_off::text, o.grand_total::text, o.notes,
	(SELECT count(*) FROM order_items i WHERE i.order_id = o.id), q.id, q.number,
	cu.id, cu.name, o.created_at, fu.id, fu.name, o.confirmed_at, xu.id, xu.name, o.cancelled_at, o.cancel_reason,
	o.updated_at, o.version
	FROM orders o
	JOIN order_types ot ON ot.id = o.order_type_id
	JOIN branches b ON b.id = o.branch_id
	LEFT JOIN customers c ON c.id = o.customer_id
	LEFT JOIN quotations q ON q.id = o.quotation_id
	JOIN users cu ON cu.id = o.created_by
	LEFT JOIN users fu ON fu.id = o.confirmed_by
	LEFT JOIN users xu ON xu.id = o.cancelled_by`

func scanOrder(row pgx.Row) (Order, error) {
	var (
		o                  Order
		cID, fID, xID      *uuid.UUID
		cName, fName, xNm  *string
		shipTo             []byte
		date               time.Time
		t                  billing.Totals
		disc, sub, cg, sg  string
		ig, cs, tax, ro, g string
	)
	err := row.Scan(&o.ID, &o.Number, &o.Type.ID, &o.Type.Key, &o.Type.Name, &o.Branch.ID, &o.Branch.Name, &o.Branch.Code,
		&cID, &cName, &o.CustomerName, &o.CustomerPhone, &shipTo, &date, &o.RequiredByAt, &o.Status, &o.SupplyStatus,
		&o.InvoiceStatus, &o.Late, &o.DocKind, &o.PlaceOfSupplyState, &o.InterState, &o.PricingTaxMode, &o.TaxRuleVersion,
		&disc, &sub, &cg, &sg, &ig, &cs, &tax, &ro, &g, &o.Notes, &o.LineCount, &o.QuotationID, &o.QuotationNumber,
		&o.CreatedBy.ID, &o.CreatedBy.Name, &o.CreatedAt, &fID, &fName, &o.ConfirmedAt, &xID, &xNm, &o.CancelledAt,
		&o.CancelReason, &o.UpdatedAt, &o.Version)
	if err != nil {
		return o, err
	}
	o.OrderDate = date.Format(dateLayout)
	o.DraftRef = draftRef(o.ID)
	o.Customer, o.ConfirmedBy, o.CancelledBy = optRef(cID, cName), optRef(fID, fName), optRef(xID, xNm)
	if len(shipTo) > 0 {
		var a Address
		if err := json.Unmarshal(shipTo, &a); err != nil {
			return o, err
		}
		o.ShipTo = &a
	}
	f := money.FormatDB
	t = billing.Totals{DiscountTotal: f(disc), Subtotal: f(sub), CGSTTotal: f(cg), SGSTTotal: f(sg), IGSTTotal: f(ig),
		CessTotal: f(cs), TaxTotal: f(tax), RoundOff: f(ro), GrandTotal: f(g)}
	o.Totals = t
	return o, nil
}

const lineSelect = `SELECT i.id, i.position, i.variant_id, i.sku, i.name, i.hsn_code, i.unit_id, i.unit_code, i.qty::text,
	i.unit_price::text, i.standard_price::text, i.price_source, i.price_source_ref_id, i.price_overridden,
	i.discount_percent::text, i.discount::text, i.tax_rate::text, i.cess_rate::text, i.taxable_value::text,
	i.cgst::text, i.sgst::text, i.igst::text, i.cess::text, i.tax_total::text, i.line_total::text,
	i.dispatched_qty::text, i.invoiced_qty::text,
	CASE WHEN p.track_stock THEN COALESCE((SELECT (sb.on_hand - sb.reserved)::text FROM stock_balances sb
	  WHERE sb.branch_id = o.branch_id AND sb.variant_id = i.variant_id), '0') END
	FROM order_items i
	JOIN orders o ON o.id = i.order_id
	JOIN product_variants v ON v.id = i.variant_id
	JOIN products p ON p.id = v.product_id
	WHERE i.order_id = $1 ORDER BY i.position`

func loadLines(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]Line, error) {
	rows, err := tx.Query(ctx, lineSelect, orderID)
	if err != nil {
		return nil, err
	}
	lines, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Line, error) {
		var (
			l                              Line
			qty, up, sp, disc, tr, cr, tv  string
			cg, sg, ig, cs, tt, lt, dq, iq string
			pct, avail                     *string
		)
		err := r.Scan(&l.ID, &l.Position, &l.VariantID, &l.SKU, &l.Name, &l.HSNCode, &l.Unit.ID, &l.Unit.Code, &qty,
			&up, &sp, &l.PriceSource, &l.PriceSourceRefID, &l.PriceOverridden, &pct, &disc, &tr, &cr, &tv,
			&cg, &sg, &ig, &cs, &tt, &lt, &dq, &iq, &avail)
		f := money.FormatDB
		l.Qty, l.UnitPrice, l.StandardPrice, l.Discount = f(qty), f(up), f(sp), f(disc)
		l.TaxRate, l.CessRate, l.TaxableValue = fmtRate(tr), fmtRate(cr), f(tv)
		l.CGST, l.SGST, l.IGST, l.Cess, l.TaxTotal, l.LineTotal = f(cg), f(sg), f(ig), f(cs), f(tt), f(lt)
		l.DispatchedQty, l.InvoicedQty = f(dq), f(iq)
		if pct != nil {
			p := fmtRate(*pct)
			l.DiscountPercent = &p
		}
		if avail != nil {
			a := f(*avail)
			l.Available = &a
		}
		return l, err
	})
	if err != nil {
		return nil, err
	}
	held, err := inventory.OrderReservations(ctx, tx, orderID)
	if err != nil {
		return nil, err
	}
	for i := range lines {
		if r, ok := held[lines[i].ID]; ok {
			lines[i].Reservation = &r
		}
	}
	return lines, nil
}

func loadHistory(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]StatusChange, error) {
	rows, err := tx.Query(ctx, `SELECT h.from_status, h.to_status, u.id, u.name, h.reason, h.at
		FROM order_status_history h LEFT JOIN users u ON u.id = h.actor_id
		WHERE h.order_id = $1 ORDER BY h.at, h.id`, orderID)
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

// loadOrder reads an order with its lines and history. lock takes the row
// lock first, for a change.
func loadOrder(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Order, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM orders WHERE id = $1 FOR UPDATE`, id); err != nil {
			return Order{}, err
		}
	}
	o, err := scanOrder(tx.QueryRow(ctx, orderSelect+` WHERE o.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return o, errNotFound()
	}
	if err != nil {
		return o, err
	}
	if o.Lines, err = loadLines(ctx, tx, id); err != nil {
		return o, err
	}
	o.History, err = loadHistory(ctx, tx, id)
	return o, err
}

func recordStatus(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, from *string, to, reason string) error {
	t := rowops.Tenancy(ctx)
	_, err := tx.Exec(ctx, `INSERT INTO order_status_history (id, tenant_id, order_id, from_status, to_status, actor_id, reason)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, uuid.Must(uuid.NewV7()), t.TenantID, orderID, from, to, t.UserID, reason)
	return err
}

// canView: the caller may see orders in the order's branch.
func canView(ctx context.Context, o Order) bool {
	return allowedIn(ctx, permissions.OrderView, o.Branch.ID)
}

// fmtRate formats a numeric rate read as text, e.g. "18.0000" → "18".
func fmtRate(s string) string { return money.FormatRate(decimal.RequireFromString(s)) }
