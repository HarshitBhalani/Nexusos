package reports

import (
	"slices"

	"github.com/nexusos/nexusos/server/internal/permissions"
)

type ColumnSpec struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"` // string | date | money | number | integer | boolean
	Align string `json:"align,omitempty"`
}

type FilterSpec struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Type  string `json:"type"` // branch | customer | group | payment_mode | date | enum | boolean | search
}

type Definition struct {
	Key          string       `json:"key"`
	Name         string       `json:"name"`
	Category     string       `json:"category"` // sales | gst | receivables | inventory | orders
	Description  string       `json:"description"`
	Permission   string       `json:"permission"`
	BranchScoped bool         `json:"branch_scoped"`
	DefaultSort  string       `json:"default_sort"`
	Sorts        []string     `json:"sorts"`
	Filters      []FilterSpec `json:"filters"`
	Columns      []ColumnSpec `json:"columns"`
}

var allDefinitions = []Definition{
	{
		Key:          "sales_register",
		Name:         "Sales Register",
		Category:     "sales",
		Description:  "Finalised tax invoices and bills of supply with tax, payment and balance due.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-invoice_date",
		Sorts:        []string{"invoice_date", "number", "grand_total", "amount_due"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "customer_id", Label: "Customer", Type: "customer"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "channel", Label: "Channel", Type: "enum"},
			{Key: "doc_kind", Label: "Document kind", Type: "enum"},
			{Key: "q", Label: "Search", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "invoice_date", Label: "Date", Type: "date"},
			{Key: "number", Label: "Invoice #", Type: "string"},
			{Key: "doc_kind", Label: "Kind", Type: "string"},
			{Key: "channel", Label: "Channel", Type: "string"},
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "customer_gstin", Label: "Customer GSTIN", Type: "string"},
			{Key: "subtotal", Label: "Taxable", Type: "money", Align: "right"},
			{Key: "discount_total", Label: "Discount", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Tax", Type: "money", Align: "right"},
			{Key: "round_off", Label: "Round off", Type: "money", Align: "right"},
			{Key: "grand_total", Label: "Total", Type: "money", Align: "right"},
			{Key: "amount_paid", Label: "Paid", Type: "money", Align: "right"},
			{Key: "amount_credited", Label: "Credited", Type: "money", Align: "right"},
			{Key: "amount_due", Label: "Due", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "sales_by_product",
		Name:         "Sales by Product",
		Category:     "sales",
		Description:  "Variant-wise quantity sold, returned, taxable value and gross revenue.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-line_total",
		Sorts:        []string{"sku", "qty_sold", "taxable_value", "line_total"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "channel", Label: "Channel", Type: "enum"},
			{Key: "q", Label: "Search", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "sku", Label: "SKU", Type: "string"},
			{Key: "name", Label: "Item", Type: "string"},
			{Key: "unit_code", Label: "Unit", Type: "string"},
			{Key: "hsn_code", Label: "HSN", Type: "string"},
			{Key: "qty_sold", Label: "Qty sold", Type: "number", Align: "right"},
			{Key: "returned_qty", Label: "Returned", Type: "number", Align: "right"},
			{Key: "net_qty", Label: "Net qty", Type: "number", Align: "right"},
			{Key: "taxable_value", Label: "Taxable", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Tax", Type: "money", Align: "right"},
			{Key: "line_total", Label: "Total", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "gst_sales_summary",
		Name:         "GST Sales Summary (GSTR-1)",
		Category:     "gst",
		Description:  "B2B vs B2C supply breakup grouped by document kind, place of supply and GST slab, net of credit notes issued in the period.",
		Permission:   permissions.ReportViewGST,
		BranchScoped: true,
		DefaultSort:  "-taxable_value",
		Sorts:        []string{"tax_rate", "taxable_value", "tax_total"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
		},
		Columns: []ColumnSpec{
			{Key: "supply_category", Label: "Category", Type: "string"},
			{Key: "doc_kind", Label: "Kind", Type: "string"},
			{Key: "place_of_supply", Label: "Place of supply", Type: "string"},
			{Key: "tax_rate", Label: "GST %", Type: "number", Align: "right"},
			{Key: "invoice_count", Label: "Invoices", Type: "integer", Align: "right"},
			{Key: "credit_note_count", Label: "Credit notes", Type: "integer", Align: "right"},
			{Key: "taxable_value", Label: "Taxable", Type: "money", Align: "right"},
			{Key: "cgst", Label: "CGST", Type: "money", Align: "right"},
			{Key: "sgst", Label: "SGST", Type: "money", Align: "right"},
			{Key: "igst", Label: "IGST", Type: "money", Align: "right"},
			{Key: "cess", Label: "Cess", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Total tax", Type: "money", Align: "right"},
			{Key: "invoice_value", Label: "Invoice value", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "gst_hsn_summary",
		Name:         "GST HSN Summary",
		Category:     "gst",
		Description:  "GSTR-1 HSN-wise quantity, taxable value and tax breakup.",
		Permission:   permissions.ReportViewGST,
		BranchScoped: true,
		DefaultSort:  "-taxable_value",
		Sorts:        []string{"hsn_code", "tax_rate", "total_qty", "taxable_value"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "q", Label: "Search HSN", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "hsn_code", Label: "HSN", Type: "string"},
			{Key: "unit_code", Label: "UQC / Unit", Type: "string"},
			{Key: "tax_rate", Label: "GST %", Type: "number", Align: "right"},
			{Key: "total_qty", Label: "Total qty", Type: "number", Align: "right"},
			{Key: "taxable_value", Label: "Taxable", Type: "money", Align: "right"},
			{Key: "cgst", Label: "CGST", Type: "money", Align: "right"},
			{Key: "sgst", Label: "SGST", Type: "money", Align: "right"},
			{Key: "igst", Label: "IGST", Type: "money", Align: "right"},
			{Key: "cess", Label: "Cess", Type: "money", Align: "right"},
			{Key: "tax_total", Label: "Total tax", Type: "money", Align: "right"},
			{Key: "line_total", Label: "Total value", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "collections_register",
		Name:         "Collections Register",
		Category:     "receivables",
		Description:  "Counter takings and customer receipts with reconciliation status and unallocated balance.",
		Permission:   permissions.ReportViewReceivables,
		BranchScoped: true,
		DefaultSort:  "-received_on",
		Sorts:        []string{"received_on", "number", "amount", "unallocated_amount"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "customer_id", Label: "Customer", Type: "customer"},
			{Key: "payment_mode_id", Label: "Mode", Type: "payment_mode"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "status", Label: "Status", Type: "enum"},
			{Key: "q", Label: "Search", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "received_on", Label: "Date", Type: "date"},
			{Key: "number", Label: "Receipt #", Type: "string"},
			{Key: "source", Label: "Source", Type: "string"},
			{Key: "status", Label: "Status", Type: "string"},
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "payment_mode", Label: "Mode", Type: "string"},
			{Key: "reference", Label: "Reference", Type: "string"},
			{Key: "amount", Label: "Amount", Type: "money", Align: "right"},
			{Key: "allocated_amount", Label: "Allocated", Type: "money", Align: "right"},
			{Key: "unallocated_amount", Label: "Unallocated", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "customer_outstanding",
		Name:         "Customer Outstanding",
		Category:     "receivables",
		Description:  "Customer ledger balances, credit limits, overdue dues and unallocated receipts.",
		Permission:   permissions.ReportViewReceivables,
		BranchScoped: false,
		DefaultSort:  "-outstanding",
		Sorts:        []string{"customer_name", "outstanding", "overdue_amount"},
		Filters: []FilterSpec{
			{Key: "group_id", Label: "Customer group", Type: "group"},
			{Key: "overdue_only", Label: "Overdue only", Type: "boolean"},
			{Key: "q", Label: "Search customer", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "group_name", Label: "Group", Type: "string"},
			{Key: "credit_limit", Label: "Credit limit", Type: "money", Align: "right"},
			{Key: "opening_balance", Label: "Opening", Type: "money", Align: "right"},
			{Key: "open_invoice_count", Label: "Open inv", Type: "integer", Align: "right"},
			{Key: "overdue_amount", Label: "Overdue", Type: "money", Align: "right"},
			{Key: "unallocated_payments", Label: "Unallocated", Type: "money", Align: "right"},
			{Key: "outstanding", Label: "Outstanding", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "stock_valuation",
		Name:         "Stock Valuation & Low Stock",
		Category:     "inventory",
		Description:  "On-hand, reserved, available quantities and stock valuation across branches.",
		Permission:   permissions.ReportViewInventory,
		BranchScoped: true,
		DefaultSort:  "sku",
		Sorts:        []string{"sku", "on_hand", "available", "stock_value"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "low_stock_only", Label: "Low stock only", Type: "boolean"},
			{Key: "q", Label: "Search SKU or name", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "sku", Label: "SKU", Type: "string"},
			{Key: "product_name", Label: "Product", Type: "string"},
			{Key: "unit_code", Label: "Unit", Type: "string"},
			{Key: "on_hand", Label: "On hand", Type: "number", Align: "right"},
			{Key: "reserved", Label: "Reserved", Type: "number", Align: "right"},
			{Key: "available", Label: "Available", Type: "number", Align: "right"},
			{Key: "reorder_level", Label: "Reorder", Type: "number", Align: "right"},
			{Key: "selling_price", Label: "Standard price", Type: "money", Align: "right"},
			{Key: "stock_value", Label: "Selling value", Type: "money", Align: "right"},
		},
	},
	{
		Key:          "order_fulfilment",
		Name:         "Bulk Order Fulfilment",
		Category:     "orders",
		Description:  "Bulk order status, supply/invoicing progress, required dates and late flags.",
		Permission:   permissions.ReportViewSales,
		BranchScoped: true,
		DefaultSort:  "-order_date",
		Sorts:        []string{"order_date", "number", "grand_total"},
		Filters: []FilterSpec{
			{Key: "branch_id", Label: "Branch", Type: "branch"},
			{Key: "customer_id", Label: "Customer", Type: "customer"},
			{Key: "from", Label: "From date", Type: "date"},
			{Key: "to", Label: "To date", Type: "date"},
			{Key: "status", Label: "Order status", Type: "enum"},
			{Key: "supply_status", Label: "Supply status", Type: "enum"},
			{Key: "late", Label: "Late only", Type: "boolean"},
			{Key: "q", Label: "Search", Type: "search"},
		},
		Columns: []ColumnSpec{
			{Key: "order_date", Label: "Order date", Type: "date"},
			{Key: "number", Label: "Order #", Type: "string"},
			{Key: "order_type", Label: "Type", Type: "string"},
			{Key: "branch_name", Label: "Branch", Type: "string"},
			{Key: "customer_name", Label: "Customer", Type: "string"},
			{Key: "status", Label: "Status", Type: "string"},
			{Key: "supply_status", Label: "Supply", Type: "string"},
			{Key: "invoice_status", Label: "Invoicing", Type: "string"},
			{Key: "required_by", Label: "Required by", Type: "date"},
			{Key: "late", Label: "Late", Type: "boolean"},
			{Key: "grand_total", Label: "Total", Type: "money", Align: "right"},
		},
	},
}

func findDefinition(key string) (Definition, bool) {
	for _, d := range allDefinitions {
		if d.Key == key {
			return d, true
		}
	}
	return Definition{}, false
}

func stockColumns(canSeeCost bool, base []ColumnSpec) []ColumnSpec {
	if !canSeeCost {
		return slices.Clone(base)
	}
	out := slices.Clone(base)
	out = append(out,
		ColumnSpec{Key: "cost_price", Label: "Cost price", Type: "money", Align: "right"},
		ColumnSpec{Key: "cost_value", Label: "Cost value", Type: "money", Align: "right"},
	)
	return out
}
