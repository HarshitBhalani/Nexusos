//go:build integration

package integration

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

type invoiceDTO struct {
	ID             string  `json:"id"`
	DocKind        string  `json:"doc_kind"`
	Number         *string `json:"number"`
	Status         string  `json:"status"`
	PaymentStatus  string  `json:"payment_status"`
	CustomerName   string  `json:"customer_name"`
	InvoiceDate    string  `json:"invoice_date"`
	DueDate        *string `json:"due_date"`
	PricingTaxMode string  `json:"pricing_tax_mode"`
	Subtotal       string  `json:"subtotal"`
	CGSTTotal      string  `json:"cgst_total"`
	SGSTTotal      string  `json:"sgst_total"`
	TaxTotal       string  `json:"tax_total"`
	RoundOff       string  `json:"round_off"`
	GrandTotal     string  `json:"grand_total"`
	AmountPaid     string  `json:"amount_paid"`
	AmountDue      string  `json:"amount_due"`
	Declaration    string  `json:"declaration"`
	Branch         struct {
		ID string `json:"id"`
	} `json:"branch"`
	Lines []struct {
		SKU          string `json:"sku"`
		Qty          string `json:"qty"`
		UnitPrice    string `json:"unit_price"`
		PriceSource  string `json:"price_source"`
		TaxRate      string `json:"tax_rate"`
		TaxableValue string `json:"taxable_value"`
		CGST         string `json:"cgst"`
		SGST         string `json:"sgst"`
		LineTotal    string `json:"line_total"`
	} `json:"lines"`
	Payments []struct {
		Source   string  `json:"source"`
		Amount   string  `json:"amount"`
		Tendered *string `json:"tendered"`
		Change   *string `json:"change"`
	} `json:"payments"`
}

type sessionDTO struct {
	ID             string  `json:"id"`
	Status         string  `json:"status"`
	OpeningFloat   string  `json:"opening_float"`
	ExpectedCash   *string `json:"expected_cash"`
	CountedCash    *string `json:"counted_cash"`
	CashDifference *string `json:"cash_difference"`
	Version        int     `json:"version"`
	Summary        struct {
		SalesCount       int         `json:"sales_count"`
		SalesTotal       string      `json:"sales_total"`
		DiscountTotal    string      `json:"discount_total"`
		OnAccountTotal   string      `json:"on_account_total"`
		CreditNotesCount int         `json:"credit_notes_count"`
		CreditNotesTotal string      `json:"credit_notes_total"`
		ExpectedCash     string      `json:"expected_cash"`
		Takings          []modeTotal `json:"takings"`
		Refunds          []modeTotal `json:"refunds"`
	} `json:"summary"`
}

type modeTotal struct {
	Type   string `json:"type"`
	Amount string `json:"amount"`
}

type paymentModeDTO struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Active  bool   `json:"active"`
	Version int    `json:"version"`
}

type accountDTO struct {
	Outstanding     string  `json:"outstanding"`
	CreditLimit     *string `json:"credit_limit"`
	AvailableCredit *string `json:"available_credit"`
	Group           *struct {
		Outstanding string `json:"outstanding"`
	} `json:"group"`
	OpenInvoices struct {
		Count     int    `json:"count"`
		AmountDue string `json:"amount_due"`
	} `json:"open_invoices"`
}

// shopWorld is a GST-registered shop (Maharashtra) with two branches, a
// composition-scheme sweets counter, and two taxed items in stock.
type shopWorld struct {
	owner         session
	tok           call
	b1, b2, sweet string
	tea, biscuit  string // variant ids, 18% GST, tax-inclusive shelf prices 118 and 10.50
	cash, upi     string // payment mode ids
}

