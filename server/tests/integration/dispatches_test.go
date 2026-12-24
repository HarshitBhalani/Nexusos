//go:build integration

package integration

import (
	"sync"
	"testing"
)

type dispatchDTO struct {
	ID            string  `json:"id"`
	Number        string  `json:"number"`
	SupplyStatus  string  `json:"supply_status"`
	StockPostedAt *string `json:"stock_posted_at"`
	InvoiceID     *string `json:"invoice_id"`
	InvoiceNumber *string `json:"invoice_number"`
	Version       int     `json:"version"`
	Lines         []struct {
		ID          string `json:"id"`
		OrderID     string `json:"order_id"`
		OrderItemID string `json:"order_item_id"`
		Qty         string `json:"qty"`
	} `json:"lines"`
}

func stockOnHandOf(t *testing.T, tenantID, branch, variant string) string {
	t.Helper()
	var oh string
	if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT COALESCE((SELECT on_hand FROM stock_balances
			WHERE tenant_id = $1 AND branch_id = $2 AND variant_id = $3), 0)::text`,
		tenantID, branch, variant).Scan(&oh); err != nil {
		t.Fatal(err)
	}
	return oh
}

func TestOrderDispatchAndHandover(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Dispatch Traders")
	tok := w.tok
	tenantID := w.owner.Tenant.ID.String()

	dc := orderTypeByKey(t, a, tok, "dc")
	cod := orderTypeByKey(t, a, tok, "cod")
	pickup := orderTypeByKey(t, a, tok, "pickup")
	walkin := orderTypeByKey(t, a, tok, "walkin")
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Galaxy Mart", "type": "business", "credit_limit": "100000",
		"addresses": []map[string]any{{"line1": "10 Market St", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	confirmOrder := func(typeID string, custID *string, custName string, shipTo *string, lines ...any) orderDTO {
		body := map[string]any{"order_type_id": typeID, "branch_id": w.b1, "lines": lines}
		if custID != nil {
			body["customer_id"] = *custID
		} else {
			body["customer_name"] = custName
		}
		if shipTo != nil {
			body["ship_to_address_id"] = *shipTo
		}
		var o orderDTO
		a.do(t, "POST", "/orders", body, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		return o
	}

	t.Run("DC partial dispatch, invoice at dispatch (R9/R10), stock deduction at delivery (C2)", func(t *testing.T) {
		ord := confirmOrder(dc.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "10"))
		itemID := ord.Lines[0].ID
		startOH := stockOnHandOf(t, tenantID, w.b1, w.tea)

		// Dispatch 4 of 10 with idempotency replay check.
		key := "disp-" + ord.ID
		req := map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "4"}},
		}
		var d1, d1Replay dispatchDTO
		a.do(t, "POST", "/dispatches", req, tok.with(key)).must(t, 201).into(t, &d1)
		r2 := a.do(t, "POST", "/dispatches", req, tok.with(key)).must(t, 201)
		if r2.header.Get("Idempotent-Replayed") != "true" {
			t.Fatalf("expected Idempotent-Replayed=true, got %q", r2.header.Get("Idempotent-Replayed"))
		}
		r2.into(t, &d1Replay)
		if d1.ID != d1Replay.ID || d1.InvoiceID == nil || d1.StockPostedAt != nil || d1.SupplyStatus != "in_transit" {
			t.Fatalf("dispatch1 %+v (replay=%+v)", d1, d1Replay)
		}
		// DC must NOT deduct stock at dispatch; reservation stays 10.
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, startOH) {
			t.Fatalf("DC deducted stock at dispatch: %s -> %s", startOH, got)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "10") {
			t.Fatalf("reserved changed at DC dispatch: %s", got)
		}

		// Dispatched/invoiced order cannot be transferred (R3).
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": ord.Version + 1}, tok).
			code(t, 409, "TRANSFER_NOT_ELIGIBLE")

		// Over-dispatch refused (R10).
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "7"}},
		}, tok.with("over-"+ord.ID)).code(t, 409, "OVER_DISPATCH")

		// Deliver dispatch 1: deducts 4 units (C2) and lowers reservation to 6.
		a.do(t, "POST", "/dispatches/"+d1.ID+"/deliver", map[string]any{"version": d1.Version}, tok).
			must(t, 200).into(t, &d1)
		if d1.SupplyStatus != "supplied" || d1.StockPostedAt == nil {
			t.Fatalf("delivered d1 %+v", d1)
		}
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "96") {
			t.Fatalf("on_hand after DC delivery1 %s, want 96", got)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "6") {
			t.Fatalf("reserved after DC delivery1 %s, want 6", got)
		}
		var mid struct {
			Status        string `json:"status"`
			SupplyStatus  string `json:"supply_status"`
			InvoiceStatus string `json:"invoice_status"`
		}
		a.do(t, "GET", "/orders/"+ord.ID, nil, tok).must(t, 200).into(t, &mid)
		if mid.SupplyStatus != "partially_supplied" || mid.InvoiceStatus != "partial" || mid.Status != "in_progress" {
			t.Fatalf("mid order %+v", mid)
		}

		// Dispatch and deliver remaining 6.
		var d2 dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "6"}},
		}, tok.with("disp2-"+ord.ID)).must(t, 201).into(t, &d2)
		a.do(t, "POST", "/dispatches/"+d2.ID+"/deliver", map[string]any{"version": d2.Version}, tok).must(t, 200)

		a.do(t, "GET", "/orders/"+ord.ID, nil, tok).must(t, 200).into(t, &mid)
		if mid.SupplyStatus != "supplied" || mid.InvoiceStatus != "full" || mid.Status != "completed" {
			t.Fatalf("final DC order %+v", mid)
		}
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "90") {
			t.Fatalf("on_hand after DC delivery2 %s, want 90", got)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "0") {
			t.Fatalf("reserved after DC delivery2 %s, want 0", got)
		}
	})

	t.Run("COD consolidated dispatch deducts at dispatch (C2/R10) even with enforcement on", func(t *testing.T) {
		patchTenant(t, a, tok, "reservation_enforcement", true)
		defer patchTenant(t, a, tok, "reservation_enforcement", false)

		o1 := confirmOrder(cod.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "3"))
		o2 := confirmOrder(cod.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "2"))

		var dsp dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines": []any{
				map[string]any{"order_id": o1.ID, "order_item_id": o1.Lines[0].ID, "qty": "3"},
				map[string]any{"order_id": o2.ID, "order_item_id": o2.Lines[0].ID, "qty": "2"},
			},
		}, tok.with("cod-consol")).must(t, 201).into(t, &dsp)
		if dsp.StockPostedAt == nil || dsp.InvoiceID == nil || len(dsp.Lines) != 2 {
			t.Fatalf("COD dispatch %+v", dsp)
		}
		// 90 -> 85 immediately at dispatch; reserved dropped 5 -> 0.
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "85") {
			t.Fatalf("on_hand after COD dispatch %s, want 85", got)
		}
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "0") {
			t.Fatalf("reserved after COD dispatch %s, want 0", got)
		}
		// Deliver must not deduct stock a second time.
		a.do(t, "POST", "/dispatches/"+dsp.ID+"/deliver", map[string]any{"version": dsp.Version}, tok).must(t, 200)
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "85") {
			t.Fatalf("on_hand changed on COD deliver %s", got)
		}
		var s1, s2 orderDTO
		a.do(t, "GET", "/orders/"+o1.ID, nil, tok).must(t, 200).into(t, &s1)
		a.do(t, "GET", "/orders/"+o2.ID, nil, tok).must(t, 200).into(t, &s2)
		if s1.Status != "completed" || s2.Status != "completed" {
			t.Fatalf("consolidated orders %s / %s", s1.Status, s2.Status)
		}
	})

	t.Run("Pickup and walk-in handover deduct at handover and invoice (C2/R9)", func(t *testing.T) {
		p := confirmOrder(pickup.ID, &cust.ID, "", nil, oline(w.tea, "2"))
		// Pickup cannot use /dispatches.
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": p.ID, "order_item_id": p.Lines[0].ID, "qty": "2"}},
		}, tok.with("bad-pickup")).code(t, 409, "INVALID_TRANSITION")

		a.do(t, "POST", "/orders/"+p.ID+"/handover", map[string]any{"version": p.Version}, tok.with("ho-p-"+p.ID)).
			must(t, 200).into(t, &p)
		if p.Status != "completed" || p.SupplyStatus != "supplied" {
			t.Fatalf("pickup handover %+v", p)
		}
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "83") {
			t.Fatalf("on_hand after pickup %s, want 83", got)
		}

		// Walk-in bulk order requires full payment at handover.
		wk := confirmOrder(walkin.ID, nil, "Cash Buyer", nil, oline(w.tea, "1"))
		a.do(t, "POST", "/orders/"+wk.ID+"/handover", map[string]any{"version": wk.Version}, tok.with("ho-wk-unpaid")).
			code(t, 422, "PAYMENT_INCOMPLETE")
		a.do(t, "POST", "/orders/"+wk.ID+"/handover", map[string]any{
			"version":  wk.Version,
			"payments": []any{pay(w.cash, "118.00")},
		}, tok.with("ho-wk-paid")).must(t, 200).into(t, &wk)
		if wk.Status != "completed" || wk.SupplyStatus != "supplied" {
			t.Fatalf("walkin handover %+v", wk)
		}
		if got := stockOnHandOf(t, tenantID, w.b1, w.tea); !decEq(got, "82") {
			t.Fatalf("on_hand after walkin %s, want 82", got)
		}
	})

	t.Run("R9 earlier issuance at order_confirm and early invoicing (A3/R3)", func(t *testing.T) {
		// Cannot configure issuance later than legal point.
		a.do(t, "POST", "/order-types", map[string]any{
			"key": "bad_late", "name": "Bad Late",
			"stock_deduction_point": "delivery", "invoice_issuance_point": "handover",
		}, tok).code(t, 422, "VALIDATION_FAILED")

		var prepaid orderTypeDTO
		a.do(t, "POST", "/order-types", map[string]any{
			"key": "prepaid_dc", "name": "Prepaid DC",
			"stock_deduction_point": "delivery", "invoice_issuance_point": "order_confirm",
		}, tok).must(t, 201).into(t, &prepaid)
		if prepaid.InvoiceIssuancePoint != "order_confirm" {
			t.Fatalf("prepaid type %+v", prepaid)
		}

		// Confirming prepaid_dc immediately finalises the invoice.
		pre := confirmOrder(prepaid.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "2"))
		var check struct {
			InvoiceStatus string `json:"invoice_status"`
		}
		a.do(t, "GET", "/orders/"+pre.ID, nil, tok).must(t, 200).into(t, &check)
		if check.InvoiceStatus != "full" {
			t.Fatalf("prepaid_dc not invoiced at confirm: %+v", check)
		}
		// Dispatching prepaid_dc creates no duplicate invoice.
		var pd dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": pre.ID, "order_item_id": pre.Lines[0].ID, "qty": "2"}},
		}, tok.with("pre-dsp-"+pre.ID)).must(t, 201).into(t, &pd)
		if pd.InvoiceID != nil {
			t.Fatalf("prepaid_dc created duplicate invoice %s", *pd.InvoiceID)
		}
		a.do(t, "POST", "/dispatches/"+pd.ID+"/deliver", map[string]any{"version": pd.Version}, tok).must(t, 200)

		// Early invoice (A3, R3): salesperson denied, manager succeeds, locks transfer.
		earlyOrd := confirmOrder(dc.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "5"))
		earlyBody := map[string]any{
			"branch_id": w.b1, "reason": "Customer needs tax invoice before shipment",
			"lines": []any{map[string]any{"order_id": earlyOrd.ID, "order_item_id": earlyOrd.Lines[0].ID, "qty": "3"}},
		}
		a.do(t, "POST", "/invoices/early", earlyBody, sales.with("early-deny")).code(t, 403, "FORBIDDEN")
		var inv struct {
			ID          string `json:"id"`
			IsEarly     bool   `json:"is_early"`
			EarlyReason string `json:"early_reason"`
		}
		a.do(t, "POST", "/invoices/early", earlyBody, tok.with("early-ok")).must(t, 201).into(t, &inv)
		if !inv.IsEarly || inv.EarlyReason == "" {
			t.Fatalf("early invoice %+v", inv)
		}
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/transfers", map[string]any{
			"to_branch_id": w.b2, "version": earlyOrd.Version + 1,
		}, tok).code(t, 409, "TRANSFER_NOT_ELIGIBLE")

		// Dispatching all 5 invoices only the remaining 2!
		var ed dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": earlyOrd.ID, "order_item_id": earlyOrd.Lines[0].ID, "qty": "5"}},
		}, tok.with("early-dsp")).must(t, 201).into(t, &ed)
		if ed.InvoiceID == nil {
			t.Fatal("expected dispatch invoice for remaining 2 units")
		}
		var remInv struct {
			GrandTotal string `json:"grand_total"`
		}
		a.do(t, "GET", "/invoices/"+*ed.InvoiceID, nil, tok).must(t, 200).into(t, &remInv)
		if remInv.GrandTotal != "236.00" {
			t.Fatalf("remaining invoice total %s, want 236.00 (2 × 118)", remInv.GrandTotal)
		}

		// Supply status can be marked uncertain with permission + reason.
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/supply-status", map[string]any{
			"supply_status": "uncertain", "reason": "Driver unreachable", "version": earlyOrd.Version + 2,
		}, sales).code(t, 403, "FORBIDDEN")
		var uo orderDTO
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/supply-status", map[string]any{
			"supply_status": "uncertain", "reason": "Driver unreachable", "version": earlyOrd.Version + 2,
		}, tok).must(t, 200).into(t, &uo)
		if uo.SupplyStatus != "uncertain" {
			t.Fatalf("supply status %s", uo.SupplyStatus)
		}

		// R3: a reviewer resolves it; supply status is derived from the dispatches again.
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/supply-status", map[string]any{
			"supply_status": "resolved", "reason": "Driver confirmed goods on truck", "version": uo.Version,
		}, sales).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/supply-status", map[string]any{
			"supply_status": "resolved", "reason": "Driver confirmed goods on truck", "version": uo.Version,
		}, tok).must(t, 200).into(t, &uo)
		if uo.SupplyStatus == "uncertain" || uo.SupplyStatus == "" {
			t.Fatalf("supply status after resolve %q", uo.SupplyStatus)
		}
		a.do(t, "POST", "/orders/"+earlyOrd.ID+"/supply-status", map[string]any{
			"supply_status": "resolved", "reason": "Again", "version": uo.Version,
		}, tok).code(t, 409, "INVALID_TRANSITION")
	})

	t.Run("concurrent partial dispatches never exceed ordered qty (R10)", func(t *testing.T) {
		ord := confirmOrder(dc.ID, &cust.ID, "", &cust.Addresses[0].ID, oline(w.tea, "10"))
		var wg sync.WaitGroup
		statuses := make([]int, 2)
		for i := range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[i] = a.do(t, "POST", "/dispatches", map[string]any{
					"branch_id": w.b1,
					"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "6"}},
				}, tok.with("conc-dsp-"+string(rune('a'+i))+"-"+ord.ID)).status
			}()
		}
		wg.Wait()
		ok, conflict := 0, 0
		for _, s := range statuses {
			switch s {
			case 201:
				ok++
			case 409:
				conflict++
			default:
				t.Fatalf("unexpected status %d", s)
			}
		}
		if ok != 1 || conflict != 1 {
			t.Fatalf("want 1×201 and 1×409, got %v", statuses)
		}
	})
}

// R6: when the supplier delivers, place of supply is where the movement ends
// (the ship-to state), not the branch. An out-of-state delivery is IGST on the
// order and on the dispatch invoice; the same customer collecting at the
// branch stays intra-state.
func TestDeliveryOrderPlaceOfSupply(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Interstate Traders")
	tok := w.tok
	dc := orderTypeByKey(t, a, tok, "dc")
	pickup := orderTypeByKey(t, a, tok, "pickup")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Bengaluru Retail", "type": "business", "credit_limit": "100000", "state_code": "27",
		"addresses": []map[string]any{
			{"label": "Head office", "line1": "1 Nariman Pt", "city": "Mumbai", "state_code": "27", "is_default_billing": true},
			{"label": "Store", "line1": "5 MG Road", "city": "Bengaluru", "state_code": "29"},
		},
	}, tok).must(t, 201).into(t, &cust)
	var storeAddr string
	for _, ad := range cust.Addresses {
		if ad.Line1 == "5 MG Road" {
			storeAddr = ad.ID
		}
	}
	if storeAddr == "" {
		t.Fatalf("no Karnataka address in %+v", cust.Addresses)
	}

	type taxView struct {
		PlaceOfSupplyState string `json:"place_of_supply_state"`
		InterState         bool   `json:"inter_state"`
		CGSTTotal          string `json:"cgst_total"`
		IGSTTotal          string `json:"igst_total"`
	}
	create := func(typeID string, shipTo *string) (orderDTO, taxView) {
		body := map[string]any{"order_type_id": typeID, "branch_id": w.b1, "customer_id": cust.ID,
			"lines": []any{oline(w.tea, "2")}}
		if shipTo != nil {
			body["ship_to_address_id"] = *shipTo
		}
		var o orderDTO
		a.do(t, "POST", "/orders", body, tok).must(t, 201).into(t, &o)
		r := a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200)
		r.into(t, &o)
		var tv taxView
		r.into(t, &tv)
		return o, tv
	}

	ord, tv := create(dc.ID, &storeAddr)
	if tv.PlaceOfSupplyState != "29" || !tv.InterState || decEq(tv.IGSTTotal, "0") || !decEq(tv.CGSTTotal, "0") {
		t.Fatalf("delivery to Karnataka should be IGST with place of supply 29, got %+v", tv)
	}

	var d dispatchDTO
	a.do(t, "POST", "/dispatches", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "2"}},
	}, tok.with("disp-pos-"+ord.ID)).must(t, 201).into(t, &d)
	if d.InvoiceID == nil {
		t.Fatalf("expected a dispatch invoice, got %+v", d)
	}
	var inv taxView
	a.do(t, "GET", "/invoices/"+*d.InvoiceID, nil, tok).must(t, 200).into(t, &inv)
	if inv.PlaceOfSupplyState != "29" || !inv.InterState || decEq(inv.IGSTTotal, "0") {
		t.Fatalf("dispatch invoice should carry IGST with place of supply 29, got %+v", inv)
	}

	// Collected at the branch: over-the-counter rules, intra-state.
	_, tvPick := create(pickup.ID, nil)
	if tvPick.PlaceOfSupplyState != "27" || tvPick.InterState || decEq(tvPick.CGSTTotal, "0") {
		t.Fatalf("pickup at the Maharashtra branch should be intra-state, got %+v", tvPick)
	}
}
