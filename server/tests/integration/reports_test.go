//go:build integration

package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/hibiken/asynq"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/dataio"
	"github.com/nexusos/nexusos/server/internal/platform/jobs"
)

type reportDefDTO struct {
	Key          string `json:"key"`
	Name         string `json:"name"`
	Category     string `json:"category"`
	BranchScoped bool   `json:"branch_scoped"`
	Columns      []struct {
		Key   string `json:"key"`
		Label string `json:"label"`
		Type  string `json:"type"`
	} `json:"columns"`
}

type reportResultDTO struct {
	Report reportDefDTO     `json:"report"`
	Rows   []map[string]any `json:"rows"`
	Totals map[string]any   `json:"totals"`
}

func TestReportsCatalogueQueriesAndReconciliation(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Analytics")
	tok := w.tok

	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	invMgr := call{token: staffTokenIn(t, a, w.owner, "inventory_manager", w.b1)}
	driver := call{token: staffTokenIn(t, a, w.owner, "delivery", w.b1)}
	b1Mgr := call{token: staffTokenIn(t, a, w.owner, "manager", w.b1)}
	dc := orderTypeByKey(t, a, tok, "dc")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Star Mart", "type": "business", "credit_limit": "500000",
		"gst_registration": "registered", "gstin": validGSTIN(t, "27AABCS1429B1Z"),
		"addresses": []map[string]any{{"line1": "10 Market St", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	// 1. Catalogue filtering by permissions + cost column protection.
	var ownerCats, salesCats, invCats, drvCats []reportDefDTO
	a.do(t, "GET", "/reports", nil, tok).must(t, 200).into(t, &ownerCats)
	a.do(t, "GET", "/reports", nil, sales).must(t, 200).into(t, &salesCats)
	a.do(t, "GET", "/reports", nil, invMgr).must(t, 200).into(t, &invCats)
	a.do(t, "GET", "/reports", nil, driver).must(t, 200).into(t, &drvCats)

	if len(ownerCats) != 13 || len(salesCats) != 7 || len(invCats) != 2 || len(drvCats) != 0 {
		t.Fatalf("unexpected catalogue counts owner=%d sales=%d inv=%d driver=%d",
			len(ownerCats), len(salesCats), len(invCats), len(drvCats))
	}
	hasCol := func(def reportDefDTO, col string) bool {
		for _, c := range def.Columns {
			if c.Key == col {
				return true
			}
		}
		return false
	}
	if !hasCol(ownerCats[6], "cost_value") && !hasCol(invCats[0], "selling_price") {
		t.Fatalf("expected stock_valuation columns")
	}
	for _, c := range ownerCats {
		if c.Key == "stock_valuation" && !hasCol(c, "cost_value") {
			t.Fatalf("owner should see cost_value on stock_valuation")
		}
	}
	if hasCol(invCats[0], "cost_value") {
		t.Fatalf("inventory_manager without products.cost.view must not see cost_value")
	}
	a.do(t, "GET", "/reports/gst_sales_summary", nil, sales).must(t, 403)
	a.do(t, "GET", "/reports/does_not_exist", nil, tok).must(t, 404)

	// 2. Create real bulk order + draft/finalise invoice + receipt + retail checkout in b2.
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, "4")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	var inv invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "4"}},
	}, tok).must(t, 201).into(t, &inv)
	a.do(t, "POST", "/invoices/"+inv.ID+"/finalise", map[string]any{"version": inv.Version}, tok.with("fin-rep-01")).
		must(t, 200).into(t, &inv)

	a.do(t, "POST", "/payments", map[string]any{
		"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "150.00",
		"allocations": []any{map[string]any{"invoice_id": inv.ID, "amount": "100.00"}},
	}, tok.with("pay-rep-01")).must(t, 201)

	// Also test stock_valuation in b2 + branch scope check on b1Mgr.
	a.do(t, "GET", "/reports/stock_valuation?branch_id="+w.b2, nil, b1Mgr).code(t, 403, "BRANCH_ACCESS_DENIED")
	a.do(t, "GET", "/reports/sales_register?from=2026-12-10&to=2026-12-01", nil, tok).must(t, 422)

	t.Run("sales, GST, collections, customer outstanding, stock valuation and orders reconcile cleanly", func(t *testing.T) {
		var sr reportResultDTO
		a.do(t, "GET", "/reports/sales_register?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &sr)
		if len(sr.Rows) != 1 || sr.Totals["grand_total"] != inv.GrandTotal || sr.Totals["amount_paid"] != "100.00" {
			t.Fatalf("sales_register mismatch: rows=%+v totals=%+v (inv=%s)", sr.Rows, sr.Totals, inv.GrandTotal)
		}

		var sp reportResultDTO
		a.do(t, "GET", "/reports/sales_by_product?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &sp)
		if len(sp.Rows) != 1 || sp.Totals["line_total"] != inv.GrandTotal {
			t.Fatalf("sales_by_product mismatch: %+v", sp)
		}

		var gstSum reportResultDTO
		a.do(t, "GET", "/reports/gst_sales_summary?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &gstSum)
		if len(gstSum.Rows) != 1 || gstSum.Rows[0]["supply_category"] != "B2B" || gstSum.Totals["tax_total"] != inv.TaxTotal {
			t.Fatalf("gst_sales_summary mismatch: %+v (expected tax %s)", gstSum, inv.TaxTotal)
		}

		var hsnSum reportResultDTO
		a.do(t, "GET", "/reports/gst_hsn_summary?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &hsnSum)
		if len(hsnSum.Rows) != 1 || hsnSum.Totals["tax_total"] != inv.TaxTotal {
			t.Fatalf("gst_hsn_summary mismatch: %+v", hsnSum)
		}

		var col reportResultDTO
		a.do(t, "GET", "/reports/collections_register?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &col)
		if len(col.Rows) != 1 || col.Totals["amount"] != "150.00" ||
			col.Totals["allocated_amount"] != "100.00" || col.Totals["unallocated_amount"] != "50.00" {
			t.Fatalf("collections_register mismatch: %+v", col)
		}

		var acct accountDTO
		a.do(t, "GET", "/customers/"+cust.ID+"/account", nil, tok).must(t, 200).into(t, &acct)
		var co reportResultDTO
		a.do(t, "GET", "/reports/customer_outstanding", nil, tok).must(t, 200).into(t, &co)
		if len(co.Rows) != 1 || co.Totals["outstanding"] != acct.Outstanding {
			t.Fatalf("customer_outstanding mismatch: %+v (acct=%s)", co, acct.Outstanding)
		}

		var sv reportResultDTO
		a.do(t, "GET", "/reports/stock_valuation", nil, b1Mgr).must(t, 200).into(t, &sv)
		if len(sv.Rows) == 0 {
			t.Fatalf("expected stock_valuation rows for b1")
		}
		if _, hasCost := sv.Rows[0]["cost_value"]; hasCost {
			t.Fatalf("branch manager without products.cost.view must not see cost_value")
		}

		var of reportResultDTO
		a.do(t, "GET", "/reports/order_fulfilment?branch_id="+w.b1, nil, sales).must(t, 200).into(t, &of)
		if len(of.Rows) != 1 || of.Totals["grand_total"] != ord.GrandTotal {
			t.Fatalf("order_fulfilment mismatch: %+v", of)
		}
	})

	t.Run("credit notes net into sales and GST reports in their own period", func(t *testing.T) {
		var cn creditNoteDTO
		a.do(t, "POST", "/invoices/"+inv.ID+"/credit-notes", map[string]any{"reason": "One carton damaged",
			"lines": []any{ret(0, "1", true)}}, tok.with("cn-rep-01")).must(t, 201).into(t, &cn)
		sub := func(x, y string) string {
			return decimal.RequireFromString(x).Sub(decimal.RequireFromString(y)).StringFixed(2)
		}
		netTax, netTaxable := sub(inv.TaxTotal, cn.TaxTotal), sub(inv.Subtotal, cn.Subtotal)

		var gstSum reportResultDTO
		a.do(t, "GET", "/reports/gst_sales_summary?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &gstSum)
		if gstSum.Totals["tax_total"] != netTax || gstSum.Totals["taxable_value"] != netTaxable ||
			fmt.Sprint(gstSum.Totals["credit_note_count"]) != "1" {
			t.Fatalf("gst_sales_summary not net of credit note: %+v (want tax %s taxable %s)", gstSum.Totals, netTax, netTaxable)
		}

		var hsnSum reportResultDTO
		a.do(t, "GET", "/reports/gst_hsn_summary?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &hsnSum)
		if hsnSum.Totals["tax_total"] != netTax || hsnSum.Totals["total_qty"] != "3.00" {
			t.Fatalf("gst_hsn_summary not net of credit note: %+v (want tax %s, qty 3)", hsnSum.Totals, netTax)
		}

		var sp reportResultDTO
		a.do(t, "GET", "/reports/sales_by_product?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &sp)
		if sp.Totals["returned_qty"] != "1.00" || sp.Totals["net_qty"] != "3.00" || sp.Totals["tax_total"] != netTax {
			t.Fatalf("sales_by_product not net of credit note: %+v", sp.Totals)
		}

		netSales := sub(inv.GrandTotal, cn.GrandTotal)
		var byCust reportResultDTO
		a.do(t, "GET", "/reports/sales_by_customer?branch_id="+w.b1, nil, b1Mgr).must(t, 200).into(t, &byCust)
		if len(byCust.Rows) != 1 || byCust.Rows[0]["customer_name"] != "Star Mart" ||
			byCust.Totals["net_sales"] != netSales || byCust.Totals["credited"] != cn.GrandTotal ||
			byCust.Totals["tax_total"] != netTax || fmt.Sprint(byCust.Rows[0]["invoice_count"]) != "1" {
			t.Fatalf("sales_by_customer mismatch: %+v (want net %s)", byCust, netSales)
		}
		var byBranch reportResultDTO
		a.do(t, "GET", "/reports/sales_by_branch", nil, b1Mgr).must(t, 200).into(t, &byBranch)
		if len(byBranch.Rows) != 1 || byBranch.Totals["net_sales"] != netSales || byBranch.Totals["taxable_value"] != netTaxable {
			t.Fatalf("sales_by_branch mismatch: %+v", byBranch)
		}

		var cnr reportResultDTO
		a.do(t, "GET", "/reports/credit_note_register?q=damaged", nil, b1Mgr).must(t, 200).into(t, &cnr)
		if len(cnr.Rows) != 1 || cnr.Rows[0]["invoice_number"] != *inv.Number || cnr.Totals["grand_total"] != cn.GrandTotal {
			t.Fatalf("credit_note_register mismatch: %+v", cnr)
		}

		var moves reportResultDTO
		a.do(t, "GET", "/reports/stock_movement_register?branch_id="+w.b1+"&status=sale_return", nil, invMgr).
			must(t, 200).into(t, &moves)
		if len(moves.Rows) != 1 || moves.Rows[0]["qty"] != "1.00" || moves.Totals["qty"] != "1.00" {
			t.Fatalf("stock_movement_register mismatch: %+v", moves)
		}
		if _, summed := moves.Totals["balance_after"]; summed {
			t.Fatal("balance_after must not be totalled")
		}
		a.do(t, "GET", "/reports/stock_movement_register?branch_id="+w.b2, nil, invMgr).code(t, 403, "BRANCH_ACCESS_DENIED")

		var dr reportResultDTO
		a.do(t, "GET", "/reports/delivery_register", nil, sales).must(t, 200).into(t, &dr)
		if len(dr.Rows) != 0 || fmt.Sprint(dr.Totals["stop_count"]) != "0" {
			t.Fatalf("delivery_register should be empty: %+v", dr)
		}
	})
}

func TestReportExportThroughAsynq(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	redisOpt, err := jobs.RedisOpt(env.redisURL)
	if err != nil {
		t.Fatal(err)
	}
	client := asynq.NewClient(redisOpt)
	t.Cleanup(func() { _ = client.Close() })
	a.data.SetQueue(dataio.QueueFrom(jobs.AsynqEnqueuer{Client: client}))

	srv := asynq.NewServer(redisOpt, asynq.Config{Concurrency: 2, Queues: map[string]int{jobs.QueueBulk: 1},
		LogLevel: asynq.ErrorLevel})
	mux := asynq.NewServeMux()
	a.data.Register(mux, discardLogger())
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)

	w := newShopWorld(t, a, "Export Corp")
	tok := w.tok
	sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}
	dc := orderTypeByKey(t, a, tok, "dc")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Zaveri Corp", "type": "business", "credit_limit": "200000",
		"addresses": []map[string]any{{"line1": "99 Zaveri Bazar", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, "2")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	var inv invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "2"}},
	}, tok).must(t, 201).into(t, &inv)
	a.do(t, "POST", "/invoices/"+inv.ID+"/finalise", map[string]any{"version": inv.Version}, tok.with("fin-exp-01")).
		must(t, 200).into(t, &inv)

	// Salesperson without reports.report.export gets 403.
	a.do(t, "POST", "/reports/sales_register/export", map[string]any{"format": "csv"}, sales).must(t, 403)

	waitExport := func(jobID string) exportJobDTO {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			var ej exportJobDTO
			a.do(t, "GET", "/exports/"+jobID, nil, tok).must(t, 200).into(t, &ej)
			if ej.Status == "completed" || ej.Status == "failed" {
				return ej
			}
			if time.Now().After(deadline) {
				t.Fatalf("export job %s timed out in %s", jobID, ej.Status)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	var csvJob exportJobDTO
	a.do(t, "POST", "/reports/sales_register/export", map[string]any{
		"format": "csv", "params": map[string]string{"branch_id": w.b1},
	}, tok).must(t, 202).into(t, &csvJob)
	csvDone := waitExport(csvJob.ID)
	if csvDone.Status != "completed" || csvDone.RowCount == nil || *csvDone.RowCount != 1 || csvDone.Download == nil {
		t.Fatalf("unexpected CSV export result: %+v", csvDone)
	}
	_, csvBytes := download(t, a, csvDone.Download.URL)
	if !strings.Contains(string(csvBytes), *inv.Number) || !strings.Contains(string(csvBytes), inv.GrandTotal) {
		t.Fatalf("exported CSV missing invoice %s / %s:\n%s", *inv.Number, inv.GrandTotal, string(csvBytes))
	}

	var xlsxJob exportJobDTO
	a.do(t, "POST", "/reports/gst_sales_summary/export", map[string]any{
		"format": "xlsx", "params": map[string]string{"branch_id": w.b1},
	}, tok).must(t, 202).into(t, &xlsxJob)
	xlsxDone := waitExport(xlsxJob.ID)
	if xlsxDone.Status != "completed" || xlsxDone.Download == nil {
		t.Fatalf("unexpected XLSX export result: %+v", xlsxDone)
	}
	_, xlsxBytes := download(t, a, xlsxDone.Download.URL)
	if len(xlsxBytes) < 4 || string(xlsxBytes[:2]) != "PK" {
		t.Fatalf("expected valid XLSX ZIP payload")
	}
}