func newShopWorld(t *testing.T, a *app, name string) shopWorld {
	t.Helper()
	w := shopWorld{owner: a.signUp(t, uniqueEmail(strings.ToLower(strings.ReplaceAll(name, " ", "-"))), name)}
	w.tok = call{token: w.owner.AccessToken}
	var reg, comp, b1, b2, sweet idv
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": name + " Pvt Ltd", "tax_regime": "gst_regular",
		"tax_id": validGSTIN(t, "27AABCT1332L1Z")}, w.tok).must(t, 201).into(t, &reg)
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": name + " Sweets", "tax_regime": "gst_composition",
		"tax_id": validGSTIN(t, "27AAFCS1234K1Z")}, w.tok).must(t, 201).into(t, &comp)
	for _, b := range []struct {
		ent, name, code string
		into            *idv
	}{{reg.ID, "Main", "MAIN", &b1}, {reg.ID, "Second", "SEC", &b2}, {comp.ID, "Sweets", "SWEET", &sweet}} {
		a.do(t, "POST", "/branches", map[string]any{"business_entity_id": b.ent, "name": b.name, "code": b.code,
			"state_code": "27"}, w.tok).must(t, 201).into(t, b.into)
	}
	w.b1, w.b2, w.sweet = b1.ID, b2.ID, sweet.ID

	unit, tax := catalogBasics(t, a, w.owner.AccessToken)
	product := func(name, sku, price string) string {
		var p productDTO
		a.do(t, "POST", "/products", map[string]any{"name": name, "unit_id": unit.ID, "tax_class_id": tax.ID,
			"variants": []map[string]any{{"sku": sku, "standard_price": price}}}, w.tok).must(t, 201).into(t, &p)
		return p.Variants[0].ID
	}
	w.tea, w.biscuit = product("Tea 500g", "TEA-500", "118"), product("Biscuits", "BIS-1", "10.50")
	for _, b := range []string{w.b1, w.b2, w.sweet} {
		var d stockDocDTO
		a.do(t, "POST", "/stock-documents", map[string]any{"type": "opening", "branch_id": b,
			"lines": []any{line(w.tea, "100"), line(w.biscuit, "50")}}, w.tok).must(t, 201).into(t, &d)
		a.do(t, "POST", "/stock-documents/"+d.ID+"/post", nil, w.tok).must(t, 200)
	}
	var modes []paymentModeDTO
	a.do(t, "GET", "/payment-modes", nil, w.tok).must(t, 200).into(t, &modes)
	for _, m := range modes {
		switch m.Type {
		case "cash":
			w.cash = m.ID
		case "upi":
			w.upi = m.ID
		}
	}
	for _, b := range []string{w.b1, w.b2, w.sweet} {
		openSession(t, a, w.tok, b, "1000")
	}
	return w
}

// openSession opens the caller's till session at a branch.
func openSession(t *testing.T, a *app, c call, branch, float string) sessionDTO {
	t.Helper()
	var s sessionDTO
	a.do(t, "POST", "/pos/sessions", map[string]any{"branch_id": branch, "opening_float": float}, c).must(t, 201).into(t, &s)
	return s
}

func (w shopWorld) cart(branch string, lines ...map[string]any) map[string]any {
	return map[string]any{"branch_id": branch, "lines": lines}
}

func pay(mode, amount string) map[string]any {
	return map[string]any{"payment_mode_id": mode, "amount": amount}
}

func (c call) with(key string) call {
	c.headers = map[string]string{"Idempotency-Key": key}
	return c
}

func (w shopWorld) checkout(t *testing.T, a *app, c call, body map[string]any) invoiceDTO {
	t.Helper()
	var inv invoiceDTO
	a.do(t, "POST", "/pos/checkout", body, c.with(uuid.NewString())).must(t, 201).into(t, &inv)
	return inv
}

func merge(m map[string]any, kv ...any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i].(string)] = kv[i+1]
	}
	return out
}

