//go:build integration

package integration

import (
	"testing"
)

type invoiceDetailDTO struct {
	invoiceDTO
	DraftRef string `json:"draft_ref"`
	Version  int    `json:"version"`
}

type cancellationDTO struct {
	ID                    string  `json:"id"`
	InvoiceID             string  `json:"invoice_id"`
	InvoiceNumber         *string `json:"invoice_number"`
	Reason                string  `json:"reason"`
	Status                string  `json:"status"`
	DecisionNote          string  `json:"decision_note"`
	ReversalLedgerEntryID *string `json:"reversal_ledger_entry_id"`
	Version               int     `json:"version"`
}

func TestDraftInvoicesAndCancellationWorkflow(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Champaklal Wholesale")
	tok := w.tok

	dc := orderTypeByKey(t, a, tok, "dc")
	cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	b2Mgr := call{token: staffTokenIn(t, a, w.owner, "manager", w.b2)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Gada Electronics", "type": "business", "credit_limit": "100000",
		"addresses": []map[string]any{{"line1": "55 Lamington Rd", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	confirmDCOrder := func(qty string) orderDTO {
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, qty)},
		}, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		return o
	}

	acctOutstanding := func() string {
		var acc accountDTO
		a.do(t, "GET", "/customers/"+cust.ID+"/account", nil, tok).must(t, 200).into(t, &acc)
		return acc.Outstanding
	}

	t.Run("draft bulk invoice create, patch, discard, over-invoice guard & idempotent finalise (R2/R10)", func(t *testing.T) {
		ord := confirmDCOrder("10")
		itemID := ord.Lines[0].ID

		// Cashier/salesperson without billing.invoice.manage cannot create draft invoices.
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "4"}},
		}, cashier).must(t, 403)
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "4"}},
		}, sales).must(t, 403)

		// Draft for 6 of 10 units leaves number null & does not affect customer balance.
		var draft invoiceDetailDTO
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"notes":     "First batch billing",
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "6"}},
		}, tok).must(t, 201).into(t, &draft)
		if draft.Status != "draft" || draft.Number != nil {
			t.Fatalf("expected draft invoice with nil number, got %+v", draft)
		}
		if bal := acctOutstanding(); bal != "0.00" && bal != "0" {
			t.Fatalf("expected 0 outstanding for draft invoice, got %s", bal)
		}

		// Attempting another draft for 5 units exceeds remaining 4 (6 + 5 > 10).
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "5"}},
		}, tok).code(t, 409, "OVER_INVOICED")

		// Patch draft notes & check stale version.
		a.do(t, "PATCH", "/invoices/"+draft.ID, map[string]any{
			"version": draft.Version, "notes": "Updated draft note", "due_date": "2026-12-31",
		}, tok).must(t, 200).into(t, &draft)
		a.do(t, "PATCH", "/invoices/"+draft.ID, map[string]any{
			"version": 1, "notes": "Stale",
		}, tok).code(t, 409, "VERSION_CONFLICT")

		// Discard draft -> no number consumed, invoiced_qty released on order!
		a.do(t, "POST", "/invoices/"+draft.ID+"/discard", map[string]any{
			"version": draft.Version, "reason": "Wrong quantity batch",
		}, tok).must(t, 200).into(t, &draft)
		if draft.Status != "discarded" || draft.Number != nil {
			t.Fatalf("expected discarded status & nil number, got %+v", draft)
		}
		var refreshedOrd orderDTO
		a.do(t, "GET", "/orders/"+ord.ID, nil, tok).must(t, 200).into(t, &refreshedOrd)
		if refreshedOrd.InvoiceStatus != "none" {
			t.Fatalf("expected order invoice_status reverted to none, got %s", refreshedOrd.InvoiceStatus)
		}

		// Now draft all 10 units and finalise with idempotency replay.
		var draft2 invoiceDetailDTO
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "10"}},
		}, tok).must(t, 201).into(t, &draft2)
		fKey := "fin-" + draft2.ID
		var fin1, fin2 invoiceDetailDTO
		a.do(t, "POST", "/invoices/"+draft2.ID+"/finalise", map[string]any{"version": draft2.Version}, tok.with(fKey)).
			must(t, 200).into(t, &fin1)
		r2 := a.do(t, "POST", "/invoices/"+draft2.ID+"/finalise", map[string]any{"version": draft2.Version}, tok.with(fKey)).must(t, 200)
		if r2.header.Get("Idempotent-Replayed") != "true" {
			t.Fatalf("expected Idempotent-Replayed=true on finalise replay")
		}
		r2.into(t, &fin2)
		if fin1.Status != "finalised" || fin1.Number == nil || fin1.ID != fin2.ID {
			t.Fatalf("expected finalised invoice with number, got %+v", fin1)
		}
		if bal := acctOutstanding(); bal != fin1.GrandTotal {
			t.Fatalf("expected outstanding %s after finalise, got %s", fin1.GrandTotal, bal)
		}

		// Cancel un-supplied finalised invoice directly (R3: no supply moved -> requested -> approve).
		var c1 cancellationDTO
		a.do(t, "POST", "/invoices/"+fin1.ID+"/cancel", map[string]any{
			"version": fin1.Version, "reason": "Customer postponed order",
		}, tok).must(t, 201).into(t, &c1)
		if c1.Status != "requested" {
			t.Fatalf("expected direct requested status when not_supplied, got %s", c1.Status)
		}
		a.do(t, "POST", "/invoice-cancellations/"+c1.ID+"/approve", map[string]any{
			"version": c1.Version, "reason": "Approved direct cancel",
		}, tok).must(t, 200).into(t, &c1)
		if c1.Status != "completed" || c1.ReversalLedgerEntryID == nil {
			t.Fatalf("expected completed cancellation with reversal ledger id, got %+v", c1)
		}
		if bal := acctOutstanding(); bal != "0.00" && bal != "0" {
			t.Fatalf("expected AR reversed back to 0, got %s", bal)
		}
		a.do(t, "GET", "/orders/"+ord.ID, nil, tok).must(t, 200).into(t, &refreshedOrd)
		if refreshedOrd.InvoiceStatus != "none" {
			t.Fatalf("expected order invoice_status none after invoice cancel, got %s", refreshedOrd.InvoiceStatus)
		}
	})

	t.Run("supplied dispatch invoice requires supply review before approval (R3) & blocks paid invoices", func(t *testing.T) {
		ord := confirmDCOrder("4")
		var disp dispatchDTO
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "4"}},
		}, tok.with("disp-cxl-"+ord.ID)).must(t, 201).into(t, &disp)
		a.do(t, "POST", "/dispatches/"+disp.ID+"/deliver", map[string]any{"version": disp.Version}, tok).must(t, 200)

		var inv invoiceDetailDTO
		a.do(t, "GET", "/invoices/"+*disp.InvoiceID, nil, tok).must(t, 200).into(t, &inv)

		// Cancel supplied invoice enters review_required.
		var c2 cancellationDTO
		a.do(t, "POST", "/invoices/"+inv.ID+"/cancel", map[string]any{
			"version": inv.Version, "reason": "Full return agreed",
		}, tok).must(t, 201).into(t, &c2)
		if c2.Status != "review_required" {
			t.Fatalf("expected review_required when goods supplied, got %s", c2.Status)
		}

		// Cannot approve before review clears.
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/approve", map[string]any{
			"version": c2.Version,
		}, tok).code(t, 409, "REVIEW_REQUIRED")

		// Review supply facts -> moves to requested -> approve completes reversal.
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/review", map[string]any{
			"version": c2.Version, "decision_note": "Goods verified returned at gate",
			"supply_facts_confirmed": map[string]any{"goods_recovered": true},
		}, tok).must(t, 200).into(t, &c2)
		if c2.Status != "requested" {
			t.Fatalf("expected requested after review, got %s", c2.Status)
		}
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/approve", map[string]any{
			"version": c2.Version,
		}, tok).must(t, 200).into(t, &c2)
		if c2.Status != "completed" {
			t.Fatalf("expected completed after approve, got %s", c2.Status)
		}

		// Paid invoice cannot be cancelled (409 INVOICE_HAS_SETTLEMENTS) & reject flow keeps invoice finalised.
		ord2 := confirmDCOrder("2")
		var d2 invoiceDetailDTO
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord2.ID, "order_item_id": ord2.Lines[0].ID, "qty": "2"}},
		}, tok).must(t, 201).into(t, &d2)
		a.do(t, "POST", "/invoices/"+d2.ID+"/finalise", map[string]any{"version": d2.Version}, tok.with("fin2-"+d2.ID)).
			must(t, 200).into(t, &d2)

		// Request cancellation, then reject it -> invoice stays finalised.
		var c3 cancellationDTO
		a.do(t, "POST", "/invoices/"+d2.ID+"/cancel", map[string]any{
			"version": d2.Version, "reason": "Test reject",
		}, tok).must(t, 201).into(t, &c3)
		a.do(t, "POST", "/invoice-cancellations/"+c3.ID+"/reject", map[string]any{
			"version": c3.Version, "reason": "Keep invoice open",
		}, tok).must(t, 200).into(t, &c3)
		if c3.Status != "rejected" {
			t.Fatalf("expected rejected cancellation, got %s", c3.Status)
		}

		// Record partial payment -> subsequent cancel request fails with INVOICE_HAS_SETTLEMENTS.
		a.do(t, "POST", "/payments", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "50.00",
			"allocations": []any{map[string]any{"invoice_id": d2.ID, "amount": "50.00"}},
		}, tok.with("pay-cxl-"+d2.ID)).must(t, 201)
		a.do(t, "GET", "/invoices/"+d2.ID, nil, tok).must(t, 200).into(t, &d2)
		a.do(t, "POST", "/invoices/"+d2.ID+"/cancel", map[string]any{
			"version": d2.Version, "reason": "Should fail",
		}, tok).code(t, 409, "INVOICE_HAS_SETTLEMENTS")

		// Branch isolation on cancellations list/get.
		a.do(t, "GET", "/invoice-cancellations/"+c3.ID, nil, b2Mgr).must(t, 404)
	})
}
