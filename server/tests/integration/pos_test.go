//go:build integration

package integration

import (
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"
)

type creditNoteDTO struct {
	ID               string  `json:"id"`
	Number           string  `json:"number"`
	PosSessionID     *string `json:"pos_session_id"`
	Subtotal         string  `json:"subtotal"`
	TaxTotal         string  `json:"tax_total"`
	RoundOff         string  `json:"round_off"`
	GrandTotal       string  `json:"grand_total"`
	AppliedToInvoice string  `json:"applied_to_invoice"`
	Refunded         string  `json:"refunded"`
	KeptOnAccount    string  `json:"kept_on_account"`
	Lines            []struct {
		InvoicePosition int    `json:"invoice_position"`
		Qty             string `json:"qty"`
		Restock         bool   `json:"restock"`
		TaxableValue    string `json:"taxable_value"`
		CGST            string `json:"cgst"`
	} `json:"lines"`
}

type invoiceExtraDTO struct {
	DiscountTotal  string  `json:"discount_total"`
	AmountCredited string  `json:"amount_credited"`
	AmountDue      string  `json:"amount_due"`
	PaymentStatus  string  `json:"payment_status"`
	CounterStatus  *string `json:"counter_status"`
	Lines          []struct {
		Discount        string `json:"discount"`
		PriceSource     string `json:"price_source"`
		PriceOverridden bool   `json:"price_overridden"`
		TaxableValue    string `json:"taxable_value"`
		ReturnedQty     string `json:"returned_qty"`
	} `json:"lines"`
	CreditNotes []struct {
		Number string `json:"number"`
	} `json:"credit_notes"`
}

func ret(position int, qty string, restock bool) map[string]any {
	return map[string]any{"position": position, "qty": qty, "restock": restock}
}