func invoiceSerial(t *testing.T, number *string, prefix string) int {
	t.Helper()
	if number == nil || !strings.HasPrefix(*number, prefix) || len(*number) > 16 {
		t.Fatalf("number %v, want prefix %s and at most 16 characters", number, prefix)
	}
	n, err := strconv.Atoi((*number)[strings.LastIndexByte(*number, '-')+1:])
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// checkReceivables asserts the C1 invariant: each cached balance equals the
// sum of the customer's ledger entries.
func checkReceivables(t *testing.T, tenantID string) {
	t.Helper()
	db := pool(t, env.ownerURL, 1)
	var bad int
	if err := db.QueryRow(testCtx(t), `SELECT count(*) FROM customer_balances b
		WHERE b.tenant_id = $1 AND b.balance <> COALESCE((SELECT sum(e.debit - e.credit) FROM ledger_entries e
		  WHERE e.tenant_id = b.tenant_id AND e.customer_id = b.customer_id), 0)`, tenantID).Scan(&bad); err != nil {
		t.Fatal(err)
	}
	if bad != 0 {
		t.Fatalf("%d customer balances differ from their ledger", bad)
	}
}

func TestBillingCheckout(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Chai Corner")
	tok := w.tok
	teaCart := w.cart(w.b1, line(w.tea, "2"), line(w.biscuit, "3"))

	t.Run("payment modes are seeded and managed", func(t *testing.T) {
		var modes []paymentModeDTO
		a.do(t, "GET", "/payment-modes", nil, tok).must(t, 200).into(t, &modes)
		names := []string{}
		for _, m := range modes {
			names = append(names, m.Name)
		}
		if strings.Join(names, ",") != "Cash,UPI,Card,Bank transfer,Cheque" {
			t.Fatalf("seeded modes %v", names)
		}
		var wallet paymentModeDTO
		a.do(t, "POST", "/payment-modes", map[string]any{"name": "Wallet", "type": "other"}, tok).must(t, 201).into(t, &wallet)
		a.do(t, "POST", "/payment-modes", map[string]any{"name": "wallet", "type": "other"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/payment-modes", map[string]any{"name": "Barter", "type": "goats"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PATCH", "/payment-modes/"+wallet.ID, map[string]any{"active": false, "version": wallet.Version + 1}, tok).
			code(t, 409, "VERSION_CONFLICT")
		a.do(t, "PATCH", "/payment-modes/"+wallet.ID, map[string]any{"active": false, "version": wallet.Version}, tok).must(t, 200)
		a.do(t, "GET", "/payment-modes", nil, tok).must(t, 200).into(t, &modes)
		if len(modes) != 5 {
			t.Fatalf("inactive mode listed: %d", len(modes))
		}
		a.do(t, "GET", "/payment-modes?include_inactive=true", nil, tok).must(t, 200).into(t, &modes)
		if len(modes) != 6 {
			t.Fatalf("include_inactive: %d", len(modes))
		}
		// A switched-off mode can't take money.
		a.do(t, "POST", "/pos/checkout", merge(teaCart, "payments", []any{pay(wallet.ID, "268.00")}), tok.with(uuid.NewString())).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("quote: tax-inclusive prices split exactly, total rounded (A9)", func(t *testing.T) {
		var q invoiceDTO
		a.do(t, "POST", "/pos/quote", teaCart, tok).must(t, 200).into(t, &q)
		// Tea 2 × 118 = 236 → 200.00 + 18.00 + 18.00. Biscuits 3 × 10.50 = 31.50 → 26.70 + 2.40 + 2.40.
		if q.DocKind != "tax_invoice" || q.Lines[0].TaxableValue != "200.00" || q.Lines[0].CGST != "18.00" ||
			q.Lines[1].TaxableValue != "26.70" || q.Lines[1].LineTotal != "31.50" {
			t.Fatalf("quote lines %+v", q.Lines)
		}
		if q.Subtotal != "226.70" || q.TaxTotal != "40.80" || q.RoundOff != "0.50" || q.GrandTotal != "268.00" {
			t.Fatalf("quote totals %+v", q)
		}
	})

	var first invoiceDTO
	t.Run("walk-in checkout: invoice, stock, split payment with change", func(t *testing.T) {
		a.do(t, "POST", "/pos/checkout", teaCart, tok).code(t, 422, "IDEMPOTENCY_KEY_REQUIRED")
		key := uuid.NewString()
		body := merge(teaCart, "customer_name", "Asha", "expected_total", "268.00", "payments", []any{
			map[string]any{"payment_mode_id": w.cash, "amount": "200", "tendered": "500"}, pay(w.upi, "68")})
		a.do(t, "POST", "/pos/checkout", body, tok.with(key)).must(t, 201).into(t, &first)
		if first.Status != "finalised" || first.PaymentStatus != "paid" || first.GrandTotal != "268.00" ||
			first.AmountDue != "0.00" || first.CustomerName != "Asha" || first.DueDate != nil {
			t.Fatalf("invoice %+v", first)
		}
		if invoiceSerial(t, first.Number, "INV") != 1 {
			t.Fatalf("first number %s", *first.Number)
		}
		if len(first.Payments) != 2 || first.Payments[0].Change == nil || *first.Payments[0].Change != "300.00" {
			t.Fatalf("payments %+v", first.Payments)
		}
		// A retry returns the same sale and changes nothing.
		var again invoiceDTO
		r := a.do(t, "POST", "/pos/checkout", body, tok.with(key)).must(t, 201)
		r.into(t, &again)
		if again.ID != first.ID || r.header.Get("Idempotent-Replayed") != "true" {
			t.Fatalf("replay gave %s (replayed=%q)", again.ID, r.header.Get("Idempotent-Replayed"))
		}
		var levels []stockLevelDTO
		a.do(t, "GET", "/inventory/stock?branch_id="+w.b1, nil, tok).must(t, 200).into(t, &levels)
		for _, l := range levels {
			if (l.Variant.ID == w.tea && l.OnHand != "98.00") || (l.Variant.ID == w.biscuit && l.OnHand != "47.00") {
				t.Fatalf("stock after sale %+v", l)
			}
		}
		var moves []movementDTO
		a.do(t, "GET", "/inventory/movements?branch_id="+w.b1+"&variant_id="+w.tea, nil, tok).must(t, 200).into(t, &moves)
		if len(moves) == 0 || moves[0].Type != "sale" || moves[0].Qty != "-2.00" {
			t.Fatalf("movements %+v", moves)
		}
		var got invoiceDTO
		a.do(t, "GET", "/invoices/"+first.ID, nil, tok).must(t, 200).into(t, &got)
		if got.Number == nil || *got.Number != *first.Number || len(got.Lines) != 2 || got.Lines[1].SKU != "BIS-1" {
			t.Fatalf("read back %+v", got)
		}
	})

	t.Run("checkout refusals", func(t *testing.T) {
		post := func(body map[string]any) resp {
			return a.do(t, "POST", "/pos/checkout", body, tok.with(uuid.NewString()))
		}
		post(merge(teaCart, "payments", []any{pay(w.cash, "200")})).code(t, 422, "PAYMENT_INCOMPLETE")
		post(merge(teaCart, "payments", []any{pay(w.cash, "300")})).code(t, 422, "PAYMENT_EXCEEDS_TOTAL")
		post(merge(teaCart, "payments", []any{map[string]any{"payment_mode_id": w.upi, "amount": "268", "tendered": "300"}})).
			code(t, 422, "VALIDATION_FAILED")
		post(merge(teaCart, "expected_total", "250.00", "payments", []any{pay(w.cash, "268")})).code(t, 409, "PRICE_CHANGED")
		post(merge(w.cart(w.b1, line(w.tea, "1.5")), "payments", []any{pay(w.cash, "177")})).code(t, 422, "VALIDATION_FAILED")
		post(merge(w.cart(w.b1), "payments", []any{})).code(t, 422, "VALIDATION_FAILED")
		// More than the branch holds: warn (the default) until confirmed (A2).
		big := w.cart(w.b2, line(w.biscuit, "60"))
		post(merge(big, "payments", []any{pay(w.cash, "630")})).code(t, 409, "NEGATIVE_STOCK_WARNING")
		var inv invoiceDTO
		post(merge(big, "payments", []any{pay(w.cash, "630")}, "allow_negative_stock", true)).must(t, 201).into(t, &inv)
		if invoiceSerial(t, inv.Number, "INV") != 2 {
			t.Fatalf("refused sales must not use numbers: got %s", *inv.Number)
		}
	})

	t.Run("composition branch issues a bill of supply without tax", func(t *testing.T) {
		inv := w.checkout(t, a, tok, merge(w.cart(w.sweet, line(w.tea, "1")), "payments", []any{pay(w.cash, "118")}))
		if inv.DocKind != "bill_of_supply" || inv.TaxTotal != "0.00" || inv.GrandTotal != "118.00" || inv.Declaration == "" {
			t.Fatalf("bill of supply %+v", inv)
		}
		if invoiceSerial(t, inv.Number, "BOS") != 1 {
			t.Fatalf("number %s", *inv.Number)
		}
	})

	t.Run("on account: credit limit, override, due date, receipts, ledger", func(t *testing.T) {
		var hotel, other customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Hotel Blue", "type": "business", "credit_limit": "500",
			"credit_days": 15}, tok).must(t, 201).into(t, &hotel)
		a.do(t, "POST", "/customers", map[string]any{"name": "Other Café"}, tok).must(t, 201).into(t, &other)
		sale := merge(teaCart, "customer_id", hotel.ID, "payments", []any{})

		inv1 := w.checkout(t, a, tok, sale)
		if inv1.PaymentStatus != "unpaid" || inv1.AmountDue != "268.00" || inv1.DueDate == nil {
			t.Fatalf("on-account invoice %+v", inv1)
		}
		if d, _ := time.Parse(time.DateOnly, inv1.InvoiceDate); d.AddDate(0, 0, 15).Format(time.DateOnly) != *inv1.DueDate {
			t.Fatalf("due %s for %s", *inv1.DueDate, inv1.InvoiceDate)
		}
		var acct accountDTO
		a.do(t, "GET", "/customers/"+hotel.ID+"/account", nil, tok).must(t, 200).into(t, &acct)
		if acct.Outstanding != "268.00" || acct.AvailableCredit == nil || *acct.AvailableCredit != "232.00" ||
			acct.OpenInvoices.Count != 1 {
			t.Fatalf("account %+v", acct)
		}
		a.do(t, "POST", "/pos/checkout", sale, tok.with(uuid.NewString())).code(t, 409, "CREDIT_LIMIT_EXCEEDED")
		// Part-payment brings it within the limit.
		inv2 := w.checkout(t, a, tok, merge(sale, "payments", []any{pay(w.cash, "100")}))
		if inv2.PaymentStatus != "partial" || inv2.AmountDue != "168.00" {
			t.Fatalf("part-paid %+v", inv2)
		}
		// A cashier can't override the limit; the owner can.
		cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
		openSession(t, a, cashier, w.b1, "0")
		a.do(t, "POST", "/pos/checkout", merge(sale, "override_credit_limit", true), cashier.with(uuid.NewString())).
			code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/pos/checkout", sale, cashier.with(uuid.NewString())).code(t, 409, "CREDIT_LIMIT_EXCEEDED")
		inv3 := w.checkout(t, a, tok, merge(sale, "override_credit_limit", true))

		// Receipts: apply to invoices, the rest stays as an advance.
		rc := func(body map[string]any) resp { return a.do(t, "POST", "/payments", body, tok.with(uuid.NewString())) }
		base := map[string]any{"customer_id": hotel.ID, "branch_id": w.b1, "payment_mode_id": w.upi, "amount": "700"}
		rc(merge(base, "allocations", []any{map[string]any{"invoice_id": inv1.ID, "amount": "300"}})).code(t, 422, "VALIDATION_FAILED")
		rc(merge(base, "amount", "100", "allocations", []any{map[string]any{"invoice_id": inv1.ID, "amount": "268"}})).
			code(t, 422, "VALIDATION_FAILED")
		rc(merge(base, "allocations", []any{map[string]any{"invoice_id": first.ID, "amount": "10"}})).code(t, 422, "VALIDATION_FAILED")
		rc(merge(base, "received_on", "2999-01-01")).code(t, 422, "VALIDATION_FAILED")
		var receipt struct {
			Number            *string `json:"number"`
			UnallocatedAmount string  `json:"unallocated_amount"`
			Allocations       []struct {
				Amount string `json:"amount"`
			} `json:"allocations"`
		}
		rc(merge(base, "allocations", []any{map[string]any{"invoice_id": inv1.ID, "amount": "268"},
			map[string]any{"invoice_id": inv2.ID, "amount": "168"}})).must(t, 201).into(t, &receipt)
		if receipt.Number == nil || !strings.HasPrefix(*receipt.Number, "RCT") || receipt.UnallocatedAmount != "264.00" ||
			len(receipt.Allocations) != 2 {
			t.Fatalf("receipt %+v", receipt)
		}
		var paid invoiceDTO
		a.do(t, "GET", "/invoices/"+inv1.ID, nil, tok).must(t, 200).into(t, &paid)
		if paid.PaymentStatus != "paid" || len(paid.Payments) != 1 || paid.Payments[0].Source != "receipt" {
			t.Fatalf("paid invoice %+v", paid)
		}
		// 268 + 268 + 268 − 100 − 700 = 4 still owed (inv3 minus the advance).
		a.do(t, "GET", "/customers/"+hotel.ID+"/account", nil, tok).must(t, 200).into(t, &acct)
		if acct.Outstanding != "4.00" || acct.OpenInvoices.Count != 1 || acct.OpenInvoices.AmountDue != "268.00" {
			t.Fatalf("account after receipt %+v", acct)
		}
		var st struct {
			OpeningBalance string `json:"opening_balance"`
			ClosingBalance string `json:"closing_balance"`
			TotalDebit     string `json:"total_debit"`
			TotalCredit    string `json:"total_credit"`
			Entries        []struct {
				DocType string `json:"doc_type"`
				Balance string `json:"balance"`
			} `json:"entries"`
		}
		a.do(t, "GET", "/customers/"+hotel.ID+"/ledger", nil, tok).must(t, 200).into(t, &st)
		if st.OpeningBalance != "0.00" || st.ClosingBalance != "4.00" || st.TotalDebit != "804.00" ||
			st.TotalCredit != "800.00" || len(st.Entries) != 5 || st.Entries[len(st.Entries)-1].Balance != "4.00" {
			t.Fatalf("statement %+v", st)
		}
		_ = inv3
		// The opening balance can't change once the account has history.
		var cur customerDTO
		a.do(t, "GET", "/customers/"+hotel.ID, nil, tok).must(t, 200).into(t, &cur)
		a.do(t, "PATCH", "/customers/"+hotel.ID, map[string]any{"opening_balance": "50", "version": cur.Version}, tok).
			code(t, 409, "OPENING_BALANCE_LOCKED")
		// A walk-in customer record that isn't approved can't buy on account.
		var pending customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "New Walk-in"}, call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}).
			must(t, 201).into(t, &pending)
		a.do(t, "POST", "/pos/checkout", merge(teaCart, "customer_id", pending.ID, "payments", []any{}), tok.with(uuid.NewString())).
			code(t, 422, "CUSTOMER_NOT_APPROVED")
		checkReceivables(t, w.owner.Tenant.ID.String())
	})

	t.Run("group credit limit covers all its outlets (A6)", func(t *testing.T) {
		var g idv
		a.do(t, "POST", "/customer-groups", map[string]any{"name": "Hotel Chain", "credit_limit": "300"}, tok).must(t, 201).into(t, &g)
		var o1, o2 customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Chain Outlet 1", "group_id": g.ID}, tok).must(t, 201).into(t, &o1)
		a.do(t, "POST", "/customers", map[string]any{"name": "Chain Outlet 2", "group_id": g.ID}, tok).must(t, 201).into(t, &o2)
		w.checkout(t, a, tok, merge(teaCart, "customer_id", o1.ID, "payments", []any{}))
		r := a.do(t, "POST", "/pos/checkout", merge(teaCart, "customer_id", o2.ID, "payments", []any{}), tok.with(uuid.NewString()))
		r.code(t, 409, "CREDIT_LIMIT_EXCEEDED")
		if r.Error.Details["scope"] != "group" {
			t.Fatalf("details %v", r.Error.Details)
		}
		var acct accountDTO
		a.do(t, "GET", "/customers/"+o2.ID+"/account", nil, tok).must(t, 200).into(t, &acct)
		if acct.Outstanding != "0.00" || acct.Group == nil || acct.Group.Outstanding != "268.00" {
			t.Fatalf("outlet account %+v", acct)
		}
	})

	t.Run("exclusive pricing adds tax on top; round-off off", func(t *testing.T) {
		var ten struct {
			Version int `json:"version"`
		}
		a.do(t, "GET", "/tenant", nil, tok).must(t, 200).into(t, &ten)
		a.do(t, "PATCH", "/tenant", map[string]any{"pricing_tax_mode": "sometimes", "version": ten.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PATCH", "/tenant", map[string]any{"pricing_tax_mode": "exclusive", "round_off_step": nil,
			"version": ten.Version}, tok).must(t, 200)
		var q invoiceDTO
		a.do(t, "POST", "/pos/quote", w.cart(w.b1, line(w.tea, "1"), line(w.biscuit, "1")), tok).must(t, 200).into(t, &q)
		// 118 + 21.24 tax, 10.50 + 1.90 tax (0.945 → 0.95 per half), no rounding.
		if q.PricingTaxMode != "exclusive" || q.Subtotal != "128.50" || q.TaxTotal != "23.14" || q.RoundOff != "0.00" ||
			q.GrandTotal != "151.64" {
			t.Fatalf("exclusive quote %+v", q)
		}
	})

	t.Run("branch scope and isolation", func(t *testing.T) {
		cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
		a.do(t, "POST", "/pos/checkout", merge(w.cart(w.b2, line(w.tea, "1")), "payments", []any{pay(w.cash, "139.24")}),
			cashier.with(uuid.NewString())).code(t, 403, "BRANCH_ACCESS_DENIED")
		a.do(t, "POST", "/pos/quote", w.cart(w.b2, line(w.tea, "1")), cashier).code(t, 403, "BRANCH_ACCESS_DENIED")
		var list []invoiceDTO
		a.do(t, "GET", "/invoices?page_size=100", nil, cashier).must(t, 200).into(t, &list)
		for _, inv := range list {
			if inv.Branch.ID != w.b1 {
				t.Fatalf("cashier sees branch %s", inv.Branch.ID)
			}
		}
		var b2 []invoiceDTO
		a.do(t, "GET", "/invoices?branch_id="+w.b2, nil, tok).must(t, 200).into(t, &b2)
		if len(b2) != 1 {
			t.Fatalf("branch 2 invoices %d", len(b2))
		}
		a.do(t, "GET", "/invoices/"+b2[0].ID, nil, cashier).code(t, 404, "RESOURCE_NOT_FOUND")
		// A cashier can't record receipts or see customer ledgers.
		a.do(t, "POST", "/payments", map[string]any{}, cashier.with(uuid.NewString())).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/payment-modes", map[string]any{"name": "X", "type": "other"}, cashier).code(t, 403, "FORBIDDEN")

		other := a.signUp(t, uniqueEmail("billing-other"), "Other Shop")
		a.do(t, "GET", "/invoices/"+first.ID, nil, call{token: other.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
		var none []invoiceDTO
		a.do(t, "GET", "/invoices", nil, call{token: other.AccessToken}).must(t, 200).into(t, &none)
		if len(none) != 0 {
			t.Fatalf("other tenant sees %d invoices", len(none))
		}
	})
	checkLedger(t, w.owner.Tenant.ID.String())
}

// staffTokenIn adds a member with roleKey limited to branches.
func staffTokenIn(t *testing.T, a *app, owner session, roleKey string, branches ...string) string {
	t.Helper()
	staff := a.signUp(t, uniqueEmail(roleKey), roleKey+" home")
	addMember(t, owner.Tenant.ID, staff.User.ID, roleKey, branches...)
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID}, call{token: staff.AccessToken}).
		must(t, 200).into(t, &sw)
	return sw.AccessToken
}

