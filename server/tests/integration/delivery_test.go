//go:build integration

package integration

import (
	"bytes"
	"testing"
)

type driverDTO struct {
	ID            string  `json:"id"`
	MembershipID  *string `json:"membership_id"`
	Name          string  `json:"name"`
	Phone         string  `json:"phone"`
	VehicleNumber string  `json:"vehicle_number"`
	Active        bool    `json:"active"`
	Version       int     `json:"version"`
	Branches      []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"branches"`
}

type deliveryStopDTO struct {
	ID              string  `json:"id"`
	RunID           string  `json:"run_id"`
	Sequence        int     `json:"sequence"`
	Status          string  `json:"status"`
	DispatchID      string  `json:"dispatch_id"`
	DispatchNumber  string  `json:"dispatch_number"`
	SupplyStatus    string  `json:"supply_status"`
	ProofFileID     *string `json:"proof_file_id"`
	SignatureFileID *string `json:"signature_file_id"`
	CodExpected     string  `json:"cod_expected"`
	CodCollected    string  `json:"cod_collected"`
	CodPaymentID    *string `json:"cod_payment_id"`
	InvoiceID       *string `json:"invoice_id"`
	FailureReason   string  `json:"failure_reason"`
	Version         int     `json:"version"`
	Returns         []struct {
		VariantID string `json:"variant_id"`
		Qty       string `json:"qty"`
		Reason    string `json:"reason"`
	} `json:"returns"`
}

type deliveryRunDTO struct {
	ID             string            `json:"id"`
	Number         string            `json:"number"`
	Status         string            `json:"status"`
	StopCount      int               `json:"stop_count"`
	DeliveredCount int               `json:"delivered_count"`
	FailedCount    int               `json:"failed_count"`
	Version        int               `json:"version"`
	Stops          []deliveryStopDTO `json:"stops"`
}

type dailySheetDTO struct {
	Run     deliveryRunDTO `json:"run"`
	Summary struct {
		TotalStops        int    `json:"total_stops"`
		PendingStops      int    `json:"pending_stops"`
		DeliveredStops    int    `json:"delivered_stops"`
		FailedStops       int    `json:"failed_stops"`
		TotalCodExpected  string `json:"total_cod_expected"`
		TotalCodCollected string `json:"total_cod_collected"`
		ItemTotals        []struct {
			VariantID    string `json:"variant_id"`
			TotalQty     string `json:"total_qty"`
			DeliveredQty string `json:"delivered_qty"`
			ReturnedQty  string `json:"returned_qty"`
			DamagedQty   string `json:"damaged_qty"`
		} `json:"item_totals"`
	} `json:"summary"`
}

type myStopDTO struct {
	RunID     string          `json:"run_id"`
	RunNumber string          `json:"run_number"`
	Stop      deliveryStopDTO `json:"stop"`
}

func staffWithMembership(t *testing.T, a *app, owner session, roleKey string, branches ...string) (string, string) {
	t.Helper()
	staff := a.signUp(t, uniqueEmail(roleKey), roleKey+" home")
	addMember(t, owner.Tenant.ID, staff.User.ID, roleKey, branches...)
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID}, call{token: staff.AccessToken}).
		must(t, 200).into(t, &sw)
	var mid string
	if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t),
		`SELECT id::text FROM memberships WHERE tenant_id = $1 AND user_id = $2`,
		owner.Tenant.ID, staff.User.ID).Scan(&mid); err != nil {
		t.Fatal(err)
	}
	return sw.AccessToken, mid
}

func orderReservationQty(t *testing.T, tenantID, orderItemID string) string {
	t.Helper()
	var q string
	if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT COALESCE((SELECT SUM(qty) FROM stock_reservations
		WHERE tenant_id = $1 AND order_item_id = $2 AND status = 'active'), 0)::text`,
		tenantID, orderItemID).Scan(&q); err != nil {
		t.Fatal(err)
	}
	return q
}

