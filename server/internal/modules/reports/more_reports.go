package reports

import (
	"context"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// moreDefinitions are registers and summaries built on runTabular: the
// report's rows come from one CTE named "report_rows" whose columns are
// named after the definition's columns.
var moreDefinitions = []Definition{
	{
		Key:          "sales_by_customer",
		Name:         "Sales by Customer",
		Category:     "sales",
		Description:  "Invoiced value per customer, net of credit notes dated in the period.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-net_sales",
		Sorts:        []string{"customer_name", "invoice_count", "net_sales"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "channel", Label: "Channel", Type: "enum"},
			{Key: "q", Label: "Search customer", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "customer_gstin", Label: "GSTIN", Type: "string"},
			{Key: "invoice_count", Label: "Invoices", Type: "integer", Align: "right"},
			{Key: "credit_note_count", Label: "Credit notes", Type: "integer", Align: "right"},
			{Key: "taxable_value", Label: "Net taxable", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Net tax", Type: "money", Align: "right"},
			{Key: "invoiced", Label: "Invoiced", Type: "money", Align: "right"},
			{Key: "credited", Label: "Credited", Type: "money", Align: "right"},
			{Key: "net_sales", Label: "Net sales", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "sales_by_branch",
		Name:         "Sales by Branch",
		Category:     "sales",
		Description:  "Invoiced value per branch, net of credit notes dated in the period.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-net_sales",
		Sorts:        []string{"branch_name", "net_sales"},
		Filters: []FilterSpec{
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "channel", Label: "Channel", Type: "enum"},
		},
		Columns: []ColumnSpec{
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "invoice_count", Label: "Invoices", Type: "integer", Align: "right"},
			{Key: "credit_note_count", Label: "Credit notes", Type: "integer", Align: "right"},
			{Key: "taxable_value", Label: "Net taxable", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Net tax", Type: "money", Align: "right"},
			{Key: "invoiced", Label: "Invoiced", Type: "money", Align: "right"},
			{Key: "credited", Label: "Credited", Type: "money", Align: "right"},
			{Key: "net_sales", Label: "Net sales", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "credit_note_register",
		Name:         "Credit Note Register",
		Category:     "sales",
		Description:  "Every credit note with its invoice, reason and how the credit was settled.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-credit_date",
		Sorts:        []string{"credit_date", "number", "grand_total"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "customer_id", Label: "Customer", Type: "customer"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "q", Label: "Search number or reason", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "credit_date", Label: "Date", Type: "date"},
			{Key: "number", Label: "Credit note #", Type: "string"},
			{Key: "invoice_number", Label: "Invoice #", Type: "string"},
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "reason", Label: "Reason", Type: "string"},
			{Key: "taxable_value", Label: "Taxable", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Tax", Type: "money", Align: "right"},
			{Key: "grand_total", Label: "Total", Type: "money", Align: "right"},
			{Key: "applied_to_invoice", Label: "Applied", Type: "money", Align: "right"},
			{Key: "refunded", Label: "Refunded", Type: "money", Align: "right"},
			{Key: "kept_on_account", Label: "On account", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "stock_movement_register",
		Name:         "Stock Movement Register",
		Category:     "inventory",
		Description:  "Every stock movement with its type, source and the balance after it.",
		Permission:   permissions.ReportViewInventory,
		BranchScoped: true,
		DefaultSort:  "-occurred_on",
		Sorts:        []string{"occurred_on", "sku", "qty"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "status", Label: "Movement type", Type: "enum"},
			{Key: "q", Label: "Search SKU or name", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "occurred_on", Label: "Date", Type: "date"},
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "sku", Label: "SKU", Type: "string"},
			{Key: "product_name", Label: "Product", Type: "string"},
			{Key: "movement_type", Label: "Type", Type: "string"},
			{Key: "source_type", Label: "Source", Type: "string"},
			{Key: "qty", Label: "Qty", Type: "number", Align: "right"},
			{Key: "balance_after", Label: "Balance after", Type: "number", Align: "right"},
		},
	},
	{
		Key:          "delivery_register",
		Name:         "Delivery Register",
		Category:     "orders",
		Description:  "Delivery stops by run and driver, with outcome and cash on delivery collected.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-run_date",
		Sorts:        []string{"run_date", "driver_name", "cod_collected"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "status", Label: "Stop status", Type: "enum"},
			{Key: "q", Label: "Search driver, run or customer", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "run_date", Label: "Date", Type: "date"},
			{Key: "run_number", Label: "Run #", Type: "string"},
			{Key: "driver_name", Label: "Driver", Type: "string"},
			{Key: "dispatch_number", Label: "Dispatch #", Type: "string"},
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "status", Label: "Status", Type: "string"},
			{Key: "cod_expected", Label: "COD expected", Type: "money", Align: "right"},
			{Key: "cod_collected", Label: "COD collected", Type: "money", Align: "right"},
			{Key: "failure_reason", Label: "Failure reason", Type: "string"},
		},
	},
}

// tabular describes a report computed by runTabular.
type tabular struct {
	cte       string // "WITH ..., report_rows AS (...)"; filters already applied
	args      []any
	countKey  string          // totals key for the row count
	noTotal   map[string]bool // numeric columns that must not be summed
	tieBreak  string          // stable order after the chosen sort
	sortExprs map[string]string
}

// runTabular counts and totals report_rows, then returns one page of it in
// the definition's column order. Money and quantities stay decimal strings.
func runTabular(ctx context.Context, tx pgx.Tx, def Definition, t tabular, sortRaw string, limit, offset int) (ReportResult, int, error) {
	sums := []string{"count(*)::text"}
	var summed []ColumnSpec
	for _, c := range def.Columns {
		if (c.Type == "money" || c.Type == "number" || c.Type == "integer") && !t.noTotal[c.Key] {
			sums = append(sums, "COALESCE(SUM("+c.Key+"), 0)::text")
			summed = append(summed, c)
		}
	}
	vals := make([]string, len(sums))
	dest := make([]any, len(sums))
	for i := range vals {
		dest[i] = &vals[i]
	}
	if err := tx.QueryRow(ctx, t.cte+" SELECT "+strings.Join(sums, ", ")+" FROM report_rows", t.args...).Scan(dest...); err != nil {
		return ReportResult{}, 0, err
	}
	total, _ := strconv.Atoi(vals[0])
	totals := map[string]any{t.countKey: total}
	for i, c := range summed {
		totals[c.Key] = formatCell(c.Type, vals[i+1])
	}

	sortMap := map[string]string{}
	for _, k := range def.Sorts {
		sortMap[k] = k
	}
	for k, v := range t.sortExprs {
		sortMap[k] = v
	}
	orderBy := resolveOrder(def, sortRaw, sortMap, t.tieBreak)
	cols := make([]string, len(def.Columns))
	for i, c := range def.Columns {
		cols[i] = "COALESCE(" + c.Key + "::text, '')"
	}
	args := append(append([]any{}, t.args...), limit, offset)
	n := len(t.args)
	rows, err := tx.Query(ctx, t.cte+" SELECT "+strings.Join(cols, ", ")+" FROM report_rows ORDER BY "+orderBy+
		" LIMIT $"+strconv.Itoa(n+1)+" OFFSET $"+strconv.Itoa(n+2), args...)
	if err != nil {
		return ReportResult{}, 0, err
	}
	defer rows.Close()
	out := []map[string]any{}
	cells := make([]string, len(def.Columns))
	cellDest := make([]any, len(cells))
	for i := range cells {
		cellDest[i] = &cells[i]
	}
	for rows.Next() {
		if err := rows.Scan(cellDest...); err != nil {
			return ReportResult{}, 0, err
		}
		row := make(map[string]any, len(cells))
		for i, c := range def.Columns {
			row[c.Key] = formatCell(c.Type, cells[i])
		}
		out = append(out, row)
	}
	return ReportResult{Report: def, Rows: out, Totals: totals}, total, rows.Err()
}

func formatCell(typ, v string) any {
	switch typ {
	case "money", "number":
		if v == "" {
			return money.FormatDB("0")
		}
		return money.FormatDB(v)
	case "integer":
		n, _ := strconv.Atoi(v)
		return n
	default:
		return v
	}
}

// salesDocsCTE is one row per finalised invoice (positive) and per credit
// note (negative taxable value and tax, on its own date).
const salesDocsCTE = `sales_docs AS (
		SELECT i.branch_id, i.invoice_date AS doc_date, i.channel, i.customer_id,
		       COALESCE(c.name, 'Walk-in') AS customer_name, COALESCE(i.customer_gstin, '') AS customer_gstin,
		       1 AS inv, 0 AS cn, i.subtotal AS taxable_value, i.tax_total, i.grand_total AS invoiced, 0::numeric AS credited
		FROM invoices i LEFT JOIN customers c ON c.id = i.customer_id
		WHERE i.status = 'finalised'
		UNION ALL
		SELECT cn.branch_id, cn.credit_date, i.channel, cn.customer_id,
		       COALESCE(c.name, 'Walk-in'), COALESCE(i.customer_gstin, ''),
		       0, 1, -cn.subtotal, -cn.tax_total, 0, cn.grand_total
		FROM credit_notes cn JOIN invoices i ON i.id = cn.invoice_id
		LEFT JOIN customers c ON c.id = cn.customer_id
	)`

func salesDocsWhere(f Filter, sc branchScope) listq.Where {
	var w listq.Where
	addBranchScope(&w, "d.branch_id", f, sc)
	if f.From != nil {
		w.Add("d.doc_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("d.doc_date <= ?", *f.To)
	}
	if f.Channel != "" {
		w.Add("d.channel = ?", f.Channel)
	}
	return w
}

const salesDocsSums = `SUM(d.inv)::int AS invoice_count, SUM(d.cn)::int AS credit_note_count,
		       SUM(d.taxable_value) AS taxable_value, SUM(d.tax_total) AS tax_total,
		       SUM(d.invoiced) AS invoiced, SUM(d.credited) AS credited,
		       SUM(d.invoiced) - SUM(d.credited) AS net_sales`

func runSalesByCustomer(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	w := salesDocsWhere(f, sc)
	if f.Q != "" {
		w.Add("d.customer_name ILIKE ?", listq.LikePattern(f.Q))
	}
	cte := `WITH ` + salesDocsCTE + `, report_rows AS (
		SELECT MAX(d.customer_name) AS customer_name, MAX(d.customer_gstin) AS customer_gstin, ` + salesDocsSums + `
		FROM sales_docs d ` + w.SQL() + ` GROUP BY d.customer_id)`
	return runTabular(ctx, tx, def, tabular{cte: cte, args: w.Args(), countKey: "customer_count",
		tieBreak: "customer_name ASC"}, sortRaw, limit, offset)
}

func runSalesByBranch(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	w := salesDocsWhere(f, sc)
	cte := `WITH ` + salesDocsCTE + `, report_rows AS (
		SELECT MAX(b.name) AS branch_name, ` + salesDocsSums + `
		FROM sales_docs d JOIN branches b ON b.id = d.branch_id ` + w.SQL() + ` GROUP BY d.branch_id)`
	return runTabular(ctx, tx, def, tabular{cte: cte, args: w.Args(), countKey: "branch_count",
		tieBreak: "branch_name ASC"}, sortRaw, limit, offset)
}

func runCreditNoteRegister(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	addBranchScope(&w, "cn.branch_id", f, sc)
	if f.CustomerID != nil {
		w.Add("cn.customer_id = ?", *f.CustomerID)
	}
	if f.From != nil {
		w.Add("cn.credit_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("cn.credit_date <= ?", *f.To)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(cn.number ILIKE ? OR cn.reason ILIKE ? OR i.number ILIKE ?)", like, like, like)
	}
	cte := `WITH report_rows AS (
		SELECT cn.credit_date, cn.number, COALESCE(i.number, '') AS invoice_number, b.name AS branch_name,
		       COALESCE(c.name, 'Walk-in') AS customer_name, cn.reason, cn.subtotal AS taxable_value,
		       cn.tax_total, cn.grand_total, cn.applied_to_invoice, cn.refunded, cn.kept_on_account
		FROM credit_notes cn
		JOIN invoices i ON i.id = cn.invoice_id
		JOIN branches b ON b.id = cn.branch_id
		LEFT JOIN customers c ON c.id = cn.customer_id ` + w.SQL() + `)`
	return runTabular(ctx, tx, def, tabular{cte: cte, args: w.Args(), countKey: "credit_note_count",
		tieBreak: "number DESC"}, sortRaw, limit, offset)
}

func runStockMovementRegister(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	addBranchScope(&w, "m.branch_id", f, sc)
	day := "(m.occurred_at AT TIME ZONE b.timezone)::date"
	if f.From != nil {
		w.Add(day+" >= ?", *f.From)
	}
	if f.To != nil {
		w.Add(day+" <= ?", *f.To)
	}
	if f.Status != "" {
		w.Add("m.movement_type = ?", f.Status)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(v.sku ILIKE ? OR p.name ILIKE ?)", like, like)
	}
	cte := `WITH report_rows AS (
		SELECT ` + day + ` AS occurred_on, m.occurred_at, m.id AS movement_id, b.name AS branch_name, v.sku,
		       CASE WHEN v.name = '' THEN p.name ELSE p.name || ' — ' || v.name END AS product_name,
		       m.movement_type, m.source_type, m.qty, m.balance_after
		FROM stock_movements m
		JOIN branches b ON b.id = m.branch_id
		JOIN product_variants v ON v.id = m.variant_id
		JOIN products p ON p.id = v.product_id ` + w.SQL() + `)`
	return runTabular(ctx, tx, def, tabular{cte: cte, args: w.Args(), countKey: "movement_count",
		noTotal:   map[string]bool{"balance_after": true},
		sortExprs: map[string]string{"occurred_on": "occurred_at"},
		tieBreak:  "movement_id DESC"}, sortRaw, limit, offset)
}

func runDeliveryRegister(ctx context.Context, tx pgx.Tx, def Definition, f Filter, sortRaw string, limit, offset int, sc branchScope) (ReportResult, int, error) {
	var w listq.Where
	addBranchScope(&w, "r.branch_id", f, sc)
	if f.From != nil {
		w.Add("r.run_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("r.run_date <= ?", *f.To)
	}
	if f.Status != "" {
		w.Add("s.status = ?", f.Status)
	}
	if f.Q != "" {
		like := listq.LikePattern(f.Q)
		w.Add("(dr.name ILIKE ? OR r.number ILIKE ? OR c.name ILIKE ?)", like, like, like)
	}
	cte := `WITH report_rows AS (
		SELECT r.run_date, r.number AS run_number, dr.name AS driver_name, dp.number AS dispatch_number,
		       c.name AS customer_name, s.status, s.cod_expected, s.cod_collected, s.failure_reason,
		       s.sequence, s.id AS stop_id
		FROM delivery_stops s
		JOIN delivery_runs r ON r.id = s.run_id
		JOIN drivers dr ON dr.id = r.driver_id
		JOIN dispatches dp ON dp.id = s.dispatch_id
		JOIN customers c ON c.id = dp.customer_id ` + w.SQL() + `)`
	return runTabular(ctx, tx, def, tabular{cte: cte, args: w.Args(), countKey: "stop_count",
		tieBreak: "run_number DESC, sequence ASC, stop_id ASC"}, sortRaw, limit, offset)
}

func init() {
	allDefinitions = append(allDefinitions, moreDefinitions...)
}
