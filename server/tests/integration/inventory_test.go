//go:build integration

package integration

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/shopspring/decimal"
)

type stockDocDTO struct {
	ID       string  `json:"id"`
	Type     string  `json:"type"`
	Number   *string `json:"number"`
	DraftRef string  `json:"draft_ref"`
	Status   string  `json:"status"`
	Version  int     `json:"version"`
	Request  *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"request"`
	Fulfilment *struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"fulfilment"`
	Lines []struct {
		Variant struct {
			ID  string `json:"id"`
			SKU string `json:"sku"`
		} `json:"variant"`
		Qty       string `json:"qty"`
		Direction string `json:"direction"`
	} `json:"lines"`
}

type stockLevelDTO struct {
	Branch struct {
		ID string `json:"id"`
	} `json:"branch"`
	Variant struct {
		ID  string `json:"id"`
		SKU string `json:"sku"`
	} `json:"variant"`
	OnHand       string  `json:"on_hand"`
	Reserved     string  `json:"reserved"`
	Available    string  `json:"available"`
	ReorderLevel *string `json:"reorder_level"`
	LowStock     bool    `json:"low_stock"`
}

type movementDTO struct {
	Type         string `json:"type"`
	Qty          string `json:"qty"`
	BalanceAfter string `json:"balance_after"`
	Source       struct {
		Type   string  `json:"type"`
		Number *string `json:"number"`
	} `json:"source"`
}

// inventoryWorld is a tenant with two branches and three products.
type inventoryWorld struct {
	owner           session
	tok             call
	entity          string
	b1, b2          string
	rice, oil, svc  string // variant ids; svc doesn't track stock
	riceSKU, oilSKU string
	sugarKg         string // weighed in kg (3 decimals)
}

func newInventoryWorld(t *testing.T, a *app, name string) inventoryWorld {
	t.Helper()
	w := inventoryWorld{owner: a.signUp(t, uniqueEmail(strings.ToLower(strings.ReplaceAll(name, " ", "-"))), name)}
	w.tok = call{token: w.owner.AccessToken}
	var ent, b1, b2 idv
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": name + " Pvt Ltd", "tax_regime": "unregistered"},
		w.tok).must(t, 201).into(t, &ent)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "Main", "code": "MAIN"}, w.tok).
		must(t, 201).into(t, &b1)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "Second", "code": "SEC"}, w.tok).
		must(t, 201).into(t, &b2)
	w.entity, w.b1, w.b2 = ent.ID, b1.ID, b2.ID

	unit, _ := catalogBasics(t, a, w.owner.AccessToken)
	var kg idv
	a.do(t, "POST", "/units", map[string]any{"code": "KG", "name": "Kilogram", "decimals_allowed": 3}, w.tok).
		must(t, 201).into(t, &kg)
	product := func(name, sku, unitID string, track bool) string {
		var p productDTO
		a.do(t, "POST", "/products", map[string]any{"name": name, "unit_id": unitID, "track_stock": track,
			"variants": []map[string]any{{"sku": sku, "standard_price": "10"}}}, w.tok).must(t, 201).into(t, &p)
		return p.Variants[0].ID
	}
	w.riceSKU, w.oilSKU = "RICE-1", "OIL-1"
	w.rice = product("Rice 1kg", w.riceSKU, unit.ID, true)
	w.oil = product("Oil 1L", w.oilSKU, unit.ID, true)
	w.svc = product("Gift wrapping", "WRAP", unit.ID, false)
	w.sugarKg = product("Loose sugar", "SUGAR", kg.ID, true)
	return w
}

func line(variant, qty string, dir ...string) map[string]any {
	l := map[string]any{"variant_id": variant, "qty": qty}
	if len(dir) > 0 {
		l["direction"] = dir[0]
	}
	return l
}

