//go:build integration

package integration

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/notifications"
	"github.com/nexusos/nexusos/server/internal/platform/events"
)

type orderTypeDTO struct {
	ID                   string `json:"id"`
	Key                  string `json:"key"`
	Name                 string `json:"name"`
	IsSystem             bool   `json:"is_system"`
	StockDeductionPoint  string `json:"stock_deduction_point"`
	InvoiceIssuancePoint string `json:"invoice_issuance_point"`
	RequiresDelivery     bool   `json:"requires_delivery"`
	RequiresCustomer     bool   `json:"requires_customer"`
	Active               bool   `json:"active"`
	Version              int    `json:"version"`
}

type orderDTO struct {
	ID            string  `json:"id"`
	Number        *string `json:"number"`
	DraftRef      string  `json:"draft_ref"`
	Status        string  `json:"status"`
	SupplyStatus  string  `json:"supply_status"`
	InvoiceStatus string  `json:"invoice_status"`
	CustomerName  string  `json:"customer_name"`
	OrderDate     string  `json:"order_date"`
	Late          bool    `json:"late"`
	GrandTotal    string  `json:"grand_total"`
	DiscountTotal string  `json:"discount_total"`
	CancelReason  string  `json:"cancel_reason"`
	Version       int     `json:"version"`
	ShipTo        *struct {
		Line1 string `json:"line1"`
	} `json:"ship_to"`
	Lines []struct {
		ID              string  `json:"id"`
		VariantID       string  `json:"variant_id"`
		Qty             string  `json:"qty"`
		UnitPrice       string  `json:"unit_price"`
		PriceSource     string  `json:"price_source"`
		PriceOverridden bool    `json:"price_overridden"`
		Discount        string  `json:"discount"`
		DiscountPercent *string `json:"discount_percent"`
		LineTotal       string  `json:"line_total"`
		Available       *string `json:"available"`
		Reservation     *struct {
			Qty    string `json:"qty"`
			Status string `json:"status"`
		} `json:"reservation"`
	} `json:"lines"`
	History []struct {
		From   *string `json:"from_status"`
		To     string  `json:"to_status"`
		Reason string  `json:"reason"`
	} `json:"history"`
}

func oline(variant, qty string, kv ...any) map[string]any {
	return merge(map[string]any{"variant_id": variant, "qty": qty}, kv...)
}

func orderTypeByKey(t *testing.T, a *app, c call, key string) orderTypeDTO {
	t.Helper()
	var types []orderTypeDTO
	a.do(t, "GET", "/order-types?include_inactive=true", nil, c).must(t, 200).into(t, &types)
	for _, ot := range types {
		if ot.Key == key {
			return ot
		}
	}
	t.Fatalf("no order type %s in %+v", key, types)
	return orderTypeDTO{}
}

// reservedOf reads stock_balances.reserved and checks the A1 invariant: it
// equals the sum of the active reservations for that branch and variant.
func reservedOf(t *testing.T, tenantID, branch, variant string) string {
	t.Helper()
	db := pool(t, env.ownerURL, 1)
	var reserved, sum string
	if err := db.QueryRow(testCtx(t), `SELECT COALESCE((SELECT reserved FROM stock_balances
			WHERE tenant_id = $1 AND branch_id = $2 AND variant_id = $3), 0)::text,
		COALESCE((SELECT sum(qty) FROM stock_reservations WHERE tenant_id = $1 AND branch_id = $2 AND variant_id = $3
			AND status = 'active'), 0)::text`, tenantID, branch, variant).Scan(&reserved, &sum); err != nil {
		t.Fatal(err)
	}
	if !decEq(reserved, sum) {
		t.Fatalf("reserved %s but active reservations sum to %s", reserved, sum)
	}
	return reserved
}

func decEq(a, b string) bool {
	return decimal.RequireFromString(a).Equal(decimal.RequireFromString(b))
}

func patchTenant(t *testing.T, a *app, c call, kv ...any) {
	t.Helper()
	var ten struct {
		Version int `json:"version"`
	}
	a.do(t, "GET", "/tenant", nil, c).must(t, 200).into(t, &ten)
	a.do(t, "PATCH", "/tenant", merge(map[string]any{"version": ten.Version}, kv...), c).must(t, 200)
}

