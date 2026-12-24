//go:build integration

package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/hibiken/asynq"

	"github.com/nexusos/nexusos/server/internal/platform/jobs"
)

type periodDTO struct {
	ID         string `json:"id"`
	FYID       string `json:"fy_id"`
	Name       string `json:"name"`
	PeriodNo   int    `json:"period_no"`
	StartDate  string `json:"start_date"`
	EndDate    string `json:"end_date"`
	Status     string `json:"status"`
	LockReason string `json:"lock_reason"`
	Version    int    `json:"version"`
}

type fyClosingDTO struct {
	ID                string `json:"id"`
	FYID              string `json:"fy_id"`
	Status            string `json:"status"`
	CarryForwardCount int    `json:"carry_forward_count"`
	TotalReceivables  string `json:"total_receivables"`
}

type fyDTO struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	StartDate     string        `json:"start_date"`
	EndDate       string        `json:"end_date"`
	Status        string        `json:"status"`
	OpenPeriods   int           `json:"open_periods"`
	LockedPeriods int           `json:"locked_periods"`
	Version       int           `json:"version"`
	Periods       []periodDTO   `json:"periods"`
	LatestClosing *fyClosingDTO `json:"latest_closing"`
}

func TestFinancePeriodsAndLocks(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Patel Finance")
	tok := w.tok

	cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}
	mgr := call{token: staffTokenIn(t, a, w.owner, "manager", w.b1)}
	acct := call{token: staffTokenIn(t, a, w.owner, "accountant", w.b1)}
	dc := orderTypeByKey(t, a, tok, "dc")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Bhide Distributors", "type": "business", "credit_limit": "200000",
		"addresses": []map[string]any{{"line1": "12 Gokuldham", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	// Open a draft order + draft invoice before locking period, and create a draft adjustment stock doc.
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, "2")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	var draftInv invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "2"}},
	}, tok).must(t, 201).into(t, &draftInv)

	var stockDoc stockDocDTO
	a.do(t, "POST", "/stock-documents", map[string]any{
		"type": "adjustment", "branch_id": w.b1, "reason": "Audit check",
		"lines": []any{line(w.tea, "1", "in")},
	}, tok).must(t, 201).into(t, &stockDoc)

	t.Run("create FY with 12 periods, enforce RBAC, and reject postings inside locked period", func(t *testing.T) {
		// Cashier cannot view or create financial years.
		a.do(t, "GET", "/financial-years", nil, cashier).must(t, 403)
		a.do(t, "POST", "/financial-years", map[string]any{"start_year": 2035}, cashier).must(t, 403)

		// Create future FY 2035-36 cleanly and verify 12 monthly periods.
		var fyFuture fyDTO
		a.do(t, "POST", "/financial-years", map[string]any{"start_year": 2035}, acct).must(t, 201).into(t, &fyFuture)
		if fyFuture.Name != "2035-36" || len(fyFuture.Periods) != 12 {
			t.Fatalf("expected 2035-36 with 12 periods, got %+v", fyFuture)
		}

		// Duplicate name or overlapping dates rejected.
		a.do(t, "POST", "/financial-years", map[string]any{"start_year": 2035}, acct).code(t, 409, "DUPLICATE_NAME")
		a.do(t, "POST", "/financial-years", map[string]any{
			"name": "Overlap Test", "start_date": "2035-06-01", "end_date": "2036-02-01",
		}, acct).code(t, 409, "OVERLAPPING_PERIOD")

		// Rename future FY + version check.
		a.do(t, "PATCH", "/financial-years/"+fyFuture.ID, map[string]any{
			"version": fyFuture.Version, "name": "FY 2035-36 Renamed",
		}, acct).must(t, 200).into(t, &fyFuture)
		a.do(t, "PATCH", "/financial-years/"+fyFuture.ID, map[string]any{
			"version": 999, "name": "Stale",
		}, acct).code(t, 409, "VERSION_CONFLICT")

		// List FYs to locate the active auto-created FY covering today's postings, and generate its 12 periods.
		var fys []fyDTO
		a.do(t, "GET", "/financial-years", nil, acct).must(t, 200).into(t, &fys)
		var curFY fyDTO
		today := time.Now().Format("2006-01-02")
		for _, f := range fys {
			if f.StartDate <= today && f.EndDate >= today {
				curFY = f
				break
			}
		}
		if curFY.ID == "" {
			t.Fatalf("expected current FY covering %s in %+v", today, fys)
		}
		a.do(t, "POST", "/financial-years/"+curFY.ID+"/generate-periods", nil, acct).must(t, 200).into(t, &curFY)
		if len(curFY.Periods) != 12 {
			t.Fatalf("expected 12 periods generated for %s, got %d", curFY.Name, len(curFY.Periods))
		}

		var curPeriod periodDTO
		for _, p := range curFY.Periods {
			if p.StartDate <= today && p.EndDate >= today {
				curPeriod = p
				break
			}
		}
		if curPeriod.ID == "" {
			t.Fatalf("no period covering %s in %+v", today, curFY.Periods)
		}

		// Manager can lock a period, cannot reopen or close FY.
		a.do(t, "POST", "/periods/"+curPeriod.ID+"/lock", map[string]any{
			"version": curPeriod.Version, "reason": "Month-end close",
		}, mgr).must(t, 200).into(t, &curPeriod)
		if curPeriod.Status != "locked" {
			t.Fatalf("expected locked status, got %s", curPeriod.Status)
		}
		a.do(t, "POST", "/periods/"+curPeriod.ID+"/reopen", map[string]any{
			"version": curPeriod.Version, "reason": "Unauthorized reopen",
		}, mgr).must(t, 403)
		a.do(t, "POST", "/financial-years/"+curFY.ID+"/close", map[string]any{
			"version": curFY.Version,
		}, mgr).must(t, 403)

		// While locked, postings into this period are rejected with 409 PERIOD_LOCKED:
		// (a) draft invoice finalise
		a.do(t, "POST", "/invoices/"+draftInv.ID+"/finalise", map[string]any{"version": draftInv.Version},
			tok.with("fin-locked-01")).code(t, 409, "PERIOD_LOCKED")
		// (b) customer receipt
		a.do(t, "POST", "/payments", map[string]any{
			"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "100.00",
		}, tok.with("pay-locked-01")).code(t, 409, "PERIOD_LOCKED")
		// (c) stock adjustment post
		a.do(t, "POST", "/stock-documents/"+stockDoc.ID+"/post", map[string]any{}, tok).code(t, 409, "PERIOD_LOCKED")

		// Accountant reopens the period -> invoice finalise & payment succeed cleanly.
		a.do(t, "POST", "/periods/"+curPeriod.ID+"/reopen", map[string]any{
			"version": curPeriod.Version, "reason": "Adjustments needed",
		}, acct).must(t, 200).into(t, &curPeriod)
		if curPeriod.Status != "open" {
			t.Fatalf("expected open after reopen, got %s", curPeriod.Status)
		}
		a.do(t, "POST", "/invoices/"+draftInv.ID+"/finalise", map[string]any{"version": draftInv.Version},
			tok.with("fin-open-001")).must(t, 200).into(t, &draftInv)
		if draftInv.Status != "finalised" {
			t.Fatalf("expected finalised after reopen, got %s", draftInv.Status)
		}

		// A18: once its period is locked again, the invoice can't be cancelled either.
		a.do(t, "POST", "/periods/"+curPeriod.ID+"/lock", map[string]any{
			"version": curPeriod.Version, "reason": "Re-lock for filing",
		}, mgr).must(t, 200).into(t, &curPeriod)
		a.do(t, "POST", "/invoices/"+draftInv.ID+"/cancel", map[string]any{
			"version": draftInv.Version, "reason": "Wrong customer",
		}, tok).code(t, 409, "PERIOD_LOCKED")
		a.do(t, "POST", "/periods/"+curPeriod.ID+"/reopen", map[string]any{
			"version": curPeriod.Version, "reason": "Filing corrected",
		}, acct).must(t, 200).into(t, &curPeriod)

		// Tenant isolation: another tenant sees 404.
		other := a.signUp(t, uniqueEmail("fin-iso"), "Other Finance")
		a.do(t, "GET", "/financial-years/"+curFY.ID, nil, call{token: other.AccessToken}).must(t, 404)
	})
}

