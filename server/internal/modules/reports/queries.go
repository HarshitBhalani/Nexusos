package reports

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

func execReport(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	switch def.Key {
	case "sales_register":
		return runSalesRegister(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "sales_by_product":
		return runSalesByProduct(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "gst_sales_summary":
		return runGSTSalesSummary(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "gst_hsn_summary":
		return runGSTHSNSummary(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "collections_register":
		return runCollectionsRegister(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "customer_outstanding":
		return runCustomerOutstanding(ctx, tx, def, f, sortRaw, limit, offset)
	case "stock_valuation":
		return runStockValuation(ctx, tx, def, f, sortRaw, limit, offset, sc)
	case "order_fulfilment":
		return runOrderFulfilment(ctx, tx, def, f, sortRaw, limit, offset, sc)
	default:
		return ReportResult{Report: def, Rows: []map[string]any{}, Totals: map[string]any{}}, 0, nil
	}
}

func resolveOrder(def Definition, sortRaw string, colMap map[string]string, tieBreaker string) string {
	s := strings.TrimSpace(sortRaw)
	if s == "" {
		s = def.DefaultSort
	}
	dir := "ASC"
	key := s
	if strings.HasPrefix(s, "-") {
		dir = "DESC"
		key = s[1:]
	}
	if !slices.Contains(def.Sorts, key) {
		key = strings.TrimPrefix(def.DefaultSort, "-")
		if strings.HasPrefix(def.DefaultSort, "-") {
			dir = "DESC"
		} else {
			dir = "ASC"
		}
	}
	sqlCol, ok := colMap[key]
	if !ok {
		return tieBreaker
	}
	return sqlCol + " " + dir + ", " + tieBreaker
}

func addBranchScope(w *listq.Where, col string, f Filter, sc branchScope) {
	if sc.restrict {
		w.Add(col+" = ANY(?)", sc.ids)
	}
	if f.BranchID != nil {
		w.Add(col+" = ?", *f.BranchID)
	}
}

func runSalesRegister(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("i.status = 'finalised'")
	addBranchScope(&w, "i.branch_id", f, sc)
	if f.CustomerID != nil {
		w.Add("i.customer_id = ?", *f.CustomerID)
	}
	if f.From != nil {
		w.Add("i.invoice_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("i.invoice_date <= ?", *f.To)
	}
	if f.Channel != "" {
		w.Add("i.channel = ?", f.Channel)
	}
	if f.DocKind != "" {
		w.Add("i.doc_kind = ?", f.DocKind)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(COALESCE(i.number, '') ILIKE ? OR i.customer_name ILIKE ?)", like, like)
	}

	var (
		total                                       int
		sub, disc, tax, round, grand, paid, cr, due string
	)
	if err := tx.QueryRow(ctx, `SELECT count(*),
		COALESCE(SUM(i.subtotal), 0)::text, COALESCE(SUM(i.discount_total), 0)::text,
		COALESCE(SUM(i.tax_total), 0)::text, COALESCE(SUM(i.round_off), 0)::text,
		COALESCE(SUM(i.grand_total), 0)::text, COALESCE(SUM(i.amount_paid), 0)::text,
		COALESCE(SUM(i.amount_credited), 0)::text,
		COALESCE(SUM(i.grand_total - i.amount_paid - i.amount_credited), 0)::text
		FROM invoices i `+w.SQL(), w.Args()...).
		Scan(&total, &sub, &disc, &tax, &round, &grand, &paid, &cr, &due); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"invoice_date": "i.invoice_date", "number": "i.number",
		"grand_total": "i.grand_total", "amount_due": "(i.grand_total - i.amount_paid - i.amount_credited)",
	}, "i.id DESC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, `SELECT i.invoice_date, COALESCE(i.number, ''), i.doc_kind, i.channel, b.name,
		i.customer_name, COALESCE(i.customer_gstin, ''), i.subtotal::text, i.discount_total::text,
		i.tax_total::text, i.round_off::text, i.grand_total::text, i.amount_paid::text,
		i.amount_credited::text, (i.grand_total - i.amount_paid - i.amount_credited)::text
		FROM invoices i JOIN branches b ON b.id = i.branch_id `+w.SQL()+` ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var (
			dt                                                                        time.Time
			num, dk, ch, br, cname, cgst, rSub, rDisc, rTax, rRnd, rGr, rPd, rCr, rDu string
		)
		if err := rows.Scan(&dt, &num, &dk, &ch, &br, &cname, &cgst, &rSub, &rDisc, &rTax, &rRnd, &rGr, &rPd, &rCr, &rDu); err != nil {
			return ReportResult{}, 0, err
		}
		out = append(out, map[string]any{
			"invoice_date": dt.Format(dateLayout), "number": num, "doc_kind": dk, "channel": ch,
			"branch_name": br, "customer_name": cname, "customer_gstin": cgst,
			"subtotal": money.FormatDB(rSub), "discount_total": money.FormatDB(rDisc),
			"tax_total": money.FormatDB(rTax), "round_off": money.FormatDB(rRnd),
			"grand_total": money.FormatDB(rGr), "amount_paid": money.FormatDB(rPd),
			"amount_credited": money.FormatDB(rCr), "amount_due": money.FormatDB(rDu),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"invoice_count": total, "subtotal": money.FormatDB(sub), "discount_total": money.FormatDB(disc),
			"tax_total": money.FormatDB(tax), "round_off": money.FormatDB(round), "grand_total": money.FormatDB(grand),
			"amount_paid": money.FormatDB(paid), "amount_credited": money.FormatDB(cr), "amount_due": money.FormatDB(due),
		},
	}, total, rows.Err()
}

func runSalesByProduct(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("i.status = 'finalised'")
	addBranchScope(&w, "i.branch_id", f, sc)
	if f.From != nil {
		w.Add("i.invoice_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("i.invoice_date <= ?", *f.To)
	}
	if f.Channel != "" {
		w.Add("i.channel = ?", f.Channel)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(ii.sku ILIKE ? OR ii.name ILIKE ?)", like, like)
	}

	cte := `WITH grouped AS (
		SELECT ii.sku, MAX(ii.name) AS name, ii.unit_code, COALESCE(MAX(ii.hsn_code), '') AS hsn_code,
		       SUM(ii.qty) AS qty_sold, SUM(ii.returned_qty) AS returned_qty,
		       SUM(ii.qty - ii.returned_qty) AS net_qty,
		       SUM(ii.taxable_value) AS taxable_value, SUM(ii.tax_total) AS tax_total,
		       SUM(ii.line_total) AS line_total
		FROM invoice_items ii
		JOIN invoices i ON i.id = ii.invoice_id ` + w.SQL() + `
		GROUP BY ii.sku, ii.unit_code
	)`

	var total int
	var qty, ret, net, taxVal, taxTot, lineTot string
	if err := tx.QueryRow(ctx, cte+` SELECT count(*),
		COALESCE(SUM(qty_sold), 0)::text, COALESCE(SUM(returned_qty), 0)::text,
		COALESCE(SUM(net_qty), 0)::text, COALESCE(SUM(taxable_value), 0)::text,
		COALESCE(SUM(tax_total), 0)::text, COALESCE(SUM(line_total), 0)::text
		FROM grouped`, w.Args()...).
		Scan(&total, &qty, &ret, &net, &taxVal, &taxTot, &lineTot); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"sku": "sku", "qty_sold": "qty_sold", "taxable_value": "taxable_value", "line_total": "line_total",
	}, "sku ASC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, cte+` SELECT sku, name, unit_code, hsn_code,
		qty_sold::text, returned_qty::text, net_qty::text, taxable_value::text, tax_total::text, line_total::text
		FROM grouped ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var sku, nm, uc, hsn, qs, rq, nq, tv, tt, lt string
		if err := rows.Scan(&sku, &nm, &uc, &hsn, &qs, &rq, &nq, &tv, &tt, &lt); err != nil {
			return ReportResult{}, 0, err
		}
		out = append(out, map[string]any{
			"sku": sku, "name": nm, "unit_code": uc, "hsn_code": hsn,
			"qty_sold": money.FormatDB(qs), "returned_qty": money.FormatDB(rq), "net_qty": money.FormatDB(nq),
			"taxable_value": money.FormatDB(tv), "tax_total": money.FormatDB(tt), "line_total": money.FormatDB(lt),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"sku_count": total, "qty_sold": money.FormatDB(qty), "returned_qty": money.FormatDB(ret),
			"net_qty": money.FormatDB(net), "taxable_value": money.FormatDB(taxVal),
			"tax_total": money.FormatDB(taxTot), "line_total": money.FormatDB(lineTot),
		},
	}, total, rows.Err()
}

func runGSTSalesSummary(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("i.status = 'finalised'")
	addBranchScope(&w, "i.branch_id", f, sc)
	if f.From != nil {
		w.Add("i.invoice_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("i.invoice_date <= ?", *f.To)
	}

	cte := `WITH grouped AS (
		SELECT CASE WHEN COALESCE(i.customer_gstin, '') <> '' THEN 'B2B' ELSE 'B2C' END AS supply_category,
		       i.doc_kind, i.place_of_supply_state AS place_of_supply, ii.tax_rate,
		       count(DISTINCT i.id)::int AS invoice_count,
		       SUM(ii.taxable_value) AS taxable_value, SUM(ii.cgst) AS cgst, SUM(ii.sgst) AS sgst,
		       SUM(ii.igst) AS igst, SUM(ii.cess) AS cess, SUM(ii.tax_total) AS tax_total,
		       SUM(ii.line_total) AS invoice_value
		FROM invoice_items ii
		JOIN invoices i ON i.id = ii.invoice_id ` + w.SQL() + `
		GROUP BY supply_category, i.doc_kind, i.place_of_supply_state, ii.tax_rate
	)`

	var total, invSum int
	var taxVal, cg, sg, ig, ce, taxTot, valTot string
	if err := tx.QueryRow(ctx, cte+` SELECT count(*), COALESCE(SUM(invoice_count), 0)::int,
		COALESCE(SUM(taxable_value), 0)::text, COALESCE(SUM(cgst), 0)::text, COALESCE(SUM(sgst), 0)::text,
		COALESCE(SUM(igst), 0)::text, COALESCE(SUM(cess), 0)::text, COALESCE(SUM(tax_total), 0)::text,
		COALESCE(SUM(invoice_value), 0)::text FROM grouped`, w.Args()...).
		Scan(&total, &invSum, &taxVal, &cg, &sg, &ig, &ce, &taxTot, &valTot); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"tax_rate": "tax_rate", "taxable_value": "taxable_value", "tax_total": "tax_total",
	}, "supply_category ASC, doc_kind ASC, tax_rate ASC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, cte+` SELECT supply_category, doc_kind, place_of_supply, tax_rate::text, invoice_count,
		taxable_value::text, cgst::text, sgst::text, igst::text, cess::text, tax_total::text, invoice_value::text
		FROM grouped ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var cat, dk, pos, rate, rTv, rCg, rSg, rIg, rCe, rTt, rVal string
		var cnt int
		if err := rows.Scan(&cat, &dk, &pos, &rate, &cnt, &rTv, &rCg, &rSg, &rIg, &rCe, &rTt, &rVal); err != nil {
			return ReportResult{}, 0, err
		}
		out = append(out, map[string]any{
			"supply_category": cat, "doc_kind": dk, "place_of_supply": pos, "tax_rate": money.FormatDB(rate),
			"invoice_count": cnt, "taxable_value": money.FormatDB(rTv), "cgst": money.FormatDB(rCg),
			"sgst": money.FormatDB(rSg), "igst": money.FormatDB(rIg), "cess": money.FormatDB(rCe),
			"tax_total": money.FormatDB(rTt), "invoice_value": money.FormatDB(rVal),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"invoice_count": invSum, "taxable_value": money.FormatDB(taxVal), "cgst": money.FormatDB(cg),
			"sgst": money.FormatDB(sg), "igst": money.FormatDB(ig), "cess": money.FormatDB(ce),
			"tax_total": money.FormatDB(taxTot), "invoice_value": money.FormatDB(valTot),
		},
	}, total, rows.Err()
}

func runGSTHSNSummary(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("i.status = 'finalised'")
	addBranchScope(&w, "i.branch_id", f, sc)
	if f.From != nil {
		w.Add("i.invoice_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("i.invoice_date <= ?", *f.To)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("COALESCE(ii.hsn_code, '') ILIKE ?", like)
	}

	cte := `WITH grouped AS (
		SELECT COALESCE(ii.hsn_code, '') AS hsn_code, ii.unit_code, ii.tax_rate,
		       SUM(ii.qty) AS total_qty, SUM(ii.taxable_value) AS taxable_value,
		       SUM(ii.cgst) AS cgst, SUM(ii.sgst) AS sgst, SUM(ii.igst) AS igst, SUM(ii.cess) AS cess,
		       SUM(ii.tax_total) AS tax_total, SUM(ii.line_total) AS line_total
		FROM invoice_items ii
		JOIN invoices i ON i.id = ii.invoice_id ` + w.SQL() + `
		GROUP BY COALESCE(ii.hsn_code, ''), ii.unit_code, ii.tax_rate
	)`

	var total int
	var qty, taxVal, cg, sg, ig, ce, taxTot, lineTot string
	if err := tx.QueryRow(ctx, cte+` SELECT count(*), COALESCE(SUM(total_qty), 0)::text,
		COALESCE(SUM(taxable_value), 0)::text, COALESCE(SUM(cgst), 0)::text, COALESCE(SUM(sgst), 0)::text,
		COALESCE(SUM(igst), 0)::text, COALESCE(SUM(cess), 0)::text, COALESCE(SUM(tax_total), 0)::text,
		COALESCE(SUM(line_total), 0)::text FROM grouped`, w.Args()...).
		Scan(&total, &qty, &taxVal, &cg, &sg, &ig, &ce, &taxTot, &lineTot); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"hsn_code": "hsn_code", "tax_rate": "tax_rate", "total_qty": "total_qty", "taxable_value": "taxable_value",
	}, "hsn_code ASC, tax_rate ASC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, cte+` SELECT hsn_code, unit_code, tax_rate::text, total_qty::text,
		taxable_value::text, cgst::text, sgst::text, igst::text, cess::text, tax_total::text, line_total::text
		FROM grouped ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var hsn, uc, rt, tq, tv, rCg, rSg, rIg, rCe, rTt, rLt string
		if err := rows.Scan(&hsn, &uc, &rt, &tq, &tv, &rCg, &rSg, &rIg, &rCe, &rTt, &rLt); err != nil {
			return ReportResult{}, 0, err
		}
		out = append(out, map[string]any{
			"hsn_code": hsn, "unit_code": uc, "tax_rate": money.FormatDB(rt), "total_qty": money.FormatDB(tq),
			"taxable_value": money.FormatDB(tv), "cgst": money.FormatDB(rCg), "sgst": money.FormatDB(rSg),
			"igst": money.FormatDB(rIg), "cess": money.FormatDB(rCe),
			"tax_total": money.FormatDB(rTt), "line_total": money.FormatDB(rLt),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"hsn_count": total, "total_qty": money.FormatDB(qty), "taxable_value": money.FormatDB(taxVal),
			"cgst": money.FormatDB(cg), "sgst": money.FormatDB(sg), "igst": money.FormatDB(ig), "cess": money.FormatDB(ce),
			"tax_total": money.FormatDB(taxTot), "line_total": money.FormatDB(lineTot),
		},
	}, total, rows.Err()
}

func runCollectionsRegister(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("p.status <> 'cancelled'")
	addBranchScope(&w, "p.branch_id", f, sc)
	if f.CustomerID != nil {
		w.Add("p.customer_id = ?", *f.CustomerID)
	}
	if f.PaymentModeID != nil {
		w.Add("p.payment_mode_id = ?", *f.PaymentModeID)
	}
	if f.From != nil {
		w.Add("p.received_on >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("p.received_on <= ?", *f.To)
	}
	if f.Status != "" {
		w.Add("p.status = ?", f.Status)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(COALESCE(p.number, '') ILIKE ? OR p.reference ILIKE ? OR COALESCE(c.name, '') ILIKE ?)", like, like, like)
	}

	var total int
	var amt, alloc, unalloc string
	if err := tx.QueryRow(ctx, `SELECT count(*),
		COALESCE(SUM(p.amount), 0)::text,
		COALESCE(SUM(p.amount - p.unallocated_amount), 0)::text,
		COALESCE(SUM(p.unallocated_amount), 0)::text
		FROM payments p LEFT JOIN customers c ON c.id = p.customer_id `+w.SQL(), w.Args()...).
		Scan(&total, &amt, &alloc, &unalloc); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"received_on": "p.received_on", "number": "p.number",
		"amount": "p.amount", "unallocated_amount": "p.unallocated_amount",
	}, "p.id DESC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, `SELECT p.received_on, COALESCE(p.number, ''), p.source, p.status,
		b.name, COALESCE(c.name, 'Walk-in'), m.name, p.reference,
		p.amount::text, (p.amount - p.unallocated_amount)::text, p.unallocated_amount::text
		FROM payments p
		JOIN branches b ON b.id = p.branch_id
		JOIN payment_modes m ON m.id = p.payment_mode_id
		LEFT JOIN customers c ON c.id = p.customer_id `+w.SQL()+` ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var dt time.Time
		var num, src, st, br, cn, md, ref, a, al, un string
		if err := rows.Scan(&dt, &num, &src, &st, &br, &cn, &md, &ref, &a, &al, &un); err != nil {
			return ReportResult{}, 0, err
		}
		out = append(out, map[string]any{
			"received_on": dt.Format(dateLayout), "number": num, "source": src, "status": st,
			"branch_name": br, "customer_name": cn, "payment_mode": md, "reference": ref,
			"amount": money.FormatDB(a), "allocated_amount": money.FormatDB(al), "unallocated_amount": money.FormatDB(un),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"payment_count": total, "amount": money.FormatDB(amt),
			"allocated_amount": money.FormatDB(alloc), "unallocated_amount": money.FormatDB(unalloc),
		},
	}, total, rows.Err()
}

func runCustomerOutstanding(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int) (ReportResult, int, error) {
	var w listq.Where
	w.Add("(c.opening_balance + COALESCE(cb.balance, 0) <> 0 OR COALESCE(inv.open_cnt, 0) > 0 OR COALESCE(un.amt, 0) > 0)")
	if f.GroupID != nil {
		w.Add("c.group_id = ?", *f.GroupID)
	}
	if f.OverdueOnly {
		w.Add("COALESCE(inv.overdue_amt, 0) > 0")
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("c.name ILIKE ?", like)
	}

	const fromSQL = `FROM customers c
		LEFT JOIN customer_groups g ON g.id = c.group_id
		LEFT JOIN customer_balances cb ON cb.customer_id = c.id
		LEFT JOIN (
			SELECT i.customer_id, count(*)::int AS open_cnt,
			       COALESCE(SUM(i.grand_total - i.amount_paid - i.amount_credited) FILTER (
			         WHERE i.due_date < (now() AT TIME ZONE b.timezone)::date), 0) AS overdue_amt
			FROM invoices i JOIN branches b ON b.id = i.branch_id
			WHERE i.status = 'finalised' AND i.payment_status <> 'paid' AND i.customer_id IS NOT NULL
			GROUP BY i.customer_id
		) inv ON inv.customer_id = c.id
		LEFT JOIN (
			SELECT customer_id, COALESCE(SUM(unallocated_amount), 0) AS amt
			FROM payments WHERE status <> 'cancelled' AND unallocated_amount > 0 AND customer_id IS NOT NULL
			GROUP BY customer_id
		) un ON un.customer_id = c.id `

	var total, openInv int
	var overdue, unalloc, outst string
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(SUM(COALESCE(inv.open_cnt, 0)), 0)::int,
		COALESCE(SUM(COALESCE(inv.overdue_amt, 0)), 0)::text,
		COALESCE(SUM(COALESCE(un.amt, 0)), 0)::text,
		COALESCE(SUM(c.opening_balance + COALESCE(cb.balance, 0)), 0)::text `+fromSQL+w.SQL(), w.Args()...).
		Scan(&total, &openInv, &overdue, &unalloc, &outst); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"customer_name":  "c.name",
		"outstanding":    "(c.opening_balance + COALESCE(cb.balance, 0))",
		"overdue_amount": "COALESCE(inv.overdue_amt, 0)",
	}, "c.id ASC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, `SELECT c.name, COALESCE(g.name, ''), COALESCE(c.credit_limit::text, ''),
		c.opening_balance::text, COALESCE(inv.open_cnt, 0)::int,
		COALESCE(inv.overdue_amt, 0)::text, COALESCE(un.amt, 0)::text,
		(c.opening_balance + COALESCE(cb.balance, 0))::text `+fromSQL+w.SQL()+` ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var nm, gnm, clim, op, ov, un, ob string
		var cnt int
		if err := rows.Scan(&nm, &gnm, &clim, &op, &cnt, &ov, &un, &ob); err != nil {
			return ReportResult{}, 0, err
		}
		climFmt := ""
		if clim != "" {
			climFmt = money.FormatDB(clim)
		}
		out = append(out, map[string]any{
			"customer_name": nm, "group_name": gnm, "credit_limit": climFmt,
			"opening_balance": money.FormatDB(op), "open_invoice_count": cnt,
			"overdue_amount": money.FormatDB(ov), "unallocated_payments": money.FormatDB(un),
			"outstanding": money.FormatDB(ob),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"customer_count": total, "open_invoice_count": openInv,
			"overdue_amount": money.FormatDB(overdue), "unallocated_payments": money.FormatDB(unalloc),
			"outstanding": money.FormatDB(outst),
		},
	}, total, rows.Err()
}

func runStockValuation(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	w.Add("pv.archived_at IS NULL AND pr.archived_at IS NULL")
	addBranchScope(&w, "sb.branch_id", f, sc)
	if f.LowStockOnly {
		w.Add("sb.reorder_level IS NOT NULL AND (sb.on_hand - sb.reserved) <= sb.reorder_level")
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(pv.sku ILIKE ? OR pr.name ILIKE ?)", like, like)
	}

	const fromSQL = `FROM stock_balances sb
		JOIN branches b ON b.id = sb.branch_id
		JOIN product_variants pv ON pv.id = sb.variant_id
		JOIN products pr ON pr.id = pv.product_id
		JOIN units u ON u.id = pr.unit_id `

	var total int
	var onHand, reserved, avail, stockVal, costVal string
	if err := tx.QueryRow(ctx, `SELECT count(*),
		COALESCE(SUM(sb.on_hand), 0)::text, COALESCE(SUM(sb.reserved), 0)::text,
		COALESCE(SUM(sb.on_hand - sb.reserved), 0)::text,
		COALESCE(SUM(sb.on_hand * pv.standard_price), 0)::text,
		COALESCE(SUM(sb.on_hand * COALESCE(pv.cost_price, 0)), 0)::text `+fromSQL+w.SQL(), w.Args()...).
		Scan(&total, &onHand, &reserved, &avail, &stockVal, &costVal); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"sku": "pv.sku", "on_hand": "sb.on_hand",
		"available": "(sb.on_hand - sb.reserved)", "stock_value": "(sb.on_hand * pv.standard_price)",
	}, "b.name ASC, pv.sku ASC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, `SELECT b.name, pv.sku, pr.name, u.code,
		sb.on_hand::text, sb.reserved::text, (sb.on_hand - sb.reserved)::text,
		COALESCE(sb.reorder_level::text, ''), pv.standard_price::text,
		(sb.on_hand * pv.standard_price)::text,
		COALESCE(pv.cost_price, 0)::text, (sb.on_hand * COALESCE(pv.cost_price, 0))::text `+fromSQL+w.SQL()+` ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var br, sku, pnm, uc, oh, res, av, reo, sp, sv, cp, cv string
		if err := rows.Scan(&br, &sku, &pnm, &uc, &oh, &res, &av, &reo, &sp, &sv, &cp, &cv); err != nil {
			return ReportResult{}, 0, err
		}
		reoFmt := ""
		if reo != "" {
			reoFmt = money.FormatDB(reo)
		}
		row := map[string]any{
			"branch_name": br, "sku": sku, "product_name": pnm, "unit_code": uc,
			"on_hand": money.FormatDB(oh), "reserved": money.FormatDB(res), "available": money.FormatDB(av),
			"reorder_level": reoFmt, "selling_price": money.FormatDB(sp), "stock_value": money.FormatDB(sv),
		}
		if sc.seeCost {
			row["cost_price"] = money.FormatDB(cp)
			row["cost_value"] = money.FormatDB(cv)
		}
		out = append(out, row)
	}
	totals := map[string]any{
		"sku_count": total, "on_hand": money.FormatDB(onHand), "reserved": money.FormatDB(reserved),
		"available": money.FormatDB(avail), "stock_value": money.FormatDB(stockVal),
	}
	if sc.seeCost {
		totals["cost_value"] = money.FormatDB(costVal)
	}
	return ReportResult{Report: def, Rows: out, Totals: totals}, total, rows.Err()
}

func runOrderFulfilment(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	addBranchScope(&w, "o.branch_id", f, sc)
	if f.CustomerID != nil {
		w.Add("o.customer_id = ?", *f.CustomerID)
	}
	if f.From != nil {
		w.Add("o.order_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("o.order_date <= ?", *f.To)
	}
	if f.Status != "" {
		w.Add("o.status = ?", f.Status)
	}
	if f.SupplyStatus != "" {
		w.Add("o.supply_status = ?", f.SupplyStatus)
	}
	if f.LateOnly {
		w.Add("COALESCE(o.status IN ('confirmed', 'in_progress', 'ready') AND o.required_by_at < now(), false)")
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(COALESCE(o.number, '') ILIKE ? OR o.customer_name ILIKE ?)", like, like)
	}

	var total, lateCnt int
	var grand string
	if err := tx.QueryRow(ctx, `SELECT count(*),
		COALESCE(count(*) FILTER (WHERE o.status IN ('confirmed', 'in_progress', 'ready') AND o.required_by_at < now()), 0)::int,
		COALESCE(SUM(o.grand_total), 0)::text
		FROM orders o `+w.SQL(), w.Args()...).
		Scan(&total, &lateCnt, &grand); err != nil {
		return ReportResult{}, 0, err
	}

	orderBy := resolveOrder(def, sortRaw, map[string]string{
		"order_date": "o.order_date", "number": "o.number", "grand_total": "o.grand_total",
	}, "o.id DESC")

	lArg, oArg := w.Arg(limit), w.Arg(offset)
	rows, err := tx.Query(ctx, `SELECT o.order_date, COALESCE(o.number, 'DRAFT'), ot.name, b.name,
		o.customer_name, o.status, o.supply_status, o.invoice_status, o.required_by_at,
		COALESCE(o.status IN ('confirmed', 'in_progress', 'ready') AND o.required_by_at < now(), false),
		o.grand_total::text
		FROM orders o
		JOIN order_types ot ON ot.id = o.order_type_id
		JOIN branches b ON b.id = o.branch_id `+w.SQL()+` ORDER BY `+orderBy+` LIMIT `+lArg+` OFFSET `+oArg, w.Args()...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()

	out := []map[string]any{}
	for rows.Next() {
		var dt time.Time
		var req *time.Time
		var num, ot, br, cn, st, ss, is, gr string
		var late bool
		if err := rows.Scan(&dt, &num, &ot, &br, &cn, &st, &ss, &is, &req, &late, &gr); err != nil {
			return ReportResult{}, 0, err
		}
		reqStr := ""
		if req != nil {
			reqStr = req.Format(dateLayout)
		}
		out = append(out, map[string]any{
			"order_date": dt.Format(dateLayout), "number": num, "order_type": ot,
			"branch_name": br, "customer_name": cn, "status": st,
			"supply_status": ss, "invoice_status": is, "required_by": reqStr,
			"late": fmt.Sprint(late), "grand_total": money.FormatDB(gr),
		})
	}
	return ReportResult{
		Report: def,
		Rows:   out,
		Totals: map[string]any{
			"order_count": total, "late_count": lateCnt, "grand_total": money.FormatDB(grand),
		},
	}, total, rows.Err()
}
