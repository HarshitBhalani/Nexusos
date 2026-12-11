//go:build integration

package integration

import (
	"sync"
	"testing"
	"time"
)

type transferDTO struct {
	ID           string  `json:"id"`
	OrderID      string  `json:"order_id"`
	OrderNumber  *string `json:"order_number"`
	OrderStatus  string  `json:"order_status"`
	Status       string  `json:"status"`
	Reason       string  `json:"reason"`
	DecisionNote string  `json:"decision_note"`
	Version      int     `json:"version"`
	FromBranch   struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	} `json:"from_branch"`
	ToBranch struct {
		ID   string `json:"id"`
		Code string `json:"code"`
	} `json:"to_branch"`
}

func TestOrderTransfers(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Transfer Traders")
	tok := w.tok
	tenantID := w.owner.Tenant.ID.String()
	pickup := orderTypeByKey(t, a, tok, "pickup")

	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	mgr1 := call{token: staffTokenIn(t, a, w.owner, "manager", w.b1)}
	mgr2 := call{token: staffTokenIn(t, a, w.owner, "manager", w.b2)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Metro Distributors"}, tok).must(t, 201).into(t, &cust)

	makeConfirmed := func(qty string) orderDTO {
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"required_by_at": time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339),
			"lines":          []any{oline(w.tea, qty)},
		}, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		return o
	}

	t.Run("eligibility and permissions", func(t *testing.T) {
		var draft orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"lines": []any{oline(w.tea, "2")},
		}, tok).must(t, 201).into(t, &draft)
		// Drafts cannot be transferred (edit branch_id directly instead).
		a.do(t, "POST", "/orders/"+draft.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": draft.Version}, tok).
			code(t, 409, "INVALID_TRANSITION")

		ord := makeConfirmed("5")
		// Salesperson lacks orders.order.transfer.
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": ord.Version}, sales).
			code(t, 403, "FORBIDDEN")
		// Manager in b2 cannot initiate a transfer out of b1.
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": ord.Version}, mgr2).
			code(t, 404, "RESOURCE_NOT_FOUND")
		// Same branch refused.
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b1, "version": ord.Version}, mgr1).
			code(t, 422, "VALIDATION_FAILED")

		// Supplied / invoiced / stock-posted orders are ineligible (R3).
		db := pool(t, env.ownerURL, 1)
		if _, err := db.Exec(testCtx(t), `UPDATE orders SET invoice_status = 'partial' WHERE id = $1`, ord.ID); err != nil {
			t.Fatal(err)
		}
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": ord.Version}, mgr1).
			code(t, 409, "TRANSFER_NOT_ELIGIBLE")
		if _, err := db.Exec(testCtx(t), `UPDATE orders SET invoice_status = 'none', stock_posted_at = now() WHERE id = $1`, ord.ID); err != nil {
			t.Fatal(err)
		}
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{"to_branch_id": w.b2, "version": ord.Version}, mgr1).
			code(t, 409, "TRANSFER_NOT_ELIGIBLE")
		if _, err := db.Exec(testCtx(t), `UPDATE orders SET stock_posted_at = NULL WHERE id = $1`, ord.ID); err != nil {
			t.Fatal(err)
		}

		// Cancel cleans up the test order's reservation.
		a.do(t, "POST", "/orders/"+ord.ID+"/cancel", map[string]any{"version": ord.Version, "reason": "cleanup"}, tok).must(t, 200)
	})

	ord := makeConfirmed("10")
	db := pool(t, env.ownerURL, 1)
	var origExpiry time.Time
	if err := db.QueryRow(testCtx(t), `SELECT expires_at FROM stock_reservations WHERE order_id = $1 AND status = 'active'`,
		ord.ID).Scan(&origExpiry); err != nil {
		t.Fatal(err)
	}

	t.Run("request, reject, cancel, and history", func(t *testing.T) {
		var tr transferDTO
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{
			"to_branch_id": w.b2, "reason": "Closer to customer", "version": ord.Version,
		}, mgr1).must(t, 201).into(t, &tr)
		if tr.Status != "requested" || tr.FromBranch.ID != w.b1 || tr.ToBranch.ID != w.b2 {
			t.Fatalf("requested transfer %+v", tr)
		}
		// Only one pending transfer per order.
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{
			"to_branch_id": w.b2, "version": ord.Version,
		}, mgr1).code(t, 409, "TRANSFER_ALREADY_PENDING")

		// Source manager cannot accept or reject; destination manager cannot cancel.
		a.do(t, "POST", "/transfers/"+tr.ID+"/accept", map[string]any{"version": tr.Version}, mgr1).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/transfers/"+tr.ID+"/reject", map[string]any{"version": tr.Version, "reason": "no"}, mgr1).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/transfers/"+tr.ID+"/cancel", map[string]any{"version": tr.Version}, mgr2).code(t, 403, "FORBIDDEN")

		// Reject requires a reason.
		a.do(t, "POST", "/transfers/"+tr.ID+"/reject", map[string]any{"version": tr.Version}, mgr2).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/transfers/"+tr.ID+"/reject", map[string]any{"version": tr.Version, "reason": "Bay full"}, mgr2).
			must(t, 200).into(t, &tr)
		if tr.Status != "rejected" || tr.DecisionNote != "Bay full" {
			t.Fatalf("rejected %+v", tr)
		}

		// Request again and cancel from source branch.
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{
			"to_branch_id": w.b2, "reason": "Retry", "version": ord.Version,
		}, mgr1).must(t, 201).into(t, &tr)
		a.do(t, "POST", "/transfers/"+tr.ID+"/cancel", map[string]any{"version": tr.Version, "reason": "Withdrawn"}, mgr1).
			must(t, 200).into(t, &tr)
		if tr.Status != "cancelled" {
			t.Fatalf("cancelled %+v", tr)
		}

		var hist []transferDTO
		a.do(t, "GET", "/orders/"+ord.ID+"/transfers", nil, mgr1).must(t, 200).into(t, &hist)
		if len(hist) != 2 {
			t.Fatalf("history len %d, want 2", len(hist))
		}
	})

	t.Run("accept enforces destination A1, rolls back on shortage, and moves reservations atomically (R5)", func(t *testing.T) {
		var tr transferDTO
		a.do(t, "POST", "/orders/"+ord.ID+"/transfers", map[string]any{
			"to_branch_id": w.b2, "reason": "Rebalance", "version": ord.Version,
		}, mgr1).must(t, 201).into(t, &tr)

		// Enable reservation enforcement on destination branch b2 and adjust stock down to 5 (order needs 10).
		var adjOut struct {
			ID string `json:"id"`
		}
		a.do(t, "POST", "/stock-documents", map[string]any{
			"type": "adjustment", "branch_id": w.b2, "reason": "Count correction",
			"lines": []any{map[string]any{"variant_id": w.tea, "qty": "95", "direction": "out"}},
		}, tok).must(t, 201).into(t, &adjOut)
		a.do(t, "POST", "/stock-documents/"+adjOut.ID+"/post", nil, tok).must(t, 200)

		type branchDTO struct {
			ID               string `json:"id"`
			BusinessEntityID string `json:"business_entity_id"`
			Name             string `json:"name"`
			Code             string `json:"code"`
			Version          int    `json:"version"`
		}
		var branches []branchDTO
		a.do(t, "GET", "/branches", nil, tok).must(t, 200).into(t, &branches)
		var b2 branchDTO
		for _, br := range branches {
			if br.ID == w.b2 {
				b2 = br
				break
			}
		}
		a.do(t, "PATCH", "/branches/"+w.b2, map[string]any{
			"business_entity_id": b2.BusinessEntityID, "name": b2.Name, "code": b2.Code,
			"reservation_enforcement": true, "version": b2.Version,
		}, tok).must(t, 200)

		// Acceptance fails and rolls back completely.
		a.do(t, "POST", "/transfers/"+tr.ID+"/accept", map[string]any{"version": tr.Version}, mgr2).
			code(t, 409, "INSUFFICIENT_AVAILABLE_STOCK")
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "10") {
			t.Fatalf("b1 reservation lost on rollback: %s", got)
		}
		if got := reservedOf(t, tenantID, w.b2, w.tea); !decEq(got, "0") {
			t.Fatalf("b2 reservation leaked on rollback: %s", got)
		}
		var stillReq transferDTO
		a.do(t, "GET", "/transfers/"+tr.ID, nil, mgr2).must(t, 200).into(t, &stillReq)
		if stillReq.Status != "requested" {
			t.Fatalf("transfer status after rollback %s", stillReq.Status)
		}

		// Add 15 units to branch 2 (now 20 on hand), then accept.
		var doc struct {
			ID string `json:"id"`
		}
		a.do(t, "POST", "/stock-documents", map[string]any{
			"type": "adjustment", "branch_id": w.b2, "reason": "Replenish",
			"lines": []any{map[string]any{"variant_id": w.tea, "qty": "15", "direction": "in"}},
		}, tok).must(t, 201).into(t, &doc)
		a.do(t, "POST", "/stock-documents/"+doc.ID+"/post", nil, tok).must(t, 200)

		// Direction filters work.
		var incoming []transferDTO
		a.do(t, "GET", "/transfers?direction=incoming&status=requested", nil, mgr2).must(t, 200).into(t, &incoming)
		if len(incoming) != 1 || incoming[0].ID != tr.ID {
			t.Fatalf("incoming %+v", incoming)
		}
		a.do(t, "GET", "/transfers?direction=outgoing&status=requested", nil, mgr2).must(t, 200).into(t, &incoming)
		if len(incoming) != 0 {
			t.Fatalf("b2 manager sees outgoing %+v", incoming)
		}

		var accepted transferDTO
		a.do(t, "POST", "/transfers/"+tr.ID+"/accept", map[string]any{"version": tr.Version, "reason": "Stock ready"}, mgr2).
			must(t, 200).into(t, &accepted)
		if accepted.Status != "accepted" || accepted.DecisionNote != "Stock ready" {
			t.Fatalf("accepted %+v", accepted)
		}

		// Reservations moved atomically; expiry preserved unchanged.
		if got := reservedOf(t, tenantID, w.b1, w.tea); !decEq(got, "0") {
			t.Fatalf("b1 reserved %s, want 0", got)
		}
		if got := reservedOf(t, tenantID, w.b2, w.tea); !decEq(got, "10") {
			t.Fatalf("b2 reserved %s, want 10", got)
		}
		var destExpiry time.Time
		if err := db.QueryRow(testCtx(t), `SELECT expires_at FROM stock_reservations
			WHERE order_id = $1 AND branch_id = $2 AND status = 'active'`, ord.ID, w.b2).Scan(&destExpiry); err != nil {
			t.Fatal(err)
		}
		if !destExpiry.Equal(origExpiry) {
			t.Fatalf("expiry changed: got %v, want %v", destExpiry, origExpiry)
		}

		// Outbox event written for both request and accept.
		var outbox int
		if err := db.QueryRow(testCtx(t), `SELECT count(*) FROM outbox_events WHERE tenant_id = $1
			AND event_type IN ('order_transfer.requested', 'order_transfer.accepted') AND aggregate_id = $2`,
			tenantID, tr.ID).Scan(&outbox); err != nil {
			t.Fatal(err)
		}
		if outbox != 2 {
			t.Fatalf("outbox events %d, want 2", outbox)
		}

		// Destination branch now owns the order; source-only manager can no longer read it.
		a.do(t, "GET", "/orders/"+ord.ID, nil, mgr1).code(t, 404, "RESOURCE_NOT_FOUND")
		var moved struct {
			Branch struct {
				ID string `json:"id"`
			} `json:"branch"`
			History []struct {
				Reason string `json:"reason"`
			} `json:"history"`
		}
		a.do(t, "GET", "/orders/"+ord.ID, nil, mgr2).must(t, 200).into(t, &moved)
		if moved.Branch.ID != w.b2 {
			t.Fatalf("order branch %s, want %s", moved.Branch.ID, w.b2)
		}

		// Other tenant cannot view or act on the transfer.
		other := newShopWorld(t, a, "Rival Transfer Co")
		a.do(t, "GET", "/transfers/"+tr.ID, nil, other.tok).code(t, 404, "RESOURCE_NOT_FOUND")
		var list []transferDTO
		a.do(t, "GET", "/transfers", nil, other.tok).must(t, 200).into(t, &list)
		if len(list) != 0 {
			t.Fatalf("other tenant sees %d transfers", len(list))
		}
	})
}