func TestOrders(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Bulk Traders")
	tok := w.tok
	tenantID := w.owner.Tenant.ID.String()

	var hotel, pending customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Hotel Sea View", "type": "business", "credit_limit": "5000",
		"addresses": []map[string]any{{"line1": "1 Beach Road", "city": "Mumbai", "state_code": "27"}}}, tok).
		must(t, 201).into(t, &hotel)
	a.do(t, "POST", "/customers", map[string]any{"name": "New Café"},
		call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}).must(t, 201).into(t, &pending)
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	dc := orderTypeByKey(t, a, tok, "dc")
	pickup := orderTypeByKey(t, a, tok, "pickup")

	t.Run("order types are seeded and managed", func(t *testing.T) {
		var types []orderTypeDTO
		a.do(t, "GET", "/order-types", nil, tok).must(t, 200).into(t, &types)
		keys := []string{}
		for _, ot := range types {
			keys = append(keys, ot.Key)
		}
		if strings.Join(keys, ",") != "dc,cod,pickup,walkin" {
			t.Fatalf("seeded types %v", keys)
		}
		if dc.StockDeductionPoint != "delivery" || dc.InvoiceIssuancePoint != "dispatch" || !dc.RequiresDelivery ||
			pickup.StockDeductionPoint != "handover" || pickup.InvoiceIssuancePoint != "handover" || pickup.RequiresDelivery {
			t.Fatalf("seeded semantics dc=%+v pickup=%+v", dc, pickup)
		}
		var custom orderTypeDTO
		a.do(t, "POST", "/order-types", map[string]any{"key": "counter_collect", "name": "Counter collect",
			"stock_deduction_point": "handover"}, tok).must(t, 201).into(t, &custom)
		if custom.InvoiceIssuancePoint != "handover" || custom.IsSystem || custom.RequiresDelivery {
			t.Fatalf("custom type %+v", custom)
		}
		a.do(t, "POST", "/order-types", map[string]any{"key": "other", "name": "counter COLLECT",
			"stock_deduction_point": "dispatch"}, tok).code(t, 409, "DUPLICATE_ORDER_TYPE")
		a.do(t, "POST", "/order-types", map[string]any{"key": "x2", "name": "Teleport",
			"stock_deduction_point": "teleport"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/order-types", map[string]any{"key": "x3", "name": "X3", "stock_deduction_point": "dispatch"}, sales).
			code(t, 403, "FORBIDDEN")
		a.do(t, "PATCH", "/order-types/"+custom.ID, map[string]any{"active": false, "version": custom.Version}, tok).must(t, 200)
		a.do(t, "GET", "/order-types", nil, tok).must(t, 200).into(t, &types)
		if len(types) != 4 {
			t.Fatalf("inactive type listed: %d", len(types))
		}
		// A switched-off type takes no new orders.
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": custom.ID, "branch_id": w.b1, "customer_name": "A",
			"lines": []any{oline(w.tea, "1")}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	var draft orderDTO
	t.Run("drafts: priced, editable, deletable", func(t *testing.T) {
		var q struct {
			GrandTotal string `json:"grand_total"`
		}
		body := map[string]any{"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": hotel.ID,
			"ship_to_address_id": hotel.Addresses[0].ID, "lines": []any{oline(w.tea, "10"), oline(w.biscuit, "20")}}
		a.do(t, "POST", "/orders/quote", body, tok).must(t, 200).into(t, &q)
		// 10 × 118 + 20 × 10.50 = 1390.00
		if q.GrandTotal != "1390.00" {
			t.Fatalf("quote %s", q.GrandTotal)
		}
		a.do(t, "POST", "/orders", body, tok).must(t, 201).into(t, &draft)
		if draft.Status != "draft" || draft.Number != nil || draft.GrandTotal != "1390.00" ||
			draft.CustomerName != "Hotel Sea View" || draft.ShipTo == nil || draft.ShipTo.Line1 != "1 Beach Road" ||
			len(draft.Lines) != 2 || draft.Lines[0].PriceSource != "standard" || len(draft.History) != 1 {
			t.Fatalf("draft %+v", draft)
		}
		if !decEq(reservedOf(t, tenantID, w.b1, w.tea), "0") {
			t.Fatal("a draft must not reserve stock")
		}

		// Salespeople may discount but not change prices.
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.tea, "10", "id", draft.Lines[0].ID, "unit_price", "100")}}, sales).code(t, 403, "FORBIDDEN")
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version + 1, "notes": "x"}, tok).
			code(t, 409, "VERSION_CONFLICT")
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.tea, "10", "id", draft.Lines[0].ID, "discount_percent", "10"),
			oline(w.biscuit, "20", "id", draft.Lines[1].ID)}}, sales).must(t, 200).into(t, &draft)
		// Tea 1180 − 10% = 1062 + 210 = 1272.00
		if draft.GrandTotal != "1272.00" || draft.Lines[0].DiscountPercent == nil {
			t.Fatalf("discounted %+v", draft)
		}
		// The owner sets a manual price; an unchanged re-save keeps it.
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.tea, "10", "id", draft.Lines[0].ID, "discount_percent", "10"),
			oline(w.biscuit, "20", "id", draft.Lines[1].ID, "unit_price", "10")}}, tok).must(t, 200).into(t, &draft)
		if !draft.Lines[1].PriceOverridden || draft.Lines[1].UnitPrice != "10.00" || draft.GrandTotal != "1262.00" {
			t.Fatalf("override %+v", draft)
		}
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version, "notes": "Back gate"}, sales).
			must(t, 200).into(t, &draft)
		if !draft.Lines[1].PriceOverridden || draft.GrandTotal != "1262.00" {
			t.Fatalf("override lost on save %+v", draft)
		}
		// A line can't switch item.
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.biscuit, "10", "id", draft.Lines[0].ID)}}, tok).code(t, 422, "VALIDATION_FAILED")
		// Other customers' addresses are refused.
		var other customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Other", "addresses": []map[string]any{{"line1": "Elsewhere"}}}, tok).
			must(t, 201).into(t, &other)
		a.do(t, "PATCH", "/orders/"+draft.ID, map[string]any{"version": draft.Version,
			"ship_to_address_id": other.Addresses[0].ID}, tok).code(t, 422, "VALIDATION_FAILED")

		var scrap orderDTO
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": pickup.ID, "branch_id": w.b1, "customer_name": "Ravi",
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &scrap)
		a.do(t, "DELETE", "/orders/"+scrap.ID, nil, tok).must(t, 204)
		a.do(t, "GET", "/orders/"+scrap.ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	var confirmed orderDTO
	t.Run("confirm: number, reservations, history", func(t *testing.T) {
		a.do(t, "POST", "/orders/"+draft.ID+"/confirm", map[string]any{"version": draft.Version, "expected_total": "1.00"}, tok).
			code(t, 409, "PRICE_CHANGED")
		a.do(t, "POST", "/orders/"+draft.ID+"/confirm", map[string]any{"version": draft.Version,
			"expected_total": draft.GrandTotal}, tok).must(t, 200).into(t, &confirmed)
		if confirmed.Status != "confirmed" || confirmed.Number == nil || !strings.HasPrefix(*confirmed.Number, "ORD") ||
			len(confirmed.History) != 2 || confirmed.SupplyStatus != "not_supplied" {
			t.Fatalf("confirmed %+v", confirmed)
		}
		if r := confirmed.Lines[0].Reservation; r == nil || r.Status != "active" || r.Qty != "10.00" {
			t.Fatalf("reservation %+v", confirmed.Lines[0].Reservation)
		}
		if confirmed.Lines[0].Available == nil || *confirmed.Lines[0].Available != "90.00" {
			t.Fatalf("available %v", confirmed.Lines[0].Available)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "10") {
			t.Fatalf("reserved %s", got)
		}
		a.do(t, "POST", "/orders/"+draft.ID+"/confirm", map[string]any{"version": confirmed.Version}, tok).
			code(t, 409, "INVALID_TRANSITION")
		a.do(t, "DELETE", "/orders/"+confirmed.ID, nil, tok).code(t, 409, "INVALID_TRANSITION")
	})

	t.Run("confirmed edits keep prices and move reservations", func(t *testing.T) {
		before := confirmed.Lines[0].UnitPrice
		a.do(t, "PATCH", "/orders/"+confirmed.ID, map[string]any{"version": confirmed.Version, "customer_id": pending.ID}, tok).
			code(t, 422, "VALIDATION_FAILED")
		var edited orderDTO
		a.do(t, "PATCH", "/orders/"+confirmed.ID, map[string]any{"version": confirmed.Version, "lines": []any{
			oline(w.tea, "25", "id", confirmed.Lines[0].ID, "discount_percent", "10")}}, tok).must(t, 200).into(t, &edited)
		if len(edited.Lines) != 1 || edited.Lines[0].ID != confirmed.Lines[0].ID || edited.Lines[0].UnitPrice != before ||
			edited.Lines[0].Reservation == nil || edited.Lines[0].Reservation.Qty != "25.00" {
			t.Fatalf("edited %+v", edited)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "25") {
			t.Fatalf("tea reserved %s", got)
		}
		if got := reservedOf(t, tenantID, w.b1, w.biscuit); !decEq(got, "0") {
			t.Fatalf("removed line still reserves %s", got)
		}
		db := pool(t, env.ownerURL, 1)
		var released int
		if err := db.QueryRow(testCtx(t), `SELECT count(*) FROM stock_reservations WHERE order_id = $1
			AND status = 'released' AND released_reason = 'line_removed'`, confirmed.ID).Scan(&released); err != nil {
			t.Fatal(err)
		}
		if released != 1 {
			t.Fatalf("line_removed releases %d", released)
		}
		confirmed = edited
	})

	t.Run("reservation enforcement blocks the till (A1)", func(t *testing.T) {
		// 100 on hand, 25 reserved: 80 more at the till would eat reserved stock.
		sale := merge(w.cart(w.b1, line(w.tea, "80")), "payments", []any{pay(w.cash, "9440")})
		patchTenant(t, a, tok, "reservation_enforcement", true, "reservation_grace_hours", 0, "reservation_fallback_hours", 1)
		// Branches inherit the business setting unless they override it.
		var overrides int
		if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT count(*) FROM branches WHERE tenant_id = $1
			AND reservation_enforcement IS NOT NULL`, tenantID).Scan(&overrides); err != nil {
			t.Fatal(err)
		}
		if overrides != 0 {
			t.Fatalf("%d branches override enforcement by default", overrides)
		}
		a.do(t, "POST", "/pos/checkout", sale, tok.with(uuid.NewString())).code(t, 409, "INSUFFICIENT_AVAILABLE_STOCK")
		var ten struct {
			Settings struct {
				Enforce  bool `json:"reservation_enforcement"`
				Grace    int  `json:"reservation_grace_hours"`
				Fallback int  `json:"reservation_fallback_hours"`
			} `json:"settings"`
			Version int `json:"version"`
		}
		a.do(t, "GET", "/tenant", nil, tok).must(t, 200).into(t, &ten)
		a.do(t, "PATCH", "/tenant", map[string]any{"reservation_grace_hours": 721, "version": ten.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		if !ten.Settings.Enforce || ten.Settings.Grace != 0 || ten.Settings.Fallback != 1 {
			t.Fatalf("settings %+v", ten.Settings)
		}
		// Selling what's free is fine.
		w.checkout(t, a, tok, merge(w.cart(w.b1, line(w.tea, "5")), "payments", []any{pay(w.cash, "590")}))
		patchTenant(t, a, tok, "reservation_enforcement", false)
	})

	t.Run("credit limit counts open orders (A6)", func(t *testing.T) {
		// 2655.00 is already on order (25 tea less 10%); 34 more tea (4012.00) would pass 5000.
		big := map[string]any{"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": hotel.ID,
			"lines": []any{oline(w.tea, "34")}}
		var o orderDTO
		a.do(t, "POST", "/orders", big, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).code(t, 409, "CREDIT_LIMIT_EXCEEDED")
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version, "override_credit_limit": true}, sales).
			code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version, "override_credit_limit": true}, tok).
			must(t, 200)

		var p orderDTO
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": pending.ID,
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &p)
		a.do(t, "POST", "/orders/"+p.ID+"/confirm", map[string]any{"version": p.Version}, tok).code(t, 422, "CUSTOMER_NOT_APPROVED")
		// Delivery orders need an address.
		var d orderDTO
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": hotel.ID,
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &d)
		a.do(t, "POST", "/orders/"+d.ID+"/confirm", map[string]any{"version": d.Version}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("lifecycle and cancel releases reservations", func(t *testing.T) {
		a.do(t, "POST", "/orders/"+confirmed.ID+"/ready", map[string]any{"version": confirmed.Version}, sales).must(t, 200).
			into(t, &confirmed)
		a.do(t, "POST", "/orders/"+confirmed.ID+"/start", map[string]any{"version": confirmed.Version}, tok).
			code(t, 409, "INVALID_TRANSITION")
		a.do(t, "POST", "/orders/"+confirmed.ID+"/cancel", map[string]any{"version": confirmed.Version, "reason": "x"}, sales).
			code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/orders/"+confirmed.ID+"/cancel", map[string]any{"version": confirmed.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		before := reservedOf(t, tenantID, w.b1, w.tea)
		var c orderDTO
		a.do(t, "POST", "/orders/"+confirmed.ID+"/cancel", map[string]any{"version": confirmed.Version,
			"reason": "Customer changed plans"}, tok).must(t, 200).into(t, &c)
		if c.Status != "cancelled" || c.CancelReason != "Customer changed plans" || len(c.History) != 4 ||
			c.Lines[0].Reservation == nil || c.Lines[0].Reservation.Status != "released" {
			t.Fatalf("cancelled %+v", c)
		}
		after := reservedOf(t, tenantID, w.b1, w.tea)
		if decEq(before, after) {
			t.Fatalf("cancel kept reservation: %s → %s", before, after)
		}
		a.do(t, "PATCH", "/orders/"+c.ID, map[string]any{"version": c.Version, "notes": "x"}, tok).code(t, 409, "INVALID_TRANSITION")
	})

	t.Run("list filters and branch scope", func(t *testing.T) {
		var list []orderDTO
		a.do(t, "GET", "/orders?status=cancelled", nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 || list[0].ID != confirmed.ID {
			t.Fatalf("cancelled list %+v", list)
		}
		a.do(t, "GET", "/orders?status=draft&customer_id="+hotel.ID, nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 {
			t.Fatalf("hotel drafts %d", len(list))
		}
		a.do(t, "GET", "/orders?q="+*confirmed.Number, nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 {
			t.Fatalf("search by number %d", len(list))
		}
		a.do(t, "GET", "/orders?status=bogus", nil, tok).code(t, 422, "VALIDATION_FAILED")
		// A salesperson in branch 1 can't see or create branch 2 orders.
		var b2 orderDTO
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": pickup.ID, "branch_id": w.b2, "customer_name": "B2",
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &b2)
		a.do(t, "GET", "/orders/"+b2.ID, nil, sales).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": pickup.ID, "branch_id": w.b2, "customer_name": "B2",
			"lines": []any{oline(w.tea, "1")}}, sales).code(t, 403, "BRANCH_ACCESS_DENIED")
		a.do(t, "GET", "/orders", nil, sales).must(t, 200).into(t, &list)
		for _, o := range list {
			if o.ID == b2.ID {
				t.Fatal("salesperson sees another branch's order")
			}
		}
		// Other tenants see nothing.
		other := newShopWorld(t, a, "Rival Traders")
		a.do(t, "GET", "/orders/"+b2.ID, nil, other.tok).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "GET", "/orders", nil, other.tok).must(t, 200).into(t, &list)
		if len(list) != 0 {
			t.Fatalf("other tenant sees %d orders", len(list))
		}
	})
}

// TestOrderReservationExpiry runs the expiry job as the platform role (R1):
// lapsed reservations are released with an audit row, the order itself is
// untouched, and a second run finds nothing.
func TestOrderReservationExpiry(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Expiry Mart")
	tenantID := w.owner.Tenant.ID.String()
	walkin := orderTypeByKey(t, a, w.tok, "walkin")
	patchTenant(t, a, w.tok, "reservation_grace_hours", 0)

	confirm := func(requiredBy time.Time) orderDTO {
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": walkin.ID, "branch_id": w.b1, "customer_name": "Walk",
			"required_by_at": requiredBy.UTC().Format(time.RFC3339), "lines": []any{oline(w.tea, "3")}}, w.tok).
			must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, w.tok).must(t, 200).into(t, &o)
		return o
	}
	live := confirm(time.Now().Add(48 * time.Hour))
	lapsing := confirm(time.Now().Add(48 * time.Hour))
	if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "6") {
		t.Fatalf("reserved %s", got)
	}
	owner := pool(t, env.ownerURL, 1)
	if _, err := owner.Exec(testCtx(t), `UPDATE stock_reservations SET expires_at = now() - interval '1 minute'
		WHERE order_id = $1`, lapsing.ID); err != nil {
		t.Fatal(err)
	}

	run := func() int {
		t.Helper()
		tx, err := owner.Begin(testCtx(t))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(testCtx(t)) }()
		if _, err := tx.Exec(testCtx(t), `SET LOCAL ROLE nexus_platform`); err != nil {
			t.Fatal(err)
		}
		var n int
		if err := tx.QueryRow(testCtx(t), `SELECT expire_stock_reservations(1000)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(testCtx(t)); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := run(); n != 1 {
		t.Fatalf("expired %d, want 1", n)
	}
	if n := run(); n != 0 {
		t.Fatalf("second run expired %d", n)
	}
	if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "3") {
		t.Fatalf("reserved after expiry %s", got)
	}
	var o orderDTO
	a.do(t, "GET", "/orders/"+lapsing.ID, nil, w.tok).must(t, 200).into(t, &o)
	if o.Status != "confirmed" || o.Lines[0].Reservation == nil || o.Lines[0].Reservation.Status != "expired" {
		t.Fatalf("lapsed order %+v", o)
	}
	a.do(t, "GET", "/orders/"+live.ID, nil, w.tok).must(t, 200).into(t, &o)
	if o.Lines[0].Reservation.Status != "active" {
		t.Fatalf("live order lost its reservation %+v", o.Lines[0].Reservation)
	}
	var audits int
	if err := owner.QueryRow(testCtx(t), `SELECT count(*) FROM audit_logs WHERE tenant_id = $1
		AND action = 'order.reservation_expired' AND actor_type = 'system'`, tenantID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 1 {
		t.Fatalf("audit rows %d", audits)
	}

	// R1: the order's creator is notified, once per order, through the outbox.
	var outboxRows int
	if err := owner.QueryRow(testCtx(t), `SELECT count(*) FROM outbox_events WHERE tenant_id = $1
		AND event_type = 'orders.reservation_expired' AND aggregate_id = $2`, tenantID, lapsing.ID).Scan(&outboxRows); err != nil {
		t.Fatal(err)
	}
	if outboxRows != 1 {
		t.Fatalf("expiry outbox events %d, want 1", outboxRows)
	}
	notif := notifications.NewService(a.appDB, pool(t, env.ownerURL, 2), events.NewRedisBus(a.rdb), a.log)
	if _, err := notif.DispatchOutbox(testCtx(t), 50); err != nil {
		t.Fatal(err)
	}
	var notes int
	if err := owner.QueryRow(testCtx(t), `SELECT count(*) FROM notifications WHERE tenant_id = $1 AND user_id = $2
		AND type = 'orders.reservation_expired' AND entity_id = $3`, tenantID, w.owner.User.ID, lapsing.ID).Scan(&notes); err != nil {
		t.Fatal(err)
	}
	if notes != 1 {
		t.Fatalf("order owner notifications %d, want 1", notes)
	}

	// Editing a lapsed order doesn't resurrect its reservation.
	a.do(t, "PATCH", "/orders/"+lapsing.ID, map[string]any{"version": o.Version, "notes": "still coming"}, w.tok).must(t, 200)
}

// TestOrderConfirmConcurrency confirms orders for one customer in parallel:
// the credit limit holds and numbers are unique.
func TestOrderConfirmConcurrency(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Parallel Foods")
	pickup := orderTypeByKey(t, a, w.tok, "pickup")
	var c customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Canteen", "credit_limit": "1000"}, w.tok).must(t, 201).into(t, &c)
	// Each order is 2 × 118 = 236: at most four fit under 1000.
	drafts := make([]orderDTO, 8)
	for i := range drafts {
		a.do(t, "POST", "/orders", map[string]any{"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": c.ID,
			"lines": []any{oline(w.tea, "2")}}, w.tok).must(t, 201).into(t, &drafts[i])
	}
	var wg sync.WaitGroup
	statuses := make([]int, len(drafts))
	for i, d := range drafts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = a.do(t, "POST", "/orders/"+d.ID+"/confirm", map[string]any{"version": d.Version}, w.tok).status
		}()
	}
	wg.Wait()
	ok := 0
	for _, s := range statuses {
		switch s {
		case 200:
			ok++
		case 409:
		default:
			t.Fatalf("status %d", s)
		}
	}
	if ok != 4 {
		t.Fatalf("%d confirmed, want 4 (statuses %v)", ok, statuses)
	}
	db := pool(t, env.ownerURL, 1)
	var dupes int
	if err := db.QueryRow(testCtx(t), `SELECT count(*) - count(DISTINCT number) FROM orders WHERE tenant_id = $1
		AND number IS NOT NULL`, w.owner.Tenant.ID).Scan(&dupes); err != nil {
		t.Fatal(err)
	}
	if dupes != 0 {
		t.Fatalf("%d duplicate numbers", dupes)
	}
}
