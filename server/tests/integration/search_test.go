//go:build integration

package integration

import (
	"testing"

	"github.com/google/uuid"
)

type searchHitDTO struct {
	Type     string `json:"type"`
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle"`
	Status   string `json:"status"`
	Link     string `json:"link"`
}

type searchResultDTO struct {
	Query string         `json:"query"`
	Types []string       `json:"types"`
	Hits  []searchHitDTO `json:"hits"`
}

type recentSearchDTO struct {
	ID         uuid.UUID `json:"id"`
	Query      string    `json:"query"`
	Types      []string  `json:"types"`
	EntityType string    `json:"entity_type"`
	Label      string    `json:"label"`
	Link       string    `json:"link"`
}

func TestGlobalSearchPermissionsAndBranchScoping(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Search")
	tok := w.tok

	// Staff restricted to branch b1 (salesperson has view on orders, customers, products, billing? Let's check).
	b1Sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	b1Driver := call{token: staffTokenIn(t, a, w.owner, "delivery", w.b1)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Horizon Traders", "type": "business", "credit_limit": "500000",
		"gst_registration": "registered", "gstin": validGSTIN(t, "27AABCH1234K1Z"),
		"addresses": []map[string]any{{"line1": "10 Market", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	dc := orderTypeByKey(t, a, tok, "dc")
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID,
		"lines":              []any{oline(w.tea, "2")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	// Invoice in b1 and another invoice in b2 (same customer name).
	var invB1, invB2 invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "2"}},
	}, tok).must(t, 201).into(t, &invB1)
	a.do(t, "POST", "/invoices/"+invB1.ID+"/finalise", map[string]any{"version": invB1.Version}, tok.with("fin-srch-1")).
		must(t, 200).into(t, &invB1)

	var ord2 orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b2, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID,
		"lines":              []any{oline(w.biscuit, "3")},
	}, tok).must(t, 201).into(t, &ord2)
	a.do(t, "POST", "/orders/"+ord2.ID+"/confirm", map[string]any{"version": ord2.Version}, tok).must(t, 200).into(t, &ord2)
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b2,
		"lines":     []any{map[string]any{"order_id": ord2.ID, "order_item_id": ord2.Lines[0].ID, "qty": "3"}},
	}, tok).must(t, 201).into(t, &invB2)
	a.do(t, "POST", "/invoices/"+invB2.ID+"/finalise", map[string]any{"version": invB2.Version}, tok.with("fin-srch-2")).
		must(t, 200).into(t, &invB2)

	// Receipt in b1.
	a.do(t, "POST", "/payments", map[string]any{
		"branch_id": w.b1, "customer_id": cust.ID, "payment_mode_id": w.upi,
		"amount": "100.00", "reference": "UTR-HORIZON-88",
	}, tok.with("pay-srch-1")).must(t, 201)

	// Owner global search for "Horizon" returns hits across customers, orders, invoices, payments.
	var res searchResultDTO
	a.do(t, "GET", "/search?q=Horizon", nil, tok).must(t, 200).into(t, &res)
	seenTypes := map[string]int{}
	for _, h := range res.Hits {
		seenTypes[h.Type]++
	}
	if seenTypes["customers"] == 0 || seenTypes["orders"] == 0 || seenTypes["invoices"] == 0 || seenTypes["payments"] == 0 {
		t.Fatalf("expected hits across customers/orders/invoices/payments, got %+v", res.Hits)
	}

	// Search by exact product SKU and branch code from newShopWorld.
	var prodRes searchResultDTO
	a.do(t, "GET", "/search?q=TEA-500&types=products", nil, tok).must(t, 200).into(t, &prodRes)
	if len(prodRes.Hits) != 1 || prodRes.Hits[0].Type != "products" {
		t.Fatalf("expected Tea 500g product hit for SKU TEA-500, got %+v", prodRes)
	}
	var branchRes searchResultDTO
	a.do(t, "GET", "/search?q=MAIN&types=branches", nil, tok).must(t, 200).into(t, &branchRes)
	if len(branchRes.Hits) != 1 || branchRes.Hits[0].ID != w.b1 {
		t.Fatalf("expected Main branch hit, got %+v", branchRes)
	}

	// Unknown entity type rejected with 422.
	a.do(t, "GET", "/search?q=test&types=unknown_type", nil, tok).code(t, 422, "VALIDATION_FAILED")

	// Branch scoping: b1 salesperson sees b1 invoice/order, never b2 invoice/order.
	var salesRes searchResultDTO
	a.do(t, "GET", "/search?q=Horizon&types=orders,invoices", nil, b1Sales).must(t, 200).into(t, &salesRes)
	for _, h := range salesRes.Hits {
		if h.ID == ord2.ID || h.ID == invB2.ID {
			t.Fatalf("branch-scoped salesperson must not see b2 hit %+v", h)
		}
	}
	foundB1Order := false
	for _, h := range salesRes.Hits {
		if h.ID == ord.ID {
			foundB1Order = true
		}
	}
	if !foundB1Order {
		t.Fatalf("expected b1 salesperson to find b1 order %s, got %+v", ord.ID, salesRes.Hits)
	}

	// Delivery role has no view permission on customers/orders/invoices/payments -> 0 hits.
	var drvRes searchResultDTO
	a.do(t, "GET", "/search?q=Horizon", nil, b1Driver).must(t, 200).into(t, &drvRes)
	if len(drvRes.Hits) != 0 {
		t.Fatalf("delivery driver must not receive hits for gated entities, got %+v", drvRes.Hits)
	}

	// Tenant isolation: Tenant B sees nothing for "Horizon".
	w2 := newShopWorld(t, a, "Other Co")
	var otherRes searchResultDTO
	a.do(t, "GET", "/search?q=Horizon", nil, w2.tok).must(t, 200).into(t, &otherRes)
	if len(otherRes.Hits) != 0 {
		t.Fatalf("expected 0 hits in other tenant, got %+v", otherRes.Hits)
	}
}

