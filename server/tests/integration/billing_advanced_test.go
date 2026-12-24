//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"
)

type paymentDTO struct {
	ID                 string  `json:"id"`
	Source             string  `json:"source"`
	Number             *string `json:"number"`
	Amount             string  `json:"amount"`
	UnallocatedAmount  string  `json:"unallocated_amount"`
	Status             string  `json:"status"`
	ReconcileReference string  `json:"reconcile_reference"`
	CancelReason       string  `json:"cancel_reason"`
	Version            int     `json:"version"`
	Allocations        []struct {
		Invoice struct {
			ID string `json:"id"`
		} `json:"invoice"`
		Amount string `json:"amount"`
	} `json:"allocations"`
}

type refundDTO struct {
	ID         string `json:"id"`
	Amount     string `json:"amount"`
	RefundDate string `json:"refund_date"`
	Reason     string `json:"reason"`
	Payment    *struct {
		ID string `json:"id"`
	} `json:"payment"`
}

type ageingBucketsDTO struct {
	Current    string `json:"current"`
	Days1To30  string `json:"days_1_30"`
	Days31To60 string `json:"days_31_60"`
	Days61To90 string `json:"days_61_90"`
	Days90Plus string `json:"days_90_plus"`
	TotalDue   string `json:"total_due"`
}