// TestBillingConcurrency is the Phase 5 exit check for billing: parallel
// checkouts never oversell under "block" and leave gap-free invoice numbers,
// a double-submitted sale is created once, and parallel on-account sales
// never exceed a credit limit.
func TestBillingConcurrency(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Rush Hour")
	setNegativePolicy(t, a, w.tok, "block")

	t.Run("100 parallel checkouts against 60 in stock", func(t *testing.T) {
		var d stockDocDTO
		a.do(t, "POST", "/stock-documents", map[string]any{"type": "damage", "branch_id": w.b1, "reason": "Spoilt",
			"lines": []any{line(w.tea, "40")}}, w.tok).must(t, 201).into(t, &d)
		a.do(t, "POST", "/stock-documents/"+d.ID+"/post", nil, w.tok).must(t, 200)

		const n = 100
		var (
			wg      sync.WaitGroup
			mu      sync.Mutex
			serials []int
			refused int
			other   []string
		)
		body := merge(w.cart(w.b1, line(w.tea, "1")), "payments", []any{pay(w.cash, "118")})
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := a.do(t, "POST", "/pos/checkout", body, w.tok.with(uuid.NewString()))
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.status == 201:
					var inv invoiceDTO
					r.into(t, &inv)
					serials = append(serials, invoiceSerial(t, inv.Number, "INV"))
				case r.status == 409 && r.Error.Code == "INSUFFICIENT_STOCK":
					refused++
				default:
					other = append(other, fmt.Sprintf("%d %s", r.status, r.Error.Code))
				}
			}()
		}
		wg.Wait()
		if len(other) > 0 || len(serials) != 60 || refused != 40 {
			t.Fatalf("sold %d, refused %d, other %v", len(serials), refused, other)
		}
		sort.Ints(serials)
		for i, s := range serials {
			if s != i+1 {
				t.Fatalf("numbers not gap-free: %v", serials)
			}
		}
		var levels []stockLevelDTO
		a.do(t, "GET", "/inventory/stock?branch_id="+w.b1, nil, w.tok).must(t, 200).into(t, &levels)
		for _, l := range levels {
			if l.Variant.ID == w.tea && l.OnHand != "0.00" {
				t.Fatalf("tea left %s", l.OnHand)
			}
		}
		checkLedger(t, w.owner.Tenant.ID.String())
	})

	t.Run("double submit creates one sale", func(t *testing.T) {
		key := uuid.NewString()
		body := merge(w.cart(w.b2, line(w.biscuit, "1")), "payments", []any{pay(w.cash, "11")}, "notes", "double tap") // 10.50 rounds to 11
		var (
			wg  sync.WaitGroup
			mu  sync.Mutex
			ids = map[string]bool{}
		)
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := a.do(t, "POST", "/pos/checkout", body, w.tok.with(key))
				mu.Lock()
				defer mu.Unlock()
				if r.status == 201 {
					var inv invoiceDTO
					r.into(t, &inv)
					ids[inv.ID] = true
				} else if r.status != 409 || r.Error.Code != "IDEMPOTENCY_IN_PROGRESS" {
					t.Errorf("double submit: %d %s", r.status, r.Error.Code)
				}
			}()
		}
		wg.Wait()
		var count int
		if err := pool(t, env.ownerURL, 1).QueryRow(testCtx(t), `SELECT count(*) FROM invoices WHERE tenant_id = $1 AND notes = 'double tap'`,
			w.owner.Tenant.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 1 || len(ids) > 1 {
			t.Fatalf("%d sales stored, %d ids returned", count, len(ids))
		}
	})

	t.Run("parallel on-account sales respect the credit limit", func(t *testing.T) {
		var c customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Canteen", "credit_limit": "1000"}, w.tok).must(t, 201).into(t, &c)
		body := merge(w.cart(w.b2, line(w.tea, "2"), line(w.biscuit, "3")), "customer_id", c.ID, "payments", []any{})
		var (
			wg       sync.WaitGroup
			mu       sync.Mutex
			ok, over int
		)
		for i := 0; i < 10; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				r := a.do(t, "POST", "/pos/checkout", body, w.tok.with(uuid.NewString()))
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.status == 201:
					ok++
				case r.status == 409 && r.Error.Code == "CREDIT_LIMIT_EXCEEDED":
					over++
				default:
					t.Errorf("credit race: %d %s", r.status, r.Error.Code)
				}
			}()
		}
		wg.Wait()
		if ok != 3 || over != 7 { // 3 × 268 = 804 ≤ 1000 < 4 × 268
			t.Fatalf("ok %d, over %d", ok, over)
		}
		checkReceivables(t, w.owner.Tenant.ID.String())
	})
}