func (w inventoryWorld) doc(t *testing.T, a *app, c call, body map[string]any) stockDocDTO {
	t.Helper()
	var d stockDocDTO
	a.do(t, "POST", "/stock-documents", body, c).must(t, 201).into(t, &d)
	return d
}

func (w inventoryWorld) level(t *testing.T, a *app, branch, variant string) stockLevelDTO {
	t.Helper()
	var levels []stockLevelDTO
	a.do(t, "GET", "/inventory/variants/"+variant+"/stock", nil, w.tok).must(t, 200).into(t, &levels)
	for _, l := range levels {
		if l.Branch.ID == branch {
			return l
		}
	}
	t.Fatalf("no level for %s in %s: %+v", variant, branch, levels)
	return stockLevelDTO{}
}

func setNegativePolicy(t *testing.T, a *app, tok call, policy string) {
	t.Helper()
	var ten struct {
		Version int `json:"version"`
	}
	a.do(t, "GET", "/tenant", nil, tok).must(t, 200).into(t, &ten)
	a.do(t, "PATCH", "/tenant", map[string]any{"negative_stock_policy": policy, "version": ten.Version}, tok).must(t, 200)
}

func serial(t *testing.T, number *string) int {
	t.Helper()
	if number == nil {
		t.Fatal("no number")
	}
	i := strings.LastIndexByte(*number, '-')
	n, err := strconv.Atoi((*number)[i+1:])
	if err != nil || !strings.HasPrefix(*number, "ST") {
		t.Fatalf("number %q", *number)
	}
	return n
}

// checkLedger asserts the R1/doc 05 invariant: every balance equals the sum of its movements.
func checkLedger(t *testing.T, tenantID string) {
	t.Helper()
	db := pool(t, env.ownerURL, 1)
	var bad int
	if err := db.QueryRow(testCtx(t), `SELECT count(*) FROM stock_balances b
		WHERE b.tenant_id = $1 AND b.on_hand <> COALESCE((SELECT sum(m.qty) FROM stock_movements m
		  WHERE m.tenant_id = b.tenant_id AND m.branch_id = b.branch_id AND m.variant_id = b.variant_id), 0)`, tenantID).
		Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad != 0 {
		t.Fatalf("%d balances differ from their movements", bad)
	}
}

