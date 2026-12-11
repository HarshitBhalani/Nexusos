//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"github.com/shopspring/decimal"
)

type quotationDTO struct {
	ID                   string  `json:"id"`
	Number               *string `json:"number"`
	DraftRef             string  `json:"draft_ref"`
	Status               string  `json:"status"`
	Expired              bool    `json:"expired"`
	CustomerName         string  `json:"customer_name"`
	QuotationDate        string  `json:"quotation_date"`
	ValidUntil           string  `json:"valid_until"`
	GrandTotal           string  `json:"grand_total"`
	DiscountTotal        string  `json:"discount_total"`
	DecisionNote         string  `json:"decision_note"`
	ConvertedOrderID     *string `json:"converted_order_id"`
	ConvertedOrderNumber *string `json:"converted_order_number"`
	Version              int     `json:"version"`
	ShipTo               *struct {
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
	} `json:"lines"`
	History []struct {
		From   *string `json:"from_status"`
		To     string  `json:"to_status"`
		Reason string  `json:"reason"`
	} `json:"history"`
}

func TestQuotations(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Quote Traders")
	tok := w.tok

	var hotel customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Hotel Horizon", "type": "business", "credit_limit": "50000",
		"addresses": []map[string]any{{"line1": "42 Marine Drive", "city": "Mumbai", "state_code": "27"}}}, tok).
		must(t, 201).into(t, &hotel)
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	dc := orderTypeByKey(t, a, tok, "dc")
	pickup := orderTypeByKey(t, a, tok, "pickup")

	var draft quotationDTO
	t.Run("quote, draft create, edit, permissions, delete", func(t *testing.T) {
		var q struct {
			GrandTotal string `json:"grand_total"`
		}
		body := map[string]any{
			"branch_id":          w.b1,
			"customer_id":        hotel.ID,
			"ship_to_address_id": hotel.Addresses[0].ID,
			"lines":              []any{oline(w.tea, "10"), oline(w.biscuit, "20")},
		}
		a.do(t, "POST", "/quotations/quote", body, sales).must(t, 200).into(t, &q)
		if q.GrandTotal != "1390.00" {
			t.Fatalf("quote %s", q.GrandTotal)
		}
		// Past valid_until is refused.
		a.do(t, "POST", "/quotations", merge(body, "valid_until", "2020-01-01"), tok).code(t, 422, "VALIDATION_FAILED")

		a.do(t, "POST", "/quotations", body, sales).must(t, 201).into(t, &draft)
		if draft.Status != "draft" || draft.Number != nil || draft.GrandTotal != "1390.00" ||
			draft.CustomerName != "Hotel Horizon" || draft.ShipTo == nil || draft.ShipTo.Line1 != "42 Marine Drive" ||
			len(draft.Lines) != 2 || len(draft.History) != 1 || draft.Expired {
			t.Fatalf("draft %+v", draft)
		}

		// Salesperson may discount, not override prices.
		a.do(t, "PATCH", "/quotations/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.tea, "10", "id", draft.Lines[0].ID, "unit_price", "100")}}, sales).code(t, 403, "FORBIDDEN")
		a.do(t, "PATCH", "/quotations/"+draft.ID, map[string]any{"version": draft.Version + 1, "notes": "x"}, tok).
			code(t, 409, "VERSION_CONFLICT")
		a.do(t, "PATCH", "/quotations/"+draft.ID, map[string]any{"version": draft.Version, "lines": []any{
			oline(w.tea, "10", "id", draft.Lines[0].ID, "discount_percent", "10"),
			oline(w.biscuit, "20", "id", draft.Lines[1].ID)}}, sales).must(t, 200).into(t, &draft)
		if draft.GrandTotal != "1272.00" {
			t.Fatalf("discounted %+v", draft)
		}

		// Drafts can be hard-deleted (A19).
		var scrap quotationDTO
		a.do(t, "POST", "/quotations", map[string]any{"branch_id": w.b1, "customer_name": "Walk Prospect",
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &scrap)
		a.do(t, "DELETE", "/quotations/"+scrap.ID, nil, tok).must(t, 204)
		a.do(t, "GET", "/quotations/"+scrap.ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	var sent quotationDTO
	t.Run("send, reject, and immutable after send", func(t *testing.T) {
		a.do(t, "POST", "/quotations/"+draft.ID+"/send", map[string]any{"version": draft.Version, "expected_total": "1.00"}, sales).
			code(t, 409, "PRICE_CHANGED")
		a.do(t, "POST", "/quotations/"+draft.ID+"/send", map[string]any{"version": draft.Version,
			"expected_total": draft.GrandTotal}, sales).must(t, 200).into(t, &sent)
		if sent.Status != "sent" || sent.Number == nil || !strings.HasPrefix(*sent.Number, "QT") || len(sent.History) != 2 {
			t.Fatalf("sent %+v", sent)
		}
		a.do(t, "PATCH", "/quotations/"+sent.ID, map[string]any{"version": sent.Version, "notes": "edit"}, tok).
			code(t, 409, "INVALID_TRANSITION")
		a.do(t, "DELETE", "/quotations/"+sent.ID, nil, tok).code(t, 409, "INVALID_TRANSITION")

		// Salesperson cannot approve or reject.
		a.do(t, "POST", "/quotations/"+sent.ID+"/approve", map[string]any{"version": sent.Version}, sales).
			code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/quotations/"+sent.ID+"/reject", map[string]any{"version": sent.Version, "reason": "no"}, sales).
			code(t, 403, "FORBIDDEN")

		// Reject requires reason and blocks conversion.
		var toReject quotationDTO
		a.do(t, "POST", "/quotations", map[string]any{"branch_id": w.b1, "customer_id": hotel.ID,
			"lines": []any{oline(w.tea, "2")}}, tok).must(t, 201).into(t, &toReject)
		a.do(t, "POST", "/quotations/"+toReject.ID+"/send", map[string]any{"version": toReject.Version}, tok).
			must(t, 200).into(t, &toReject)
		a.do(t, "POST", "/quotations/"+toReject.ID+"/reject", map[string]any{"version": toReject.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/quotations/"+toReject.ID+"/reject", map[string]any{"version": toReject.Version,
			"reason": "Too expensive"}, tok).must(t, 200).into(t, &toReject)
		if toReject.Status != "rejected" || toReject.DecisionNote != "Too expensive" {
			t.Fatalf("rejected %+v", toReject)
		}
		a.do(t, "POST", "/quotations/"+toReject.ID+"/convert", map[string]any{"order_type_id": pickup.ID,
			"version": toReject.Version}, tok).code(t, 409, "INVALID_TRANSITION")
	})

	t.Run("approve, convert keeps quoted prices (R4), delete draft order reverts quotation", func(t *testing.T) {
		var approved quotationDTO
		a.do(t, "POST", "/quotations/"+sent.ID+"/approve", map[string]any{"version": sent.Version, "reason": "Signed PO"}, tok).
			must(t, 200).into(t, &approved)
		if approved.Status != "approved" || approved.DecisionNote != "Signed PO" {
			t.Fatalf("approved %+v", approved)
		}
		quotedTeaPrice := approved.Lines[0].UnitPrice

		// Raise the customer's bulk price after approval: a converted order must still keep the quoted price (R4).
		a.do(t, "POST", "/customers/"+hotel.ID+"/prices", map[string]any{
			"variant_id": w.tea, "price": "200.00", "effective_from": "2020-01-01",
		}, tok).must(t, 201)

		var order orderDTO
		a.do(t, "POST", "/quotations/"+approved.ID+"/convert", map[string]any{
			"order_type_id": dc.ID, "version": approved.Version,
		}, sales).must(t, 201).into(t, &order)
		if order.Status != "draft" || order.GrandTotal != approved.GrandTotal ||
			order.Lines[0].UnitPrice != quotedTeaPrice || order.ShipTo == nil || order.ShipTo.Line1 != "42 Marine Drive" {
			t.Fatalf("converted order %+v (approved=%+v)", order, approved)
		}
		var detail struct {
			QuotationID     *string `json:"quotation_id"`
			QuotationNumber *string `json:"quotation_number"`
		}
		a.do(t, "GET", "/orders/"+order.ID, nil, tok).must(t, 200).into(t, &detail)
		if detail.QuotationID == nil || *detail.QuotationID != approved.ID ||
			detail.QuotationNumber == nil || *detail.QuotationNumber != *approved.Number {
			t.Fatalf("order quotation link %+v", detail)
		}

		// Quotation is marked converted and cannot be converted again.
		var convQ quotationDTO
		a.do(t, "GET", "/quotations/"+approved.ID, nil, tok).must(t, 200).into(t, &convQ)
		if convQ.Status != "converted" || convQ.ConvertedOrderID == nil || *convQ.ConvertedOrderID != order.ID {
			t.Fatalf("converted quotation %+v", convQ)
		}
		a.do(t, "POST", "/quotations/"+approved.ID+"/convert", map[string]any{
			"order_type_id": dc.ID, "version": convQ.Version,
		}, tok).code(t, 409, "INVALID_TRANSITION")

		// Deleting the converted draft order puts the quotation back to approved.
		a.do(t, "DELETE", "/orders/"+order.ID, nil, tok).must(t, 204)
		a.do(t, "GET", "/quotations/"+approved.ID, nil, tok).must(t, 200).into(t, &convQ)
		if convQ.Status != "approved" || convQ.ConvertedOrderID != nil {
			t.Fatalf("reverted quotation %+v", convQ)
		}

		// Re-convert and confirm: confirmed order still keeps the quoted price (R4).
		a.do(t, "POST", "/quotations/"+approved.ID+"/convert", map[string]any{
			"order_type_id": dc.ID, "version": convQ.Version,
		}, tok).must(t, 201).into(t, &order)
		var confirmed orderDTO
		a.do(t, "POST", "/orders/"+order.ID+"/confirm", map[string]any{
			"version": order.Version, "expected_total": approved.GrandTotal,
		}, tok).must(t, 200).into(t, &confirmed)
		if confirmed.Lines[0].UnitPrice != quotedTeaPrice || !decimal.RequireFromString(confirmed.GrandTotal).Equal(decimal.RequireFromString(approved.GrandTotal)) {
			t.Fatalf("confirmed order lost quoted price: %+v vs %+v", confirmed, approved)
		}
	})

	t.Run("list filters, branch scope and tenant isolation", func(t *testing.T) {
		var list []quotationDTO
		a.do(t, "GET", "/quotations?status=converted", nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 || list[0].ID != sent.ID {
			t.Fatalf("converted list %+v", list)
		}
		a.do(t, "GET", "/quotations?q="+*sent.Number, nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 {
			t.Fatalf("search by number %d", len(list))
		}
		a.do(t, "GET", "/quotations?created_by=me", nil, sales).must(t, 200).into(t, &list)
		if len(list) != 1 {
			t.Fatalf("created_by=me %d", len(list))
		}
		a.do(t, "GET", "/quotations?status=bogus", nil, tok).code(t, 422, "VALIDATION_FAILED")

		// Branch 2 isolation for branch-1 salesperson.
		var b2 quotationDTO
		a.do(t, "POST", "/quotations", map[string]any{"branch_id": w.b2, "customer_name": "B2 Quote",
			"lines": []any{oline(w.tea, "1")}}, tok).must(t, 201).into(t, &b2)
		a.do(t, "GET", "/quotations/"+b2.ID, nil, sales).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/quotations", map[string]any{"branch_id": w.b2, "customer_name": "B2 Quote",
			"lines": []any{oline(w.tea, "1")}}, sales).code(t, 403, "BRANCH_ACCESS_DENIED")

		other := newShopWorld(t, a, "Other Quote Co")
		a.do(t, "GET", "/quotations/"+b2.ID, nil, other.tok).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "GET", "/quotations", nil, other.tok).must(t, 200).into(t, &list)
		if len(list) != 0 {
			t.Fatalf("other tenant sees %d quotations", len(list))
		}
	})
}

func TestQuotationExpiry(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Quote Expiry Co")
	tenantID := w.owner.Tenant.ID.String()
	pickup := orderTypeByKey(t, a, w.tok, "pickup")

	makeQuote := func(send, approve bool) quotationDTO {
		var q quotationDTO
		a.do(t, "POST", "/quotations", map[string]any{"branch_id": w.b1, "customer_name": "Buyer",
			"valid_until": time.Now().AddDate(0, 0, 7).Format("2006-01-02"),
			"lines":       []any{oline(w.tea, "2")}}, w.tok).must(t, 201).into(t, &q)
		if send {
			a.do(t, "POST", "/quotations/"+q.ID+"/send", map[string]any{"version": q.Version}, w.tok).must(t, 200).into(t, &q)
		}
		if approve {
			a.do(t, "POST", "/quotations/"+q.ID+"/approve", map[string]any{"version": q.Version}, w.tok).must(t, 200).into(t, &q)
		}
		return q
	}

	draft := makeQuote(false, false)
	live := makeQuote(true, true)
	lapsedSent := makeQuote(true, false)
	lapsedApproved := makeQuote(true, true)

	owner := pool(t, env.ownerURL, 1)
	if _, err := owner.Exec(testCtx(t), `UPDATE quotations SET quotation_date = quotation_date - 2, valid_until = quotation_date - 1,
		expires_at = now() - interval '1 minute' WHERE id = ANY($1)`, []string{lapsedSent.ID, lapsedApproved.ID}); err != nil {
		t.Fatal(err)
	}

	// Real-time validity guard blocks approving/converting before the job runs.
	a.do(t, "POST", "/quotations/"+lapsedSent.ID+"/approve", map[string]any{"version": lapsedSent.Version}, w.tok).
		code(t, 409, "QUOTATION_EXPIRED")
	a.do(t, "POST", "/quotations/"+lapsedApproved.ID+"/convert", map[string]any{"order_type_id": pickup.ID,
		"version": lapsedApproved.Version}, w.tok).code(t, 409, "QUOTATION_EXPIRED")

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
		if err := tx.QueryRow(testCtx(t), `SELECT expire_quotations(1000)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if err := tx.Commit(testCtx(t)); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := run(); n != 2 {
		t.Fatalf("expired %d, want 2", n)
	}
	if n := run(); n != 0 {
		t.Fatalf("second run expired %d", n)
	}

	var got quotationDTO
	a.do(t, "GET", "/quotations/"+lapsedApproved.ID, nil, w.tok).must(t, 200).into(t, &got)
	if got.Status != "expired" || !got.Expired {
		t.Fatalf("lapsed approved %+v", got)
	}
	a.do(t, "GET", "/quotations/"+draft.ID, nil, w.tok).must(t, 200).into(t, &got)
	if got.Status != "draft" {
		t.Fatalf("draft should not expire: %+v", got)
	}
	a.do(t, "GET", "/quotations/"+live.ID, nil, w.tok).must(t, 200).into(t, &got)
	if got.Status != "approved" || got.Expired {
		t.Fatalf("live approved changed: %+v", got)
	}

	var audits int
	if err := owner.QueryRow(testCtx(t), `SELECT count(*) FROM audit_logs WHERE tenant_id = $1
		AND action = 'quotation.expired' AND actor_type = 'system'`, tenantID).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 2 {
		t.Fatalf("audit rows %d, want 2", audits)
	}
}