func TestFinanceFYCloseThroughAsynq(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	redisOpt, err := jobs.RedisOpt(env.redisURL)
	if err != nil {
		t.Fatal(err)
	}
	client := asynq.NewClient(redisOpt)
	t.Cleanup(func() { _ = client.Close() })
	a.finance.SetQueue(jobs.AsynqEnqueuer{Client: client})

	srv := asynq.NewServer(redisOpt, asynq.Config{Concurrency: 2, Queues: map[string]int{jobs.QueueBulk: 1},
		LogLevel: asynq.ErrorLevel})
	mux := asynq.NewServeMux()
	a.finance.Register(mux, discardLogger())
	if err := srv.Start(mux); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Shutdown)

	w := newShopWorld(t, a, "Close Co")
	tok := w.tok
	dc := orderTypeByKey(t, a, tok, "dc")

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Gokuldham Buyer", "type": "business", "credit_limit": "200000",
		"addresses": []map[string]any{{"line1": "1 Society", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	// Confirm order -> draft & finalise invoice -> record partial payment.
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b1, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID, "lines": []any{oline(w.tea, "3")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	var inv invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b1,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "3"}},
	}, tok).must(t, 201).into(t, &inv)
	a.do(t, "POST", "/invoices/"+inv.ID+"/finalise", map[string]any{"version": inv.Version}, tok.with("fin-cls-01")).
		must(t, 200).into(t, &inv)

	a.do(t, "POST", "/payments", map[string]any{
		"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "100.00",
		"allocations": []any{map[string]any{"invoice_id": inv.ID, "amount": "100.00"}},
	}, tok.with("pay-cls-01")).must(t, 201)

	var acct accountDTO
	a.do(t, "GET", "/customers/"+cust.ID+"/account", nil, tok).must(t, 200).into(t, &acct)

	// Find current FY.
	var fys []fyDTO
	a.do(t, "GET", "/financial-years", nil, tok).must(t, 200).into(t, &fys)
	if len(fys) == 0 {
		t.Fatal("expected current financial year")
	}
	curFY := fys[0]

	// Live closing report preview works before close.
	var preview struct {
		IsPreview bool `json:"is_preview"`
		Summary   struct {
			InvoiceCount      int    `json:"invoice_count"`
			CarryForwardCount int    `json:"carry_forward_count"`
			TotalReceivables  string `json:"total_receivables"`
		} `json:"summary"`
	}
	a.do(t, "GET", fmt.Sprintf("/financial-years/%s/closing-report", curFY.ID), nil, tok).must(t, 200).into(t, &preview)
	if !preview.IsPreview || preview.Summary.InvoiceCount != 1 || preview.Summary.TotalReceivables != acct.Outstanding {
		t.Fatalf("unexpected closing preview: %+v (expected receivables %s)", preview, acct.Outstanding)
	}

	// Trigger async FY close twice (verifies idempotency + queue execution).
	var cls1, cls2 fyClosingDTO
	a.do(t, "POST", "/financial-years/"+curFY.ID+"/close", map[string]any{"version": curFY.Version}, tok).must(t, 202).into(t, &cls1)
	a.do(t, "POST", "/financial-years/"+curFY.ID+"/close", map[string]any{"version": curFY.Version}, tok).into(t, &cls2)
	if cls1.ID != cls2.ID {
		t.Fatalf("expected idempotent close job id, got %s vs %s", cls1.ID, cls2.ID)
	}

	// Wait for Asynq worker to complete FY closing.
	deadline := time.Now().Add(20 * time.Second)
	for {
		var detail fyDTO
		a.do(t, "GET", "/financial-years/"+curFY.ID, nil, tok).must(t, 200).into(t, &detail)
		if detail.Status == "closed" && detail.LatestClosing != nil && detail.LatestClosing.Status == "completed" {
			curFY = detail
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for FY close; status=%s latest=%+v", detail.Status, detail.LatestClosing)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if curFY.OpenPeriods != 0 || curFY.LockedPeriods != 12 {
		t.Fatalf("expected all 12 periods locked after FY close, got open=%d locked=%d", curFY.OpenPeriods, curFY.LockedPeriods)
	}

	// Final closing report matches persisted snapshot.
	var report struct {
		IsPreview bool `json:"is_preview"`
		Summary   struct {
			InvoiceCount      int    `json:"invoice_count"`
			CarryForwardCount int    `json:"carry_forward_count"`
			TotalReceivables  string `json:"total_receivables"`
		} `json:"summary"`
	}
	a.do(t, "GET", "/financial-years/"+curFY.ID+"/closing-report", nil, tok).must(t, 200).into(t, &report)
	if report.IsPreview || report.Summary.CarryForwardCount != 1 || report.Summary.TotalReceivables != acct.Outstanding {
		t.Fatalf("unexpected closed report: %+v", report)
	}

	// Verify next FY was automatically created.
	a.do(t, "GET", "/financial-years", nil, tok).must(t, 200).into(t, &fys)
	if len(fys) < 2 {
		t.Fatalf("expected next FY auto-created on close, got %+v", fys)
	}

	// Posting payment into closed FY rejected.
	a.do(t, "POST", "/payments", map[string]any{
		"customer_id": cust.ID, "branch_id": w.b1, "payment_mode_id": w.cash, "amount": "50.00",
	}, tok.with("pay-after-cls")).code(t, 409, "FINANCIAL_YEAR_CLOSED")

	// Reopen FY with reason works cleanly.
	a.do(t, "POST", "/financial-years/"+curFY.ID+"/reopen", map[string]any{
		"version": curFY.Version, "reason": "Audit adjustment",
	}, tok).must(t, 200).into(t, &curFY)
	if curFY.Status != "open" {
		t.Fatalf("expected open after FY reopen, got %s", curFY.Status)
	}
}