func TestPOSSessionsDiscountsReturns(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Till Town")
	owner := w.tok
	cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
	key := func(c call) call { return c.with(uuid.NewString()) }
	teaLine := func(qty string, extra ...any) map[string]any { return merge(line(w.tea, qty), extra...) }

	t.Run("sessions: one open per cashier and branch; selling needs one", func(t *testing.T) {
		a.do(t, "POST", "/pos/sessions", map[string]any{"branch_id": w.b1, "opening_float": "0"}, owner).
			code(t, 409, "POS_SESSION_ALREADY_OPEN")
		var cur struct {
			ID *string `json:"id"`
		}
		a.do(t, "GET", "/pos/sessions/current?branch_id="+w.b1, nil, cashier).must(t, 200).into(t, &cur)
		if cur.ID != nil {
			t.Fatalf("cashier has a session already")
		}
		a.do(t, "POST", "/pos/checkout", merge(w.cart(w.b1, line(w.tea, "1")), "payments", []any{pay(w.cash, "118")}),
			key(cashier)).code(t, 409, "POS_SESSION_REQUIRED")
		a.do(t, "POST", "/pos/sessions", map[string]any{"branch_id": w.b2, "opening_float": "0"}, cashier).
			code(t, 403, "BRANCH_ACCESS_DENIED")
		openSession(t, a, cashier, w.b1, "500")
	})

	var cashierSale invoiceDTO
	t.Run("discounts and price overrides", func(t *testing.T) {
		disc := w.cart(w.b1, teaLine("2", "discount_percent", "10"))
		var q invoiceExtraDTO
		a.do(t, "POST", "/pos/quote", disc, cashier).must(t, 200).into(t, &q)
		// 236 − 23.60 = 212.40 tax-inclusive → 180.00 + 16.20 + 16.20; rounded to 212.00.
		if q.DiscountTotal != "23.60" || q.Lines[0].Discount != "23.60" || q.Lines[0].TaxableValue != "180.00" {
			t.Fatalf("discount quote %+v", q)
		}
		a.do(t, "POST", "/pos/quote", w.cart(w.b1, teaLine("1", "unit_price", "100")), cashier).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/pos/quote", w.cart(w.b1, teaLine("1", "discount_percent", "5", "discount_amount", "1")), cashier).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/pos/quote", w.cart(w.b1, teaLine("1", "discount_amount", "200")), cashier).
			code(t, 422, "VALIDATION_FAILED")
		var o invoiceExtraDTO
		a.do(t, "POST", "/pos/quote", w.cart(w.b1, teaLine("1", "unit_price", "100")), owner).must(t, 200).into(t, &o)
		if o.Lines[0].PriceSource != "manual" || !o.Lines[0].PriceOverridden || o.Lines[0].TaxableValue != "84.74" {
			t.Fatalf("override quote %+v", o)
		}
		a.do(t, "POST", "/pos/checkout", merge(disc, "expected_total", "212.00", "payments", []any{
			map[string]any{"payment_mode_id": w.cash, "amount": "212", "tendered": "300"}}), key(cashier)).
			must(t, 201).into(t, &cashierSale)
		if cashierSale.GrandTotal != "212.00" || cashierSale.RoundOff != "-0.40" {
			t.Fatalf("discounted sale %+v", cashierSale)
		}
	})

	t.Run("sales history: my sales", func(t *testing.T) {
		var mine []invoiceDTO
		a.do(t, "GET", "/invoices?created_by=me", nil, cashier).must(t, 200).into(t, &mine)
		if len(mine) != 1 || mine[0].ID != cashierSale.ID {
			t.Fatalf("my sales %+v", mine)
		}
		a.do(t, "GET", "/invoices?created_by=someone", nil, cashier).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("walk-in returns: partial then the rest, refunds, stock", func(t *testing.T) {
		before := stockOf(t, a, owner, w.b1, w.tea)
		path := "/invoices/" + cashierSale.ID + "/credit-notes"
		a.do(t, "POST", path, map[string]any{"reason": "Damaged pack", "lines": []any{ret(0, "1", true)}}, key(cashier)).
			code(t, 403, "FORBIDDEN")
		a.do(t, "POST", path, map[string]any{"reason": "Damaged pack", "lines": []any{ret(0, "1", true)}}, key(owner)).
			code(t, 422, "REFUND_REQUIRED")
		a.do(t, "POST", path, map[string]any{"reason": "", "lines": []any{ret(0, "1", true)}}, key(owner)).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", path, map[string]any{"reason": "x", "lines": []any{ret(0, "3", true)}}, key(owner)).
			code(t, 422, "VALIDATION_FAILED")
		var cn1, cn2 creditNoteDTO
		a.do(t, "POST", path, map[string]any{"reason": "Changed mind", "lines": []any{ret(0, "1", true)},
			"refunds": []any{pay(w.cash, "106")}}, key(owner)).must(t, 201).into(t, &cn1)
		// Half of 180.00 + 16.20 + 16.20 = 106.20, rounded to 106.00.
		if cn1.Subtotal != "90.00" || cn1.TaxTotal != "16.20" || cn1.GrandTotal != "106.00" || cn1.Refunded != "106.00" ||
			cn1.AppliedToInvoice != "0.00" || cn1.PosSessionID == nil || len(cn1.Number) < 3 || cn1.Number[:2] != "CN" {
			t.Fatalf("credit note %+v", cn1)
		}
		if got := stockOf(t, a, owner, w.b1, w.tea); !got.Equal(before.Add(decimal.NewFromInt(1))) {
			t.Fatalf("restock: %s → %s", before, got)
		}
		a.do(t, "POST", path, map[string]any{"reason": "Spoilt", "lines": []any{ret(0, "1", false)},
			"refunds": []any{pay(w.upi, "107")}}, key(owner)).code(t, 422, "REFUND_EXCEEDS_CREDIT")
		a.do(t, "POST", path, map[string]any{"reason": "Spoilt", "lines": []any{ret(0, "1", false)},
			"refunds": []any{pay(w.upi, "106")}}, key(owner)).must(t, 201).into(t, &cn2)
		// The last return takes exactly what is left of the sale.
		if cn2.GrandTotal != "106.00" || cn2.Lines[0].TaxableValue != "90.00" || cn2.Lines[0].Restock {
			t.Fatalf("final credit note %+v", cn2)
		}
		if got := stockOf(t, a, owner, w.b1, w.tea); !got.Equal(before.Add(decimal.NewFromInt(1))) {
			t.Fatalf("written-off goods must not restock: %s", got)
		}
		a.do(t, "POST", path, map[string]any{"reason": "Again", "lines": []any{ret(0, "1", true)},
			"refunds": []any{pay(w.cash, "1")}}, key(owner)).code(t, 422, "VALIDATION_FAILED")
		var inv invoiceExtraDTO
		a.do(t, "GET", "/invoices/"+cashierSale.ID, nil, owner).must(t, 200).into(t, &inv)
		if inv.Lines[0].ReturnedQty != "2.00" || len(inv.CreditNotes) != 2 {
			t.Fatalf("invoice after returns %+v", inv)
		}
	})

	t.Run("customer returns settle the invoice or stay on account", func(t *testing.T) {
		var c customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Cafe Uno"}, owner).must(t, 201).into(t, &c)
		unpaid := w.checkout(t, a, owner, merge(w.cart(w.b1, line(w.tea, "1")), "customer_id", c.ID, "payments", []any{}))
		var cn creditNoteDTO
		a.do(t, "POST", "/invoices/"+unpaid.ID+"/credit-notes", map[string]any{"reason": "Wrong item",
			"lines": []any{ret(0, "1", true)}}, key(owner)).must(t, 201).into(t, &cn)
		if cn.AppliedToInvoice != "118.00" || cn.Refunded != "0.00" || cn.KeptOnAccount != "0.00" {
			t.Fatalf("applied credit note %+v", cn)
		}
		var inv invoiceExtraDTO
		a.do(t, "GET", "/invoices/"+unpaid.ID, nil, owner).must(t, 200).into(t, &inv)
		if inv.AmountCredited != "118.00" || inv.AmountDue != "0.00" || inv.PaymentStatus != "paid" {
			t.Fatalf("settled invoice %+v", inv)
		}
		paid := w.checkout(t, a, owner, merge(w.cart(w.b1, line(w.tea, "1")), "customer_id", c.ID,
			"payments", []any{pay(w.cash, "118")}))
		a.do(t, "POST", "/invoices/"+paid.ID+"/credit-notes", map[string]any{"reason": "Returned",
			"lines": []any{ret(0, "1", true)}}, key(owner)).must(t, 201).into(t, &cn)
		if cn.KeptOnAccount != "118.00" {
			t.Fatalf("kept on account %+v", cn)
		}
		var acct accountDTO
		a.do(t, "GET", "/customers/"+c.ID+"/account", nil, owner).must(t, 200).into(t, &acct)
		if acct.Outstanding != "-118.00" {
			t.Fatalf("advance after return: %s", acct.Outstanding)
		}
		checkReceivables(t, w.owner.Tenant.ID.String())
	})

	t.Run("cash refunds need an open session", func(t *testing.T) {
		sale := w.checkout(t, a, owner, merge(w.cart(w.b2, line(w.tea, "1")), "payments", []any{pay(w.cash, "118")}))
		var cur sessionDTO
		a.do(t, "GET", "/pos/sessions/current?branch_id="+w.b2, nil, owner).must(t, 200).into(t, &cur)
		a.do(t, "POST", "/pos/sessions/"+cur.ID+"/close", map[string]any{"counted_cash": "1118", "version": cur.Version}, owner).
			must(t, 200)
		body := map[string]any{"reason": "Late return", "lines": []any{ret(0, "1", true)}, "refunds": []any{pay(w.cash, "118")}}
		a.do(t, "POST", "/invoices/"+sale.ID+"/credit-notes", body, key(owner)).code(t, 409, "POS_SESSION_REQUIRED")
		body["refunds"] = []any{pay(w.upi, "118")}
		a.do(t, "POST", "/invoices/"+sale.ID+"/credit-notes", body, key(owner)).must(t, 201)
	})

	t.Run("counter board", func(t *testing.T) {
		sale := w.checkout(t, a, owner, merge(w.cart(w.b1, line(w.biscuit, "2")), "send_to_counter", true,
			"payments", []any{pay(w.cash, "21")}))
		var board []struct {
			InvoiceID     string `json:"invoice_id"`
			CounterStatus string `json:"counter_status"`
		}
		a.do(t, "GET", "/pos/counter-board?branch_id="+w.b1, nil, cashier).must(t, 200).into(t, &board)
		if len(board) != 1 || board[0].InvoiceID != sale.ID || board[0].CounterStatus != "preparing" {
			t.Fatalf("board %+v", board)
		}
		path := "/invoices/" + sale.ID + "/counter-status"
		a.do(t, "POST", path, map[string]any{"counter_status": "preparing"}, cashier).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", path, map[string]any{"counter_status": "ready"}, cashier).must(t, 200)
		a.do(t, "POST", path, map[string]any{"counter_status": "ready"}, cashier).code(t, 409, "INVALID_TRANSITION")
		a.do(t, "POST", path, map[string]any{"counter_status": "handed_over"}, cashier).must(t, 200)
		a.do(t, "GET", "/pos/counter-board?branch_id="+w.b1, nil, cashier).must(t, 200).into(t, &board)
		if len(board) != 0 {
			t.Fatalf("board after hand-over %+v", board)
		}
		a.do(t, "GET", "/pos/counter-board?branch_id="+w.b2, nil, cashier).code(t, 403, "BRANCH_ACCESS_DENIED")
	})

	t.Run("closing a session reconciles the cash", func(t *testing.T) {
		var cur sessionDTO
		a.do(t, "GET", "/pos/sessions/current?branch_id="+w.b1, nil, cashier).must(t, 200).into(t, &cur)
		// Float 500 + cash sale 212 = 712 (change given isn't takings).
		if cur.Summary.SalesCount != 1 || cur.Summary.SalesTotal != "212.00" || cur.Summary.DiscountTotal != "23.60" ||
			cur.Summary.ExpectedCash != "712.00" {
			t.Fatalf("cashier summary %+v", cur.Summary)
		}
		var ownerB1 sessionDTO
		a.do(t, "GET", "/pos/sessions/current?branch_id="+w.b1, nil, owner).must(t, 200).into(t, &ownerB1)
		// The owner's session paid back 106 in cash and took 118 + 21 in cash.
		if ownerB1.Summary.CreditNotesCount != 4 || ownerB1.Summary.ExpectedCash != "1033.00" {
			t.Fatalf("owner summary %+v", ownerB1.Summary)
		}
		a.do(t, "GET", "/pos/sessions/"+ownerB1.ID, nil, cashier).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/pos/sessions/"+cur.ID+"/close", map[string]any{"counted_cash": "700", "version": cur.Version + 1},
			cashier).code(t, 409, "VERSION_CONFLICT")
		var closed sessionDTO
		a.do(t, "POST", "/pos/sessions/"+cur.ID+"/close", map[string]any{"counted_cash": "700", "note": "Short",
			"version": cur.Version}, cashier).must(t, 200).into(t, &closed)
		if closed.Status != "closed" || closed.ExpectedCash == nil || *closed.ExpectedCash != "712.00" ||
			*closed.CashDifference != "-12.00" {
			t.Fatalf("closed %+v", closed)
		}
		a.do(t, "POST", "/pos/sessions/"+cur.ID+"/close", map[string]any{"counted_cash": "700", "version": closed.Version},
			cashier).code(t, 409, "INVALID_TRANSITION")
		var all []sessionDTO
		a.do(t, "GET", "/pos/sessions?branch_id="+w.b1, nil, owner).must(t, 200).into(t, &all)
		if len(all) != 2 {
			t.Fatalf("manager sees %d sessions at branch 1", len(all))
		}
		var own []sessionDTO
		a.do(t, "GET", "/pos/sessions", nil, cashier).must(t, 200).into(t, &own)
		if len(own) != 1 {
			t.Fatalf("cashier sees %d sessions", len(own))
		}
		// After closing, a new shift can start.
		openSession(t, a, cashier, w.b1, "0")
	})

	t.Run("parallel returns never exceed the sale", func(t *testing.T) {
		var c customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Race Cafe"}, owner).must(t, 201).into(t, &c)
		sale := w.checkout(t, a, owner, merge(w.cart(w.b1, line(w.tea, "3")), "customer_id", c.ID,
			"payments", []any{pay(w.cash, "354")}))
		var (
			wg     sync.WaitGroup
			mu     sync.Mutex
			ok     int
			totals = decimal.Zero
		)
		for i := 0; i < 6; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := a.do(t, "POST", "/invoices/"+sale.ID+"/credit-notes", map[string]any{"reason": "Race",
					"lines": []any{ret(0, "1", true)}}, key(owner))
				mu.Lock()
				defer mu.Unlock()
				switch r.status {
				case 201:
					var cn creditNoteDTO
					r.into(t, &cn)
					ok++
					totals = totals.Add(decimal.RequireFromString(cn.GrandTotal))
				case 422:
				default:
					t.Errorf("parallel return: %d %s", r.status, r.Error.Code)
				}
			}()
		}
		wg.Wait()
		if ok != 3 || !totals.Equal(decimal.NewFromInt(354)) {
			t.Fatalf("%d returns totalling %s", ok, totals)
		}
		checkLedger(t, w.owner.Tenant.ID.String())
		checkReceivables(t, w.owner.Tenant.ID.String())
	})

	t.Run("refund_rest_to refunds exactly what is due back", func(t *testing.T) {
		sale := w.checkout(t, a, owner, merge(w.cart(w.b1, line(w.tea, "2")), "payments", []any{pay(w.cash, "236")}))
		path := "/invoices/" + sale.ID + "/credit-notes"
		a.do(t, "POST", path, map[string]any{"reason": "Both", "lines": []any{ret(0, "1", true)},
			"refunds": []any{pay(w.cash, "1")}, "refund_rest_to": w.cash}, key(owner)).code(t, 422, "VALIDATION_FAILED")
		var cn1, cn2 creditNoteDTO
		a.do(t, "POST", path, map[string]any{"reason": "One back", "lines": []any{ret(0, "1", true)},
			"refund_rest_to": w.cash}, key(owner)).must(t, 201).into(t, &cn1)
		if cn1.Refunded != cn1.GrandTotal || cn1.KeptOnAccount != "0.00" || cn1.GrandTotal != "118.00" {
			t.Fatalf("first %+v", cn1)
		}
		a.do(t, "POST", path, map[string]any{"reason": "Other back", "lines": []any{ret(0, "1", false)},
			"refund_rest_to": w.upi, "refund_reference": "UTR42"}, key(owner)).must(t, 201).into(t, &cn2)
		if cn2.Refunded != "118.00" {
			t.Fatalf("second %+v", cn2)
		}
		checkLedger(t, w.owner.Tenant.ID.String())
	})
}

func stockOf(t *testing.T, a *app, c call, branch, variant string) decimal.Decimal {
	t.Helper()
	var levels []stockLevelDTO
	a.do(t, "GET", "/inventory/variants/"+variant+"/stock", nil, c).must(t, 200).into(t, &levels)
	for _, l := range levels {
		if l.Branch.ID == branch {
			return decimal.RequireFromString(l.OnHand)
		}
	}
	return decimal.Zero
}