func TestRecentSearchesLifecycle(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Recent")
	tok := w.tok
	staffTok := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}

	a.do(t, "POST", "/search/recent", map[string]any{"query": ""}, tok).code(t, 422, "VALIDATION_FAILED")
	a.do(t, "POST", "/search/recent", map[string]any{"query": "tea", "entity_type": "invalid"}, tok).
		code(t, 422, "VALIDATION_FAILED")

	var r1, r2, r1Again recentSearchDTO
	a.do(t, "POST", "/search/recent", map[string]any{
		"query": "Assam Tea", "types": []string{"products"}, "entity_type": "products", "label": "Assam Tea", "link": "/catalog/products/1",
	}, tok).must(t, 201).into(t, &r1)
	a.do(t, "POST", "/search/recent", map[string]any{
		"query": "INV-001", "types": []string{"invoices"},
	}, tok).must(t, 201).into(t, &r2)
	// Case-insensitive upsert deduplicates "assam tea" and moves it to top.
	a.do(t, "POST", "/search/recent", map[string]any{
		"query": "assam tea", "types": []string{"products"},
	}, tok).must(t, 201).into(t, &r1Again)

	var list []recentSearchDTO
	a.do(t, "GET", "/search/recent", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 2 || list[0].ID != r1.ID {
		t.Fatalf("expected deduplicated recent list with assam tea first, got %+v", list)
	}

	// Per-user isolation: another user cannot see or delete owner's recent item.
	var staffList []recentSearchDTO
	a.do(t, "GET", "/search/recent", nil, staffTok).must(t, 200).into(t, &staffList)
	if len(staffList) != 0 {
		t.Fatalf("expected 0 recent items for other user, got %+v", staffList)
	}
	a.do(t, "DELETE", "/search/recent/"+r2.ID.String(), nil, staffTok).must(t, 404)

	// Delete one + clear all.
	a.do(t, "DELETE", "/search/recent/"+r2.ID.String(), nil, tok).must(t, 204)
	a.do(t, "GET", "/search/recent", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 1 {
		t.Fatalf("expected 1 recent item remaining, got %d", len(list))
	}
	a.do(t, "DELETE", "/search/recent", nil, tok).must(t, 204)
	a.do(t, "GET", "/search/recent", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 0 {
		t.Fatalf("expected 0 recent items after clear, got %d", len(list))
	}
}