func TestDeliveryRunsAndExecution(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Express Logistics")
	tok := w.tok
	tenantID := w.owner.Tenant.ID.String()

	dc := orderTypeByKey(t, a, tok, "dc")
	cod := orderTypeByKey(t, a, tok, "cod")

	drv1TokStr, drv1MemID := staffWithMembership(t, a, w.owner, "delivery", w.b1)
	drv2TokStr, drv2MemID := staffWithMembership(t, a, w.owner, "delivery", w.b1)
	drv1Tok := call{token: drv1TokStr}
	drv2Tok := call{token: drv2TokStr}
	b2MgrTok := call{token: staffTokenIn(t, a, w.owner, "manager", w.b2)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Metro Supermart", "type": "business", "credit_limit": "100000",
		"addresses": []map[string]any{{"label": "Warehouse", "line1": "22 Port Rd", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	confirmOrder := func(t *testing.T, typeID string, lines ...any) orderDTO {
		t.Helper()
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": typeID, "branch_id": w.b1, "customer_id": cust.ID,
			"ship_to_address_id": cust.Addresses[0].ID, "lines": lines,
		}, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		return o
	}

	dispatchOrder := func(t *testing.T, ord orderDTO, qty string) dispatchDTO {
		t.Helper()
		var d dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": qty}},
		}, tok.with("disp-"+ord.ID)).must(t, 201).into(t, &d)
		return d
	}

	var driver1, driver2, extDriver driverDTO
	t.Run("drivers CRUD, duplicate membership conflict & role guards", func(t *testing.T) {
		a.do(t, "POST", "/drivers", map[string]any{
			"membership_id": drv1MemID, "name": "Ramesh Kumar", "phone": "+919820011223",
			"vehicle_number": "MH01AB1234", "branch_ids": []string{w.b1},
		}, tok).must(t, 201).into(t, &driver1)
		if driver1.MembershipID == nil || *driver1.MembershipID != drv1MemID || !driver1.Active || len(driver1.Branches) != 1 {
			t.Fatalf("unexpected driver1: %+v", driver1)
		}

		// Delivery role cannot manage drivers or view delivery runs.
		a.do(t, "POST", "/drivers", map[string]any{
			"name": "Unauthorized", "phone": "9820011224", "branch_ids": []string{w.b1},
		}, drv1Tok).must(t, 403)
		a.do(t, "GET", "/delivery-runs", nil, drv1Tok).must(t, 403)

		// Same membership cannot have two driver profiles.
		a.do(t, "POST", "/drivers", map[string]any{
			"membership_id": drv1MemID, "name": "Duplicate", "phone": "9820011225", "branch_ids": []string{w.b1},
		}, tok).code(t, 409, "DUPLICATE_DRIVER")

		a.do(t, "POST", "/drivers", map[string]any{
			"membership_id": drv2MemID, "name": "Suresh Patil", "phone": "9820011226",
			"vehicle_number": "MH01CD5678", "branch_ids": []string{w.b1},
		}, tok).must(t, 201).into(t, &driver2)

		// External driver without membership.
		a.do(t, "POST", "/drivers", map[string]any{
			"name": "Third Party Fleet", "phone": "9820011227", "branch_ids": []string{w.b1, w.b2},
		}, tok).must(t, 201).into(t, &extDriver)

		// Patch with optimistic version check.
		a.do(t, "PATCH", "/drivers/"+extDriver.ID, map[string]any{
			"version": extDriver.Version, "vehicle_number": "MH02ZZ9999",
		}, tok).must(t, 200).into(t, &extDriver)
		a.do(t, "PATCH", "/drivers/"+extDriver.ID, map[string]any{
			"version": 1, "name": "Stale",
		}, tok).code(t, 409, "VERSION_CONFLICT")
	})

	t.Run("run creation, daily sheet, strict driver mine scoping, proof/COD/returns on COD & DC", func(t *testing.T) {
		codOrd := confirmOrder(t, cod.ID, oline(w.tea, "5"))
		dcOrd := confirmOrder(t, dc.ID, oline(w.tea, "5"))
		codOtherOrd := confirmOrder(t, cod.ID, oline(w.biscuit, "2"))

		// COD deducted 5 units of tea at dispatch; DC has NOT deducted tea yet (reserved=5).
		teaBeforeDC := stockOnHandOf(t, tenantID, w.b1, w.tea)
		if res := orderReservationQty(t, tenantID, dcOrd.Lines[0].ID); res != "5" && res != "5.0000" {
			t.Fatalf("expected DC order reservation 5, got %s", res)
		}

		dispCOD := dispatchOrder(t, codOrd, "5")
		dispDC := dispatchOrder(t, dcOrd, "5")
		dispOther := dispatchOrder(t, codOtherOrd, "2")

		// After COD dispatch (5 tea) and other COD dispatch (2 coffee), teaBeforeDC dropped by 5.
		teaAfterCODDisp := stockOnHandOf(t, tenantID, w.b1, w.tea)
		if teaAfterCODDisp == teaBeforeDC {
			t.Fatalf("expected COD dispatch to deduct stock at dispatch, still %s", teaAfterCODDisp)
		}

		// Create Run 1 for driver1 with both COD & DC stops.
		var run1 deliveryRunDTO
		a.do(t, "POST", "/delivery-runs", map[string]any{
			"branch_id": w.b1, "driver_id": driver1.ID, "notes": "Morning South route",
			"stops": []any{
				map[string]any{"dispatch_id": dispCOD.ID},
				map[string]any{"dispatch_id": dispDC.ID},
			},
		}, tok.with("run1-"+dispCOD.ID)).must(t, 201).into(t, &run1)
		if run1.Status != "planned" || run1.StopCount != 2 {
			t.Fatalf("unexpected run1: %+v", run1)
		}
		codStop := run1.Stops[0]
		dcStop := run1.Stops[1]
		if codStop.CodExpected == "0.00" || dcStop.CodExpected != "0.00" {
			t.Fatalf("expected COD expected > 0 and DC expected 0.00, got %s / %s", codStop.CodExpected, dcStop.CodExpected)
		}

		// Duplicate dispatch assignment across runs is rejected.
		a.do(t, "POST", "/delivery-runs", map[string]any{
			"branch_id": w.b1, "driver_id": driver2.ID,
			"stops": []any{map[string]any{"dispatch_id": dispCOD.ID}},
		}, tok.with("dup-run-"+dispCOD.ID)).code(t, 409, "DISPATCH_ALREADY_ASSIGNED")

		// Create Run 2 for driver2, then append a stop via POST /delivery-runs/{id}/stops.
		var run2 deliveryRunDTO
		a.do(t, "POST", "/delivery-runs", map[string]any{
			"branch_id": w.b1, "driver_id": driver2.ID,
			"stops": []any{},
		}, tok.with("run2-"+dispOther.ID)).must(t, 201).into(t, &run2)
		a.do(t, "POST", "/delivery-runs/"+run2.ID+"/stops", map[string]any{
			"version": run2.Version,
			"stops":   []any{map[string]any{"dispatch_id": dispOther.ID}},
		}, tok).must(t, 200).into(t, &run2)

		// Strict /deliveries/mine isolation between driver1 and driver2.
		var mine1, mine2 []myStopDTO
		a.do(t, "GET", "/deliveries/mine", nil, drv1Tok).must(t, 200).into(t, &mine1)
		a.do(t, "GET", "/deliveries/mine", nil, drv2Tok).must(t, 200).into(t, &mine2)
		if len(mine1) != 2 || len(mine2) != 1 || mine2[0].RunID != run2.ID {
			t.Fatalf("unexpected mine scoping: mine1=%d mine2=%+v", len(mine1), mine2)
		}

		// Driver1 cannot execute driver2's stop.
		a.do(t, "POST", "/delivery-stops/"+run2.Stops[0].ID+"/out", map[string]any{"version": run2.Stops[0].Version}, drv1Tok).must(t, 403)

		// Driver1 marks stop 1 out -> run1 becomes in_progress.
		a.do(t, "POST", "/delivery-stops/"+codStop.ID+"/out", map[string]any{"version": codStop.Version, "notes": "Left hub"}, drv1Tok).
			must(t, 200).into(t, &codStop)
		a.do(t, "GET", "/delivery-runs/"+run1.ID, nil, tok).must(t, 200).into(t, &run1)
		if run1.Status != "in_progress" {
			t.Fatalf("expected run1 in_progress, got %s", run1.Status)
		}

		// Driver1 uploads GPS-tagged proof JPEG and PNG signature.
		proof := uploadFile(t, a, drv1Tok, "delivery_proof", "proof.jpg", "image/jpeg", jpegWithGPS(t))
		sig := uploadFile(t, a, drv1Tok, "delivery_signature", "sig.png", "image/png", testPNG(t, 20, 10))
		var dl linkDTO
		a.do(t, "GET", "/files/"+proof.ID+"/download-url", nil, drv1Tok).must(t, 200).into(t, &dl)
		_, downloadedProof := download(t, a, dl.URL)
		if bytes.Contains(downloadedProof, []byte("GPS-LAT-18.5204")) {
			t.Fatalf("expected GPS EXIF metadata stripped on delivery proof")
		}

		// Deliver COD stop with proof, signature, COD payment, and 1 unit good return.
		// COD return of 1 unit should restore 1 unit back to stock_balances.on_hand.
		delivBody := map[string]any{
			"version":             codStop.Version,
			"proof_file_id":       proof.ID,
			"signature_file_id":   sig.ID,
			"cod_collected":       "200.00",
			"cod_payment_mode_id": w.cash,
			"returns":             []any{map[string]any{"variant_id": w.tea, "qty": "1", "reason": "returned"}},
		}
		var delivRes, delivReplay deliveryStopDTO
		dKey := "deliv-" + codStop.ID
		a.do(t, "POST", "/delivery-stops/"+codStop.ID+"/delivered", delivBody, drv1Tok.with(dKey)).must(t, 200).into(t, &delivRes)
		rr := a.do(t, "POST", "/delivery-stops/"+codStop.ID+"/delivered", delivBody, drv1Tok.with(dKey)).must(t, 200)
		if rr.header.Get("Idempotent-Replayed") != "true" {
			t.Fatalf("expected Idempotent-Replayed=true")
		}
		rr.into(t, &delivReplay)
		if delivRes.ID != delivReplay.ID || delivRes.Status != "delivered" || delivRes.CodPaymentID == nil || len(delivRes.Returns) != 1 {
			t.Fatalf("unexpected COD delivered stop: %+v", delivRes)
		}

		// Check COD invoice amount_paid was updated by 200.00!
		var invPaid string
		a.do(t, "GET", "/invoices/"+*dispCOD.InvoiceID, nil, tok).must(t, 200)
		if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT amount_paid::text FROM invoices WHERE id = $1`, *dispCOD.InvoiceID).Scan(&invPaid); err != nil {
			t.Fatal(err)
		}
		if invPaid != "200.0000" && invPaid != "200.00" {
			t.Fatalf("expected invoice amount_paid 200, got %s", invPaid)
		}

		// Tea stock after COD good return: teaAfterCODDisp + 1.
		teaAfterCODRet := stockOnHandOf(t, tenantID, w.b1, w.tea)
		if teaAfterCODRet == teaAfterCODDisp {
			t.Fatalf("expected COD return +1 on hand, got %s (was %s)", teaAfterCODRet, teaAfterCODDisp)
		}

		// Deliver DC stop (5 tea) with 1 returned + 1 damaged:
		// Reservation of 5 must be completely consumed; on_hand must drop by 4 (3 delivered + 1 damaged; 1 good stays in hub).
		a.do(t, "POST", "/delivery-stops/"+dcStop.ID+"/delivered", map[string]any{
			"version": dcStop.Version,
			"returns": []any{
				map[string]any{"variant_id": w.tea, "qty": "1", "reason": "returned"},
				map[string]any{"variant_id": w.tea, "qty": "1", "reason": "damaged"},
			},
		}, drv1Tok.with("deliv-"+dcStop.ID)).must(t, 200).into(t, &dcStop)

		if res := orderReservationQty(t, tenantID, dcOrd.Lines[0].ID); res != "0" && res != "0.0000" {
			t.Fatalf("expected DC reservation consumed to 0, got %s", res)
		}
		var deltaOH string
		if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t),
			`SELECT ($1::numeric - $2::numeric)::text`, teaAfterCODRet, stockOnHandOf(t, tenantID, w.b1, w.tea)).Scan(&deltaOH); err != nil {
			t.Fatal(err)
		}
		if deltaOH != "4" && deltaOH != "4.0000" {
			t.Fatalf("expected DC net deduction 4 (3 delivered + 1 damaged), got %s", deltaOH)
		}

		// R3: what the customer didn't keep is credited, so the invoice and the
		// receivable match what was supplied (COD: 1 of 5; DC: 1 returned + 1 damaged of 5).
		creditedOf := func(invoiceID string) (returned, notes string, unitCredit bool) {
			t.Helper()
			if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT
					(SELECT SUM(returned_qty) FROM invoice_items WHERE invoice_id = $1)::numeric(18,2)::text,
					(SELECT count(*) FROM credit_notes WHERE invoice_id = $1)::text,
					(SELECT SUM(grand_total) FROM credit_notes WHERE invoice_id = $1) > 0`, invoiceID).
				Scan(&returned, &notes, &unitCredit); err != nil {
				t.Fatal(err)
			}
			return returned, notes, unitCredit
		}
		if ret, n, ok := creditedOf(*dispCOD.InvoiceID); ret != "1.00" || n != "1" || !ok {
			t.Fatalf("COD return not credited: returned=%s notes=%s positive=%v", ret, n, ok)
		}
		if ret, n, ok := creditedOf(*dispDC.InvoiceID); ret != "2.00" || n != "1" || !ok {
			t.Fatalf("DC return/damage not credited: returned=%s notes=%s positive=%v", ret, n, ok)
		}
		checkReceivables(t, tenantID)

		// Verify DailySheet summarizes completed run, COD & items accurately!
		var sheet dailySheetDTO
		a.do(t, "GET", "/delivery-runs/"+run1.ID+"/sheet", nil, tok).must(t, 200).into(t, &sheet)
		if sheet.Run.Status != "completed" || sheet.Summary.DeliveredStops != 2 || sheet.Summary.TotalCodCollected != "200.00" {
			t.Fatalf("unexpected sheet: %+v", sheet)
		}
		if len(sheet.Summary.ItemTotals) != 1 || sheet.Summary.ItemTotals[0].ReturnedQty != "2.00" || sheet.Summary.ItemTotals[0].DamagedQty != "1.00" {
			t.Fatalf("unexpected sheet item totals: %+v", sheet.Summary.ItemTotals)
		}
	})

	t.Run("failed COD delivery restores stock, re-assignment to another run re-deducts and completes", func(t *testing.T) {
		cofStart := stockOnHandOf(t, tenantID, w.b1, w.biscuit)
		var ord orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": cod.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.biscuit, "4")},
		}, tok).must(t, 201).into(t, &ord)
		a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)
		var disp dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "4"}},
		}, tok.with("disp-fail-"+ord.ID)).must(t, 201).into(t, &disp)
		if stockOnHandOf(t, tenantID, w.b1, w.biscuit) == cofStart {
			t.Fatalf("expected COD dispatch to deduct biscuit stock")
		}

		var runA deliveryRunDTO
		a.do(t, "POST", "/delivery-runs", map[string]any{
			"branch_id": w.b1, "driver_id": driver1.ID,
			"stops": []any{map[string]any{"dispatch_id": disp.ID}},
		}, tok.with("runA-"+disp.ID)).must(t, 201).into(t, &runA)

		var stA deliveryStopDTO
		a.do(t, "POST", "/delivery-stops/"+runA.Stops[0].ID+"/failed", map[string]any{
			"version": runA.Stops[0].Version, "reason": "Shop shutter closed",
		}, drv1Tok).must(t, 200).into(t, &stA)
		if stA.Status != "failed" || stA.SupplyStatus != "delivery_failed" {
			t.Fatalf("expected failed stop & delivery_failed dispatch, got %+v", stA)
		}
		if stockOnHandOf(t, tenantID, w.b1, w.biscuit) != cofStart {
			t.Fatalf("expected failed COD delivery to return stock to %s, got %s", cofStart, stockOnHandOf(t, tenantID, w.b1, w.biscuit))
		}

		// Re-assign failed dispatch to Run B using external driver; stock re-deducts and dispatcher finishes delivery.
		var runB deliveryRunDTO
		a.do(t, "POST", "/delivery-runs", map[string]any{
			"branch_id": w.b1, "driver_id": extDriver.ID,
			"stops": []any{map[string]any{"dispatch_id": disp.ID}},
		}, tok.with("runB-"+disp.ID)).must(t, 201).into(t, &runB)
		if stockOnHandOf(t, tenantID, w.b1, w.biscuit) == cofStart {
			t.Fatalf("expected re-assigned COD dispatch to re-deduct stock")
		}
		// While the stop is active the dispatch can't be closed around it.
		var dNow dispatchDTO
		a.do(t, "GET", "/dispatches/"+disp.ID, nil, tok).must(t, 200).into(t, &dNow)
		a.do(t, "POST", "/dispatches/"+disp.ID+"/deliver", map[string]any{"version": dNow.Version}, tok).
			code(t, 409, "DISPATCH_ON_DELIVERY_RUN")
		a.do(t, "POST", "/delivery-stops/"+runB.Stops[0].ID+"/delivered", map[string]any{
			"version": runB.Stops[0].Version,
		}, tok.with("deliv-"+runB.Stops[0].ID)).must(t, 200)

		// Branch and tenant isolation.
		a.do(t, "GET", "/delivery-runs/"+runB.ID, nil, b2MgrTok).must(t, 404)
		other := a.signUp(t, uniqueEmail("otherdel"), "Other Tenant")
		otherTok := call{token: other.AccessToken}
		a.do(t, "GET", "/delivery-runs/"+runB.ID, nil, otherTok).must(t, 404)
		a.do(t, "PATCH", "/drivers/"+driver1.ID, map[string]any{"version": driver1.Version, "name": "Hack"}, otherTok).must(t, 404)
	})
}