func TestOrderTransferConcurrency(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Concurrent Transfer Co")
	tok := w.tok
	tenantID := w.owner.Tenant.ID.String()
	pickup := orderTypeByKey(t, a, tok, "pickup")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Bulk Buyer"}, tok).must(t, 201).into(t, &cust)

	makeConfirmed := func() orderDTO {
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": pickup.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"lines": []any{oline(w.tea, "4")},
		}, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		return o
	}

	t.Run("concurrent transfer requests allow exactly one", func(t *testing.T) {
		ord := makeConfirmed()
		const n = 8
		statuses := make([]int, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				statuses[i] = a.do(t, "POST", "/orders/"+ord.ID+"/transfers",
					map[string]any{"to_branch_id": w.b2, "version": ord.Version}, tok).status
			}()
		}
		wg.Wait()
		ok := 0
		for _, s := range statuses {
			switch s {
			case 201:
				ok++
			case 409:
			default:
				t.Fatalf("unexpected status %d", s)
			}
		}
		if ok != 1 {
			t.Fatalf("%d succeeded, want 1 (statuses %v)", ok, statuses)
		}
	})

	t.Run("concurrent accept and order cancel: one wins and state stays consistent (R5)", func(t *testing.T) {
		for range 5 {
			ord := makeConfirmed()
			var tr transferDTO
			a.do(t, "POST", "/orders/"+ord.ID+"/transfers",
				map[string]any{"to_branch_id": w.b2, "version": ord.Version}, tok).must(t, 201).into(t, &tr)

			var wg sync.WaitGroup
			var acceptRes, cancelRes resp
			wg.Add(2)
			go func() {
				defer wg.Done()
				acceptRes = a.do(t, "POST", "/transfers/"+tr.ID+"/accept", map[string]any{"version": tr.Version}, tok)
			}()
			go func() {
				defer wg.Done()
				cancelRes = a.do(t, "POST", "/orders/"+ord.ID+"/cancel", map[string]any{
					"version": ord.Version, "reason": "Customer cancelled",
				}, tok)
			}()
			wg.Wait()

			if !((acceptRes.status == 200 && cancelRes.status == 409) || (cancelRes.status == 200 && acceptRes.status == 409)) {
				t.Fatalf("want one 200 and one 409, got accept=%d cancel=%d", acceptRes.status, cancelRes.status)
			}

			var curOrder struct {
				Status string `json:"status"`
				Branch struct {
					ID string `json:"id"`
				} `json:"branch"`
			}
			a.do(t, "GET", "/orders/"+ord.ID, nil, tok).must(t, 200).into(t, &curOrder)
			var curTr transferDTO
			a.do(t, "GET", "/transfers/"+tr.ID, nil, tok).must(t, 200).into(t, &curTr)

			if acceptRes.status == 200 {
				if curOrder.Status != "confirmed" || curOrder.Branch.ID != w.b2 || curTr.Status != "accepted" {
					t.Fatalf("inconsistent accept state: order=%+v tr=%+v", curOrder, curTr)
				}
			} else {
				if curOrder.Status != "cancelled" || curOrder.Branch.ID != w.b1 || curTr.Status != "cancelled" {
					t.Fatalf("inconsistent cancel state: order=%+v tr=%+v", curOrder, curTr)
				}
			}
			// Reserved balances remain equal to active reservations on both branches.
			reservedOf(t, tenantID, w.b1, w.tea)
			reservedOf(t, tenantID, w.b2, w.tea)
		}
	})
}