type customerAgeingRowDTO struct {
	Customer struct {
		ID string `json:"id"`
	} `json:"customer"`
	InvoiceCount int `json:"invoice_count"`
	ageingBucketsDTO
	UnallocatedPayments string `json:"unallocated_payments"`
	Outstanding         string `json:"outstanding"`
}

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

		// R9/R10: goods can't leave on a draft. Dispatching the drafted line is blocked.
		a.do(t, "POST", "/dispatches", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": itemID, "qty": "6"}},
		}, tok.with("disp-draft-"+ord.ID)).code(t, 409, "DRAFT_INVOICE_PENDING")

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

	t.Run("R3: supplied invoices are blocked, in-transit invoices need a typed supply review", func(t *testing.T) {
		dispatchAll := func(ord orderDTO, key string) dispatchDTO {
			var d dispatchDTO
			a.do(t, "POST", "/dispatches", map[string]any{
				"branch_id": w.b1,
				"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": ord.Lines[0].Qty}},
			}, tok.with(key)).must(t, 201).into(t, &d)
			return d
		}
		invoiceOf := func(d dispatchDTO) invoiceDetailDTO {
			var inv invoiceDetailDTO
			a.do(t, "GET", "/invoices/"+*d.InvoiceID, nil, tok).must(t, 200).into(t, &inv)
			return inv
		}

		// Delivered goods: cancellation is blocked, the credit-note path applies.
		ord := confirmDCOrder("4")
		disp := dispatchAll(ord, "disp-cxl-"+ord.ID)
		a.do(t, "POST", "/dispatches/"+disp.ID+"/deliver", map[string]any{"version": disp.Version}, tok).must(t, 200)
		inv := invoiceOf(disp)
		a.do(t, "POST", "/invoices/"+inv.ID+"/cancel", map[string]any{
			"version": inv.Version, "reason": "Full return agreed",
		}, tok).code(t, 409, "CANCELLATION_BLOCKED_SUPPLIED")

		// In transit: request goes to review; approval waits for the review.
		ordT := confirmDCOrder("3")
		dispT := dispatchAll(ordT, "disp-cxl-t-"+ordT.ID)
		invT := invoiceOf(dispT)
		var c2 cancellationDTO
		a.do(t, "POST", "/invoices/"+invT.ID+"/cancel", map[string]any{
			"version": invT.Version, "reason": "Truck turned back",
		}, tok).must(t, 201).into(t, &c2)
		if c2.Status != "review_required" {
			t.Fatalf("expected review_required while in transit, got %s", c2.Status)
		}
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/approve", map[string]any{
			"version": c2.Version,
		}, tok).code(t, 409, "REVIEW_REQUIRED")

		// Review needs a typed supply outcome.
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/review", map[string]any{
			"version": c2.Version, "supply_facts_confirmed": map[string]any{"goods_recovered": true},
		}, tok).code(t, 422, "VALIDATION_FAILED")

		// Reviewer confirms nothing was supplied -> requested -> approve completes the reversal.
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/review", map[string]any{
			"version": c2.Version, "decision_note": "Goods verified back at gate",
			"supply_facts_confirmed": map[string]any{"supply_status": "not_supplied", "goods_recovered": true},
		}, tok).must(t, 200).into(t, &c2)
		if c2.Status != "requested" {
			t.Fatalf("expected requested after not_supplied review, got %s", c2.Status)
		}
		a.do(t, "POST", "/invoice-cancellations/"+c2.ID+"/approve", map[string]any{
			"version": c2.Version,
		}, tok).must(t, 200).into(t, &c2)
		if c2.Status != "completed" {
			t.Fatalf("expected completed after approve, got %s", c2.Status)
		}

		// Reviewer confirms the goods were supplied -> request closes as rejected.
		ordS := confirmDCOrder("2")
		dispS := dispatchAll(ordS, "disp-cxl-s-"+ordS.ID)
		invS := invoiceOf(dispS)
		var c4 cancellationDTO
		a.do(t, "POST", "/invoices/"+invS.ID+"/cancel", map[string]any{
			"version": invS.Version, "reason": "Customer disputes",
		}, tok).must(t, 201).into(t, &c4)
		a.do(t, "POST", "/invoice-cancellations/"+c4.ID+"/review", map[string]any{
			"version": c4.Version, "supply_facts_confirmed": map[string]any{"supply_status": "supplied"},
		}, tok).must(t, 200).into(t, &c4)
		if c4.Status != "rejected" {
			t.Fatalf("expected rejected after supplied review, got %s", c4.Status)
		}
		var invAfter invoiceDetailDTO
		a.do(t, "GET", "/invoices/"+invS.ID, nil, tok).must(t, 200).into(t, &invAfter)
		if invAfter.Status != "finalised" {
			t.Fatalf("expected invoice to stay finalised, got %s", invAfter.Status)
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

func TestPaymentsAllocationReconcileCancelRefundAndAgeing(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Wholesale")
	tok := w.tok

	dc := orderTypeByKey(t, a, tok, "dc")
	cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	b2Mgr := call{token: staffTokenIn(t, a, w.owner, "manager", w.b2)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Iyer Traders", "type": "business", "credit_limit": "500000", "credit_days": 10,
		"addresses": []map[string]any{{"line1": "22 MG Road", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	makeFinalisedInvoice := func(qty string) invoiceDetailDTO {
		var o orderDTO
		a.do(t, "POST", "/orders", map[string]any{
			"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
			"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, qty)},
		}, tok).must(t, 201).into(t, &o)
		a.do(t, "POST", "/orders/"+o.ID+"/confirm", map[string]any{"version": o.Version}, tok).must(t, 200).into(t, &o)
		var inv invoiceDetailDTO
		a.do(t, "POST", "/invoices", map[string]any{
			"branch_id": w.b1,
			"lines":     []any{map[string]any{"order_id": o.ID, "order_item_id": o.Lines[0].ID, "qty": qty}},
		}, tok).must(t, 201).into(t, &inv)
		a.do(t, "POST", "/invoices/"+inv.ID+"/finalise", map[string]any{"version": inv.Version}, tok.with("fin-"+inv.ID)).
			must(t, 200).into(t, &inv)
		return inv
	}

	acctOutstanding := func() string {
		var acc accountDTO
		a.do(t, "GET", "/customers/"+cust.ID+"/account", nil, tok).must(t, 200).into(t, &acc)
		return acc.Outstanding
	}

	inv1 := makeFinalisedInvoice("3") // ~300+
	inv2 := makeFinalisedInvoice("3") // ~300+
	initialOut := acctOutstanding()

	t.Run("allocate unallocated receipt across invoices & cancel receipt with AR reversal", func(t *testing.T) {
		var r1 paymentDTO
		a.do(t, "POST", "/payments", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "200.00",
			"reference": "CHQ-1001",
		}, tok.with("pay-r1-0001")).must(t, 201).into(t, &r1)
		if r1.UnallocatedAmount != "200.00" || r1.Status != "recorded" {
			t.Fatalf("expected 200.00 recorded receipt, got %+v", r1)
		}

		// Over-allocate blocked.
		a.do(t, "POST", "/payments/"+r1.ID+"/allocate", map[string]any{
			"version": r1.Version, "allocations": []any{map[string]any{"invoice_id": inv1.ID, "amount": "250.00"}},
		}, tok).code(t, 409, "EXCEEDS_UNALLOCATED")

		// Allocate 100 to inv1 -> partial unallocated left.
		a.do(t, "POST", "/payments/"+r1.ID+"/allocate", map[string]any{
			"version": r1.Version, "allocations": []any{map[string]any{"invoice_id": inv1.ID, "amount": "100.00"}},
		}, tok).must(t, 200).into(t, &r1)
		if r1.UnallocatedAmount != "100.00" || len(r1.Allocations) != 1 {
			t.Fatalf("expected 100.00 unallocated + 1 allocation, got %+v", r1)
		}

		// Top up 50 more to inv1 (tests active allocation upsert) + 50 to inv2.
		a.do(t, "POST", "/payments/"+r1.ID+"/allocate", map[string]any{
			"version": r1.Version,
			"allocations": []any{
				map[string]any{"invoice_id": inv1.ID, "amount": "50.00"},
				map[string]any{"invoice_id": inv2.ID, "amount": "50.00"},
			},
		}, tok).must(t, 200).into(t, &r1)
		if r1.UnallocatedAmount != "0.00" || len(r1.Allocations) != 2 {
			t.Fatalf("expected 0.00 unallocated + 2 combined allocations, got %+v", r1)
		}

		// Permission check for payment cancellation.
		a.do(t, "POST", "/payments/"+r1.ID+"/cancel", map[string]any{
			"version": r1.Version, "reason": "Unauthorized",
		}, cashier).must(t, 403)
		a.do(t, "POST", "/payments/"+r1.ID+"/cancel", map[string]any{
			"version": r1.Version, "reason": "Unauthorized",
		}, sales).must(t, 403)

		// Cancel R1 -> reverses invoice allocations & posts AR debit back to initialOut.
		a.do(t, "POST", "/payments/"+r1.ID+"/cancel", map[string]any{
			"version": r1.Version, "reason": "Cheque returned unpaid",
		}, tok).must(t, 200).into(t, &r1)
		if r1.Status != "cancelled" || r1.UnallocatedAmount != "0.00" || r1.CancelReason == "" {
			t.Fatalf("expected cancelled receipt, got %+v", r1)
		}
		if got := acctOutstanding(); got != initialOut {
			t.Fatalf("expected outstanding restored to %s after payment cancel, got %s", initialOut, got)
		}
		var invCheck invoiceDetailDTO
		a.do(t, "GET", "/invoices/"+inv1.ID, nil, tok).must(t, 200).into(t, &invCheck)
		if invCheck.AmountPaid != "0.00" || invCheck.PaymentStatus != "unpaid" || len(invCheck.Payments) != 0 {
			t.Fatalf("expected inv1 reverted to unpaid with no active payments, got %+v", invCheck)
		}
		a.do(t, "POST", "/payments/"+r1.ID+"/allocate", map[string]any{
			"version": r1.Version, "allocations": []any{map[string]any{"invoice_id": inv1.ID, "amount": "10.00"}},
		}, tok).code(t, 409, "INVALID_STATE")
	})

	t.Run("reconcile receipt, block cancelling reconciled, & issue standalone refunds", func(t *testing.T) {
		var r2 paymentDTO
		a.do(t, "POST", "/payments", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "300.00",
			"allocations": []any{map[string]any{"invoice_id": inv1.ID, "amount": "100.00"}},
		}, tok.with("pay-r2-0001")).must(t, 201).into(t, &r2)

		// Permission check for reconcile.
		a.do(t, "POST", "/payments/reconcile", map[string]any{
			"reference": "STMT-1", "items": []any{map[string]any{"payment_id": r2.ID, "version": r2.Version}},
		}, cashier).must(t, 403)

		var recRes struct {
			Payments []paymentDTO `json:"payments"`
		}
		a.do(t, "POST", "/payments/reconcile", map[string]any{
			"reference": "BANK-STMT-2026-12",
			"items":     []any{map[string]any{"payment_id": r2.ID, "version": r2.Version}},
		}, tok).must(t, 200).into(t, &recRes)
		if len(recRes.Payments) != 1 || recRes.Payments[0].Status != "reconciled" || recRes.Payments[0].ReconcileReference != "BANK-STMT-2026-12" {
			t.Fatalf("unexpected reconcile response %+v", recRes)
		}
		r2 = recRes.Payments[0]

		// Cancelling a reconciled payment is blocked.
		a.do(t, "POST", "/payments/"+r2.ID+"/cancel", map[string]any{
			"version": r2.Version, "reason": "Try cancel reconciled",
		}, tok).code(t, 409, "PAYMENT_RECONCILED")

		// List filter ?status=reconciled finds r2.
		var plist []paymentDTO
		a.do(t, "GET", "/payments?customer_id="+cust.ID+"&status=reconciled", nil, tok).must(t, 200).into(t, &plist)
		if len(plist) != 1 || plist[0].ID != r2.ID {
			t.Fatalf("expected reconciled filter to return r2, got %+v", plist)
		}

		// Issue standalone refund exceeding r2's 200.00 unallocated -> 409 REFUND_EXCEEDS_UNALLOCATED.
		a.do(t, "POST", "/refunds", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "payment_id": r2.ID,
			"amount": "250.00", "reason": "Too big",
		}, tok.with("rf-over-001")).code(t, 409, "REFUND_EXCEEDS_UNALLOCATED")

		// Valid refund of 120.00 against r2's unallocated 200.00.
		var rf1 refundDTO
		a.do(t, "POST", "/refunds", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "payment_id": r2.ID,
			"amount": "120.00", "reference": "NEFT-REF-1", "reason": "Excess deposit refund",
		}, tok.with("rf-1-00001")).must(t, 201).into(t, &rf1)
		if rf1.Amount != "120.00" || rf1.Payment == nil || rf1.Payment.ID != r2.ID {
			t.Fatalf("unexpected standalone refund %+v", rf1)
		}
		a.do(t, "GET", "/payments/"+r2.ID, nil, tok).must(t, 200).into(t, &r2)
		if r2.UnallocatedAmount != "80.00" {
			t.Fatalf("expected r2 unallocated reduced to 80.00, got %s", r2.UnallocatedAmount)
		}

		// Refund without payment_id blocked if customer has no negative credit balance.
		a.do(t, "POST", "/refunds", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash,
			"amount": "50.00", "reason": "No credit on account",
		}, tok.with("rf-nocredit-1")).code(t, 409, "REFUND_EXCEEDS_CREDIT")

		// Standalone refunds list + branch isolation.
		var rlist []refundDTO
		a.do(t, "GET", "/refunds?standalone=true&customer_id="+cust.ID, nil, tok).must(t, 200).into(t, &rlist)
		if len(rlist) != 1 || rlist[0].ID != rf1.ID {
			t.Fatalf("expected 1 standalone refund in list, got %+v", rlist)
		}
		a.do(t, "GET", "/refunds/"+rf1.ID, nil, b2Mgr).must(t, 404)
	})

	t.Run("customer and tenant AR ageing buckets", func(t *testing.T) {
		a.do(t, "GET", "/invoices/"+inv2.ID, nil, tok).must(t, 200).into(t, &inv2)
		baseDate := inv2.InvoiceDate
		if inv2.DueDate != nil && *inv2.DueDate != "" {
			baseDate = *inv2.DueDate
		}
		dt, err := time.Parse("2006-01-02", baseDate)
		if err != nil {
			t.Fatalf("parse base date %q: %v", baseDate, err)
		}

		// Query customer ageing at +45 days past due -> inv2 must fall in days_31_60.
		asOf45 := dt.AddDate(0, 0, 45).Format("2006-01-02")
		var ca struct {
			AsOf     string               `json:"as_of"`
			Summary  customerAgeingRowDTO `json:"summary"`
			Invoices []struct {
				ID          string `json:"id"`
				Bucket      string `json:"bucket"`
				DaysPastDue int    `json:"days_past_due"`
				AmountDue   string `json:"amount_due"`
			} `json:"invoices"`
		}
		a.do(t, "GET", "/customers/"+cust.ID+"/ageing?as_of="+asOf45, nil, tok).must(t, 200).into(t, &ca)
		if ca.Summary.InvoiceCount != 2 || ca.Summary.Days31To60 == "0.00" || ca.Summary.UnallocatedPayments != "80.00" {
			t.Fatalf("unexpected customer ageing summary at +45d: %+v", ca.Summary)
		}
		foundInv2 := false
		for _, bi := range ca.Invoices {
			if bi.ID == inv2.ID {
				foundInv2 = true
				if bi.Bucket != "days_31_60" || bi.DaysPastDue != 45 || !strings.HasPrefix(bi.AmountDue, strings.Split(inv2.GrandTotal, ".")[0]) {
					t.Fatalf("unexpected inv2 ageing bucket: %+v", bi)
				}
			}
		}
		if !foundInv2 {
			t.Fatalf("inv2 missing from customer ageing invoices")
		}

		// Tenant-wide AR ageing report with +100 days -> lands in days_90_plus.
		asOf100 := dt.AddDate(0, 0, 100).Format("2006-01-02")
		var rep struct {
			AsOf      string                 `json:"as_of"`
			Totals    ageingBucketsDTO       `json:"totals"`
			Customers []customerAgeingRowDTO `json:"customers"`
		}
		a.do(t, "GET", "/receivables/ageing?only_overdue=true&as_of="+asOf100, nil, tok).must(t, 200).into(t, &rep)
		// A past as_of would silently show today's balances, so it is refused.
		a.do(t, "GET", "/receivables/ageing?as_of=2020-01-01", nil, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "GET", "/customers/"+cust.ID+"/ageing?as_of=2020-01-01", nil, tok).code(t, 422, "VALIDATION_FAILED")
		if rep.Totals.Days90Plus == "0.00" || len(rep.Customers) != 1 || rep.Customers[0].Customer.ID != cust.ID {
			t.Fatalf("unexpected tenant ageing report at +100d: %+v", rep)
		}
	})
}