func TestInventoryDocuments(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newInventoryWorld(t, a, "Stock Co")
	tok := w.tok

	t.Run("opening stock is posted, numbered and shown", func(t *testing.T) {
		d := w.doc(t, a, tok, map[string]any{"type": "opening", "branch_id": w.b1,
			"lines": []any{line(w.rice, "100"), line(w.oil, "20"), line(w.sugarKg, "12.5")}})
		if d.Status != "draft" || d.Number != nil || !strings.HasPrefix(d.DraftRef, "DRAFT-") || d.Lines[0].Direction != "in" {
			t.Fatalf("draft %+v", d)
		}
		a.do(t, "POST", "/stock-documents/"+d.ID+"/post", nil, tok).must(t, 200).into(t, &d)
		if d.Status != "posted" || serial(t, d.Number) != 1 {
			t.Fatalf("posted %+v", d)
		}
		if l := w.level(t, a, w.b1, w.rice); l.OnHand != "100.00" || l.Available != "100.00" || l.Reserved != "0.00" {
			t.Fatalf("rice %+v", l)
		}
		// A second opening for an item with history is refused: use an adjustment.
		d2 := w.doc(t, a, tok, map[string]any{"type": "opening", "branch_id": w.b1, "lines": []any{line(w.rice, "5")}})
		r := a.do(t, "POST", "/stock-documents/"+d2.ID+"/post", nil, tok)
		r.code(t, 409, "OPENING_STOCK_EXISTS")
		a.do(t, "DELETE", "/stock-documents/"+d2.ID, nil, tok).must(t, 204)
		// Posted documents can't be edited or deleted.
		a.do(t, "DELETE", "/stock-documents/"+d.ID, nil, tok).code(t, 409, "INVALID_STATUS")
		a.do(t, "PATCH", "/stock-documents/"+d.ID, map[string]any{"notes": "x", "version": d.Version}, tok).
			code(t, 409, "INVALID_STATUS")
	})

	t.Run("line validation", func(t *testing.T) {
		r := a.do(t, "POST", "/stock-documents", map[string]any{"type": "adjustment", "branch_id": w.b1,
			"document_date": "2999-01-01",
			"lines": []any{line(w.rice, "1.5", "in"), line(w.svc, "1", "out"), line(w.oil, "0", "sideways"),
				line(w.sugarKg, "1.2345", "in"), line(w.rice, "2", "in")}}, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, f := range []string{"document_date", "lines[0].qty", "lines[1].variant_id", "lines[2].qty",
			"lines[2].direction", "lines[3].qty", "lines[4].variant_id"} {
			if _, ok := fields[f]; !ok {
				t.Errorf("no error for %s: %v", f, fields)
			}
		}
		a.do(t, "POST", "/stock-documents", map[string]any{"type": "damage", "branch_id": w.b1,
			"lines": []any{line(w.rice, "1", "in")}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/stock-documents", map[string]any{"type": "transfer", "branch_id": w.b1,
			"to_branch_id": w.b1, "lines": []any{}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("adjustment, damage and production need their rules", func(t *testing.T) {
		adj := w.doc(t, a, tok, map[string]any{"type": "adjustment", "branch_id": w.b1,
			"lines": []any{line(w.rice, "3", "out"), line(w.oil, "2", "in")}})
		a.do(t, "POST", "/stock-documents/"+adj.ID+"/post", nil, tok).code(t, 422, "VALIDATION_FAILED") // reason
		a.do(t, "PATCH", "/stock-documents/"+adj.ID, map[string]any{"reason": "Stock count", "version": adj.Version}, tok).
			must(t, 200)
		a.do(t, "POST", "/stock-documents/"+adj.ID+"/post", nil, tok).must(t, 200).into(t, &adj)
		if serial(t, adj.Number) != 2 {
			t.Fatalf("numbers must be consecutive: %v", *adj.Number)
		}

		dmg := w.doc(t, a, tok, map[string]any{"type": "damage", "branch_id": w.b1, "reason": "Torn bags",
			"lines": []any{line(w.rice, "2")}})
		a.do(t, "POST", "/stock-documents/"+dmg.ID+"/post", nil, tok).must(t, 200)

		prod := w.doc(t, a, tok, map[string]any{"type": "production", "branch_id": w.b1,
			"lines": []any{line(w.oil, "1", "out")}})
		a.do(t, "POST", "/stock-documents/"+prod.ID+"/post", nil, tok).code(t, 422, "NO_OUTPUT")
		a.do(t, "PATCH", "/stock-documents/"+prod.ID, map[string]any{"version": prod.Version,
			"lines": []any{line(w.oil, "1", "out"), line(w.sugarKg, "0.75", "in")}}, tok).must(t, 200)
		a.do(t, "POST", "/stock-documents/"+prod.ID+"/post", nil, tok).must(t, 200)

		if l := w.level(t, a, w.b1, w.rice); l.OnHand != "95.00" {
			t.Fatalf("rice after 100 - 3 - 2: %+v", l)
		}
		if l := w.level(t, a, w.b1, w.oil); l.OnHand != "21.00" {
			t.Fatalf("oil after 20 + 2 - 1: %+v", l)
		}
		if l := w.level(t, a, w.b1, w.sugarKg); l.OnHand != "13.25" {
			t.Fatalf("sugar after 12.5 + 0.75: %+v", l)
		}
		var moves []movementDTO
		a.do(t, "GET", "/inventory/movements?branch_id="+w.b1+"&variant_id="+w.rice, nil, tok).must(t, 200).into(t, &moves)
		if len(moves) != 3 || moves[0].Type != "damage" || moves[0].Qty != "-2.00" || moves[0].BalanceAfter != "95.00" ||
			moves[2].Type != "opening" || moves[0].Source.Type != "stock_document" || moves[0].Source.Number == nil {
			t.Fatalf("movements %+v", moves)
		}
	})

	t.Run("negative stock: warn needs confirmation, block refuses, allow posts", func(t *testing.T) {
		mk := func() stockDocDTO {
			return w.doc(t, a, tok, map[string]any{"type": "damage", "branch_id": w.b1, "reason": "Spilled",
				"lines": []any{line(w.oil, "30")}})
		}
		d := mk()
		r := a.do(t, "POST", "/stock-documents/"+d.ID+"/post", nil, tok)
		r.code(t, 409, "NEGATIVE_STOCK_WARNING")
		lines, _ := r.Error.Details["lines"].([]any)
		first, _ := lines[0].(map[string]any)
		if len(lines) != 1 || first["sku"] != w.oilSKU || first["on_hand"] != "21.00" || first["requested"] != "30.00" {
			t.Fatalf("warning details %+v", r.Error.Details)
		}
		// Nothing was posted and no number was used.
		if l := w.level(t, a, w.b1, w.oil); l.OnHand != "21.00" {
			t.Fatalf("rolled back? %+v", l)
		}

		setNegativePolicy(t, a, tok, "block")
		a.do(t, "POST", "/stock-documents/"+d.ID+"/post", map[string]any{"allow_negative": true}, tok).
			code(t, 409, "INSUFFICIENT_STOCK")

		setNegativePolicy(t, a, tok, "warn")
		var posted stockDocDTO
		a.do(t, "POST", "/stock-documents/"+d.ID+"/post", map[string]any{"allow_negative": true}, tok).must(t, 200).
			into(t, &posted)
		if serial(t, posted.Number) != 5 {
			t.Fatalf("failed attempts must not use numbers: %v", *posted.Number)
		}
		if l := w.level(t, a, w.b1, w.oil); l.OnHand != "-9.00" || l.Available != "-9.00" {
			t.Fatalf("oil %+v", l)
		}
		setNegativePolicy(t, a, tok, "allow")
		a.do(t, "POST", "/stock-documents/"+mk().ID+"/post", nil, tok).must(t, 200)
		setNegativePolicy(t, a, tok, "warn")
	})

	t.Run("transfer: dispatch from one branch, receive at the other", func(t *testing.T) {
		tr := w.doc(t, a, tok, map[string]any{"type": "transfer", "branch_id": w.b1, "to_branch_id": w.b2,
			"lines": []any{line(w.rice, "10")}})
		a.do(t, "POST", "/stock-documents/"+tr.ID+"/receive", nil, tok).code(t, 409, "INVALID_STATUS")
		a.do(t, "POST", "/stock-documents/"+tr.ID+"/post", nil, tok).code(t, 409, "INVALID_ACTION")
		a.do(t, "POST", "/stock-documents/"+tr.ID+"/dispatch", nil, tok).must(t, 200).into(t, &tr)
		if tr.Status != "in_transit" {
			t.Fatalf("dispatched %+v", tr)
		}
		if l := w.level(t, a, w.b1, w.rice); l.OnHand != "85.00" {
			t.Fatalf("source %+v", l)
		}
		if l := w.level(t, a, w.b2, w.rice); l.OnHand != "0.00" {
			t.Fatalf("in transit must not be at the destination yet: %+v", l)
		}
		a.do(t, "POST", "/stock-documents/"+tr.ID+"/receive", nil, tok).must(t, 200).into(t, &tr)
		if l := w.level(t, a, w.b2, w.rice); tr.Status != "received" || l.OnHand != "10.00" {
			t.Fatalf("destination %+v %+v", tr, l)
		}
		a.do(t, "POST", "/stock-documents/"+tr.ID+"/receive", nil, tok).code(t, 409, "INVALID_STATUS")
	})

	t.Run("request: submit, fulfil as a transfer draft, delete puts it back", func(t *testing.T) {
		req := w.doc(t, a, tok, map[string]any{"type": "request", "branch_id": w.b2, "to_branch_id": w.b1,
			"reason": "Weekend rush", "lines": []any{line(w.rice, "5"), line(w.oil, "2")}})
		a.do(t, "POST", "/stock-documents/"+req.ID+"/fulfil", nil, tok).code(t, 409, "INVALID_STATUS")
		a.do(t, "POST", "/stock-documents/"+req.ID+"/submit", nil, tok).must(t, 200).into(t, &req)
		if req.Status != "submitted" || req.Number == nil {
			t.Fatalf("submitted %+v", req)
		}
		var tr stockDocDTO
		a.do(t, "POST", "/stock-documents/"+req.ID+"/fulfil", nil, tok).must(t, 201).into(t, &tr)
		if tr.Type != "transfer" || tr.Status != "draft" || tr.Request == nil || tr.Request.ID != req.ID ||
			tr.Request.Status != "fulfilled" || len(tr.Lines) != 2 || tr.Lines[0].Direction != "out" {
			t.Fatalf("fulfilment %+v", tr)
		}
		a.do(t, "DELETE", "/stock-documents/"+tr.ID, nil, tok).must(t, 204)
		a.do(t, "GET", "/stock-documents/"+req.ID, nil, tok).must(t, 200).into(t, &req)
		if req.Status != "submitted" || req.Fulfilment != nil {
			t.Fatalf("after deleting the transfer draft %+v", req)
		}
		a.do(t, "POST", "/stock-documents/"+req.ID+"/reject", map[string]any{"reason": ""}, tok).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/stock-documents/"+req.ID+"/reject", map[string]any{"reason": "Short ourselves"}, tok).must(t, 200).
			into(t, &req)
		if req.Status != "rejected" {
			t.Fatalf("rejected %+v", req)
		}
		a.do(t, "POST", "/stock-documents/"+req.ID+"/cancel", nil, tok).code(t, 409, "INVALID_STATUS")
	})

	t.Run("stock list, low stock and reorder levels", func(t *testing.T) {
		a.do(t, "PUT", "/inventory/reorder-levels", map[string]any{"branch_id": w.b1, "items": []any{
			map[string]any{"variant_id": w.rice, "reorder_level": "90"},
			map[string]any{"variant_id": w.oil, "reorder_level": "5"},
		}}, tok).must(t, 204)
		var levels []stockLevelDTO
		r := a.do(t, "GET", "/inventory/stock?branch_id="+w.b1+"&sort=sku", nil, tok).must(t, 200)
		r.into(t, &levels)
		// Tracked items only (not the gift wrapping), including ones never stocked here.
		if r.Meta.Total != 3 || levels[0].Variant.SKU != w.oilSKU || !levels[0].LowStock || levels[1].Variant.SKU != w.riceSKU ||
			!levels[1].LowStock || levels[1].ReorderLevel == nil || *levels[1].ReorderLevel != "90.00" {
			t.Fatalf("levels %+v", levels)
		}
		a.do(t, "GET", "/inventory/stock?branch_id="+w.b1+"&low_stock=true", nil, tok).must(t, 200).into(t, &levels)
		if len(levels) != 2 {
			t.Fatalf("low stock %+v", levels)
		}
		a.do(t, "PUT", "/inventory/reorder-levels", map[string]any{"branch_id": w.b1, "items": []any{
			map[string]any{"variant_id": w.rice, "reorder_level": nil}}}, tok).must(t, 204)
		a.do(t, "GET", "/inventory/stock?branch_id="+w.b1+"&low_stock=true", nil, tok).must(t, 200).into(t, &levels)
		if len(levels) != 1 || levels[0].Variant.SKU != w.oilSKU {
			t.Fatalf("after clearing %+v", levels)
		}
		a.do(t, "GET", "/inventory/stock", nil, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PUT", "/inventory/reorder-levels", map[string]any{"branch_id": w.b1, "items": []any{
			map[string]any{"variant_id": w.svc, "reorder_level": "1"}}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("posted documents can't be deleted, even directly", func(t *testing.T) {
		db := pool(t, env.ownerURL, 1)
		_, err := db.Exec(testCtx(t), `DELETE FROM stock_documents WHERE tenant_id = $1 AND status <> 'draft'`,
			w.owner.Tenant.ID)
		if pgCode(err) != "23001" {
			t.Fatalf("expected restrict_violation, got %v", err)
		}
	})

	checkLedger(t, w.owner.Tenant.ID.String())
}

func TestInventoryBranchScopeAndIsolation(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newInventoryWorld(t, a, "Scoped Stock")
	opening := w.doc(t, a, w.tok, map[string]any{"type": "opening", "branch_id": w.b2, "lines": []any{line(w.rice, "7")}})
	a.do(t, "POST", "/stock-documents/"+opening.ID+"/post", nil, w.tok).must(t, 200)

	// An inventory manager limited to the first branch.
	staff := a.signUp(t, uniqueEmail("stock-staff"), "Staff Home")
	addMember(t, w.owner.Tenant.ID, staff.User.ID, "inventory_manager", w.b1)
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": w.owner.Tenant.ID},
		call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
	tok := call{token: sw.AccessToken}

	a.do(t, "GET", "/inventory/stock?branch_id="+w.b2, nil, tok).code(t, 403, "BRANCH_ACCESS_DENIED")
	a.do(t, "GET", "/stock-documents/"+opening.ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "POST", "/stock-documents", map[string]any{"type": "adjustment", "branch_id": w.b2,
		"lines": []any{line(w.rice, "1", "in")}}, tok).code(t, 403, "BRANCH_ACCESS_DENIED")
	var list []stockDocDTO
	a.do(t, "GET", "/stock-documents", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 0 {
		t.Fatalf("documents of another branch leaked: %+v", list)
	}
	var levels []stockLevelDTO
	a.do(t, "GET", "/inventory/variants/"+w.rice+"/stock", nil, tok).must(t, 200).into(t, &levels)
	if len(levels) != 1 || levels[0].Branch.ID != w.b1 {
		t.Fatalf("variant stock across branches leaked: %+v", levels)
	}

	// They can send a transfer from their branch, but receiving it needs the other branch.
	tr := w.doc(t, a, tok, map[string]any{"type": "transfer", "branch_id": w.b1, "to_branch_id": w.b2,
		"lines": []any{line(w.oil, "1")}})
	a.do(t, "POST", "/stock-documents/"+tr.ID+"/dispatch", map[string]any{"allow_negative": true}, tok).must(t, 200)
	a.do(t, "POST", "/stock-documents/"+tr.ID+"/receive", nil, tok).code(t, 403, "BRANCH_ACCESS_DENIED")
	a.do(t, "POST", "/stock-documents/"+tr.ID+"/receive", nil, w.tok).must(t, 200)

	// A cashier can look but not change stock.
	cashierUser := a.signUp(t, uniqueEmail("stock-cashier"), "Cashier Home")
	addMember(t, w.owner.Tenant.ID, cashierUser.User.ID, "cashier", w.b1)
	var cs session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": w.owner.Tenant.ID},
		call{token: cashierUser.AccessToken}).must(t, 200).into(t, &cs)
	cashier := call{token: cs.AccessToken}
	a.do(t, "GET", "/inventory/stock?branch_id="+w.b1, nil, cashier).must(t, 200)
	a.do(t, "POST", "/stock-documents", map[string]any{"type": "damage", "branch_id": w.b1,
		"lines": []any{line(w.rice, "1")}}, cashier).code(t, 403, "FORBIDDEN")

	// Another business sees none of it.
	other := a.signUp(t, uniqueEmail("stock-other"), "Other Stock")
	oc := call{token: other.AccessToken}
	a.do(t, "GET", "/stock-documents/"+opening.ID, nil, oc).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/inventory/variants/"+w.rice+"/stock", nil, oc).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/inventory/stock?branch_id="+w.b1, nil, oc).code(t, 422, "VALIDATION_FAILED")
	a.do(t, "POST", "/stock-documents", map[string]any{"type": "opening", "branch_id": w.b1,
		"lines": []any{line(w.rice, "1")}}, oc).code(t, 422, "VALIDATION_FAILED")
}

// TestInventoryConcurrency is the Phase 5 exit check: parallel postings on one
// item never lose an update, "block" never oversells, and numbers stay gap-free.
func TestInventoryConcurrency(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newInventoryWorld(t, a, "Busy Stock")
	opening := w.doc(t, a, w.tok, map[string]any{"type": "opening", "branch_id": w.b1, "lines": []any{line(w.rice, "10")}})
	a.do(t, "POST", "/stock-documents/"+opening.ID+"/post", nil, w.tok).must(t, 200)
	setNegativePolicy(t, a, w.tok, "block")

	const n = 50
	docs := make([]string, n)
	for i := range docs {
		docs[i] = w.doc(t, a, w.tok, map[string]any{"type": "damage", "branch_id": w.b1, "reason": fmt.Sprintf("Lost %d", i),
			"lines": []any{line(w.rice, "1")}}).ID
	}
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		ok      int
		refused int
		numbers = map[int]bool{1: true} // the opening stock
	)
	for _, id := range docs {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			r := a.do(t, "POST", "/stock-documents/"+id+"/post", nil, w.tok)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case r.status == 200:
				var d stockDocDTO
				r.into(t, &d)
				ok++
				numbers[serial(t, d.Number)] = true
			case r.status == 409 && r.Error.Code == "INSUFFICIENT_STOCK":
				refused++
			default:
				t.Errorf("unexpected %d %s", r.status, r.Error.Code)
			}
		}(id)
	}
	wg.Wait()
	if ok != 10 || refused != n-10 {
		t.Fatalf("posted %d, refused %d; want 10 and %d", ok, refused, n-10)
	}
	for i := 1; i <= ok+1; i++ {
		if !numbers[i] {
			t.Fatalf("numbers have a gap at %d: %v", i, numbers)
		}
	}
	if l := w.level(t, a, w.b1, w.rice); l.OnHand != "0.00" {
		t.Fatalf("on hand %+v", l)
	}

	// Mixed ins and outs under "allow": the balance is exactly their sum.
	setNegativePolicy(t, a, w.tok, "allow")
	want := decimal.Zero
	ids := make([]string, 40)
	for i := range ids {
		dir, qty := "in", decimal.NewFromInt(int64(i%7+1))
		if i%3 == 0 {
			dir = "out"
			want = want.Sub(qty)
		} else {
			want = want.Add(qty)
		}
		ids[i] = w.doc(t, a, w.tok, map[string]any{"type": "adjustment", "branch_id": w.b1, "reason": "Count",
			"lines": []any{line(w.oil, qty.String(), dir), line(w.rice, "1", "in")}}).ID
	}
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			a.do(t, "POST", "/stock-documents/"+id+"/post", nil, w.tok).must(t, 200)
		}(id)
	}
	wg.Wait()
	if l := w.level(t, a, w.b1, w.oil); l.OnHand != want.StringFixed(2) {
		t.Fatalf("oil %s, want %s", l.OnHand, want.StringFixed(2))
	}
	if l := w.level(t, a, w.b1, w.rice); l.OnHand != "40.00" {
		t.Fatalf("rice %+v", l)
	}
	checkLedger(t, w.owner.Tenant.ID.String())
}
