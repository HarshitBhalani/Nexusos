package printing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

type LineRow struct {
	Position int
	SKU      string
	Name     string
	HSN      string
	Unit     string
	Qty      string
	Rate     string
	Taxable  string
	TaxRate  string
	TaxTotal string
	Total    string
}

type KeyVal struct {
	Label string
	Value string
}

type LedgerRow struct {
	Date    string
	DocType string
	Ref     string
	Debit   string
	Credit  string
	Balance string
}

type PrintDoc struct {
	DocType       string
	DocKind       string
	Number        string
	Status        string
	Date          string
	DueOrValid    string
	DueLabel      string
	SupplierName  string
	SupplierGSTIN string
	SupplierAddr  string
	BranchName    string
	PartyName     string
	PartyPhone    string
	PartyGSTIN    string
	PlaceOfSupply string
	InterState    bool
	Notes         string
	Lines         []LineRow
	LedgerRows    []LedgerRow
	SummaryPairs  []KeyVal
	DiscountTotal string
	Subtotal      string
	CGSTTotal     string
	SGSTTotal     string
	IGSTTotal     string
	CESSTotal     string
	TaxTotal      string
	RoundOff      string
	GrandTotal    string
}

func checkDocAccess(ctx context.Context, perm string, branchID *uuid.UUID) error {
	a, ok := access.From(ctx)
	if !ok || !a.Perms.Has(perm) {
		return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You don't have permission to print this document.")
	}
	if branchID != nil && !a.Perms.HasInBranch(perm, branchID.String()) {
		return apperr.New(apperr.KindAuthorization, "BRANCH_ACCESS_DENIED", "You don't have access to that branch.")
	}
	return nil
}

func resolveTemplateTx(ctx context.Context, tx pgx.Tx, docType string, templateID *uuid.UUID, ver *int) (TemplateDetail, error) {
	if templateID != nil {
		tpl, err := loadTemplateDetail(ctx, tx, *templateID, ver)
		if err != nil {
			return TemplateDetail{}, err
		}
		if tpl.DocType != docType {
			return TemplateDetail{}, apperr.Validation("TEMPLATE_DOC_TYPE_MISMATCH",
				fmt.Sprintf("Template belongs to %s, not %s.", tpl.DocType, docType))
		}
		return tpl, nil
	}
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM print_templates
		WHERE doc_type = $1 ORDER BY is_default DESC, created_at ASC LIMIT 1`, docType).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return TemplateDetail{
			Template: Template{DocType: docType, Paper: defaultPaper(docType), Name: "Default", CurrentVersion: 1},
			Config:   TemplateConfig{HeaderTitle: strings.ToUpper(strings.ReplaceAll(docType, "_", " ")), ShowGSTIN: true, ShowHSN: true, ShowTaxBreakup: true},
		}, nil
	}
	if err != nil {
		return TemplateDetail{}, err
	}
	return loadTemplateDetail(ctx, tx, id, ver)
}

func defaultPaper(docType string) string {
	if docType == "pos_receipt" {
		return "t80"
	}
	return "a4p"
}

func loadPrintDocTx(ctx context.Context, tx pgx.Tx, docType string, id uuid.UUID) (PrintDoc, error) {
	if !slices.Contains(DocTypes, docType) {
		return PrintDoc{}, apperr.NotFound("Document type not found.")
	}
	switch docType {
	case "invoice", "pos_receipt":
		return loadInvoiceDoc(ctx, tx, docType, id)
	case "order":
		return loadOrderDoc(ctx, tx, id)
	case "quotation":
		return loadQuotationDoc(ctx, tx, id)
	case "payment":
		return loadPaymentDoc(ctx, tx, id)
	case "credit_note":
		return loadCreditNoteDoc(ctx, tx, id)
	case "statement":
		return loadStatementDoc(ctx, tx, id)
	default:
		return PrintDoc{}, apperr.NotFound("Document not found.")
	}
}

func formatAddr(raw []byte) string {
	var m map[string]any
	if len(raw) == 0 || json.Unmarshal(raw, &m) != nil {
		return ""
	}
	parts := make([]string, 0, 4)
	for _, k := range []string{"line1", "line2", "city", "state", "postal_code"} {
		if s, ok := m[k].(string); ok && strings.TrimSpace(s) != "" {
			parts = append(parts, strings.TrimSpace(s))
		}
	}
	return strings.Join(parts, ", ")
}

func trimNum(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, ".") {
		return s
	}
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	return s
}

func loadInvoiceDoc(ctx context.Context, tx pgx.Tx, docType string, id uuid.UUID) (PrintDoc, error) {
	var (
		doc                                             PrintDoc
		branchID                                        uuid.UUID
		invDate                                         time.Time
		dueDate                                         *time.Time
		num                                             *string
		supAddr                                         []byte
		supGST, custPhone, custGST, paid, cred, due, ps string
	)
	err := tx.QueryRow(ctx, `
		SELECT i.branch_id, i.doc_kind, i.number, i.status, i.invoice_date, i.due_date,
			be.legal_name, COALESCE(i.supplier_gstin, ''), be.address, b.name,
			i.customer_name, COALESCE(i.customer_phone, ''), COALESCE(i.customer_gstin, ''),
			i.place_of_supply_state, i.inter_state, i.notes,
			i.discount_total::text, i.subtotal::text, i.cgst_total::text, i.sgst_total::text,
			i.igst_total::text, i.cess_total::text, i.tax_total::text, i.round_off::text,
			i.grand_total::text, i.amount_paid::text, i.amount_credited::text, (i.grand_total - i.amount_paid - i.amount_credited)::text, i.payment_status
		FROM invoices i
		JOIN business_entities be ON be.id = i.business_entity_id
		JOIN branches b ON b.id = i.branch_id
		WHERE i.id = $1`, id).Scan(
		&branchID, &doc.DocKind, &num, &doc.Status, &invDate, &dueDate,
		&doc.SupplierName, &supGST, &supAddr, &doc.BranchName,
		&doc.PartyName, &custPhone, &custGST,
		&doc.PlaceOfSupply, &doc.InterState, &doc.Notes,
		&doc.DiscountTotal, &doc.Subtotal, &doc.CGSTTotal, &doc.SGSTTotal,
		&doc.IGSTTotal, &doc.CESSTotal, &doc.TaxTotal, &doc.RoundOff,
		&doc.GrandTotal, &paid, &cred, &due, &ps)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Invoice not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	if err := checkDocAccess(ctx, permissions.InvoiceView, &branchID); err != nil {
		return PrintDoc{}, err
	}
	doc.DocType = docType
	if num != nil {
		doc.Number = *num
	} else {
		doc.Number = "DRAFT-" + id.String()[:8]
	}
	doc.Date = invDate.Format("02 Jan 2006")
	if dueDate != nil {
		doc.DueLabel = "Due date"
		doc.DueOrValid = dueDate.Format("02 Jan 2006")
	}
	doc.SupplierGSTIN = supGST
	doc.SupplierAddr = formatAddr(supAddr)
	doc.PartyPhone = custPhone
	doc.PartyGSTIN = custGST
	doc.DiscountTotal = money.FormatDB(doc.DiscountTotal)
	doc.Subtotal = money.FormatDB(doc.Subtotal)
	doc.CGSTTotal = money.FormatDB(doc.CGSTTotal)
	doc.SGSTTotal = money.FormatDB(doc.SGSTTotal)
	doc.IGSTTotal = money.FormatDB(doc.IGSTTotal)
	doc.CESSTotal = money.FormatDB(doc.CESSTotal)
	doc.TaxTotal = money.FormatDB(doc.TaxTotal)
	doc.RoundOff = money.FormatDB(doc.RoundOff)
	doc.GrandTotal = money.FormatDB(doc.GrandTotal)
	doc.SummaryPairs = []KeyVal{
		{Label: "Payment status", Value: strings.ToUpper(ps)},
		{Label: "Paid", Value: "₹" + money.FormatDB(paid)},
		{Label: "Credited", Value: "₹" + money.FormatDB(cred)},
		{Label: "Balance due", Value: "₹" + money.FormatDB(due)},
	}

	rows, err := tx.Query(ctx, `SELECT position, sku, name, COALESCE(hsn_code, ''), unit_code,
		qty::text, unit_price::text, taxable_value::text, tax_rate::text, tax_total::text, line_total::text
		FROM invoice_items WHERE invoice_id = $1 ORDER BY position ASC`, id)
	if err != nil {
		return PrintDoc{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var l LineRow
		if err := rows.Scan(&l.Position, &l.SKU, &l.Name, &l.HSN, &l.Unit, &l.Qty,
			&l.Rate, &l.Taxable, &l.TaxRate, &l.TaxTotal, &l.Total); err != nil {
			return PrintDoc{}, err
		}
		l.Position++
		l.Qty = trimNum(l.Qty)
		l.Rate = money.FormatDB(l.Rate)
		l.Taxable = money.FormatDB(l.Taxable)
		l.TaxRate = trimNum(l.TaxRate)
		l.TaxTotal = money.FormatDB(l.TaxTotal)
		l.Total = money.FormatDB(l.Total)
		doc.Lines = append(doc.Lines, l)
	}
	return doc, rows.Err()
}

func loadOrderDoc(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PrintDoc, error) {
	var (
		doc      PrintDoc
		branchID uuid.UUID
		dt       time.Time
		reqBy    *time.Time
		num      *string
		supAddr  []byte
		otName   string
	)
	err := tx.QueryRow(ctx, `
		SELECT o.branch_id, o.doc_kind, o.number, o.status, o.order_date, o.required_by_at, ot.name,
			be.legal_name, COALESCE(be.tax_id, ''), be.address, b.name,
			o.customer_name, COALESCE(o.customer_phone, ''), COALESCE(c.gstin, ''),
			o.place_of_supply_state, o.inter_state, o.notes,
			o.discount_total::text, o.subtotal::text, o.cgst_total::text, o.sgst_total::text,
			o.igst_total::text, o.cess_total::text, o.tax_total::text, o.round_off::text, o.grand_total::text
		FROM orders o
		JOIN order_types ot ON ot.id = o.order_type_id
		JOIN business_entities be ON be.id = o.business_entity_id
		JOIN branches b ON b.id = o.branch_id
		LEFT JOIN customers c ON c.id = o.customer_id
		WHERE o.id = $1`, id).Scan(
		&branchID, &doc.DocKind, &num, &doc.Status, &dt, &reqBy, &otName,
		&doc.SupplierName, &doc.SupplierGSTIN, &supAddr, &doc.BranchName,
		&doc.PartyName, &doc.PartyPhone, &doc.PartyGSTIN,
		&doc.PlaceOfSupply, &doc.InterState, &doc.Notes,
		&doc.DiscountTotal, &doc.Subtotal, &doc.CGSTTotal, &doc.SGSTTotal,
		&doc.IGSTTotal, &doc.CESSTotal, &doc.TaxTotal, &doc.RoundOff, &doc.GrandTotal)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Order not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	if err := checkDocAccess(ctx, permissions.OrderView, &branchID); err != nil {
		return PrintDoc{}, err
	}
	doc.DocType = "order"
	if num != nil {
		doc.Number = *num
	} else {
		doc.Number = "DRAFT"
	}
	doc.Date = dt.Format("02 Jan 2006")
	if reqBy != nil {
		doc.DueLabel = "Required by"
		doc.DueOrValid = reqBy.Format("02 Jan 2006")
	}
	doc.SupplierAddr = formatAddr(supAddr)
	doc.DiscountTotal = money.FormatDB(doc.DiscountTotal)
	doc.Subtotal = money.FormatDB(doc.Subtotal)
	doc.CGSTTotal = money.FormatDB(doc.CGSTTotal)
	doc.SGSTTotal = money.FormatDB(doc.SGSTTotal)
	doc.IGSTTotal = money.FormatDB(doc.IGSTTotal)
	doc.CESSTotal = money.FormatDB(doc.CESSTotal)
	doc.TaxTotal = money.FormatDB(doc.TaxTotal)
	doc.RoundOff = money.FormatDB(doc.RoundOff)
	doc.GrandTotal = money.FormatDB(doc.GrandTotal)
	doc.SummaryPairs = []KeyVal{{Label: "Order type", Value: otName}}

	rows, err := tx.Query(ctx, `SELECT position, sku, name, COALESCE(hsn_code, ''), unit_code,
		qty::text, unit_price::text, taxable_value::text, tax_rate::text, tax_total::text, line_total::text
		FROM order_items WHERE order_id = $1 ORDER BY position ASC`, id)
	if err != nil {
		return PrintDoc{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var l LineRow
		if err := rows.Scan(&l.Position, &l.SKU, &l.Name, &l.HSN, &l.Unit, &l.Qty,
			&l.Rate, &l.Taxable, &l.TaxRate, &l.TaxTotal, &l.Total); err != nil {
			return PrintDoc{}, err
		}
		l.Position++
		l.Qty = trimNum(l.Qty)
		l.Rate = money.FormatDB(l.Rate)
		l.Taxable = money.FormatDB(l.Taxable)
		l.TaxRate = trimNum(l.TaxRate)
		l.TaxTotal = money.FormatDB(l.TaxTotal)
		l.Total = money.FormatDB(l.Total)
		doc.Lines = append(doc.Lines, l)
	}
	return doc, rows.Err()
}

func loadQuotationDoc(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PrintDoc, error) {
	var (
		doc      PrintDoc
		branchID uuid.UUID
		dt       time.Time
		validTo  time.Time
		num      *string
		supAddr  []byte
	)
	err := tx.QueryRow(ctx, `
		SELECT q.branch_id, q.doc_kind, q.number, q.status, q.quotation_date, q.valid_until,
			be.legal_name, COALESCE(be.tax_id, ''), be.address, b.name,
			q.customer_name, COALESCE(q.customer_phone, ''), COALESCE(c.gstin, ''),
			q.place_of_supply_state, q.inter_state, q.notes,
			q.discount_total::text, q.subtotal::text, q.cgst_total::text, q.sgst_total::text,
			q.igst_total::text, q.cess_total::text, q.tax_total::text, q.round_off::text, q.grand_total::text
		FROM quotations q
		JOIN business_entities be ON be.id = q.business_entity_id
		JOIN branches b ON b.id = q.branch_id
		LEFT JOIN customers c ON c.id = q.customer_id
		WHERE q.id = $1`, id).Scan(
		&branchID, &doc.DocKind, &num, &doc.Status, &dt, &validTo,
		&doc.SupplierName, &doc.SupplierGSTIN, &supAddr, &doc.BranchName,
		&doc.PartyName, &doc.PartyPhone, &doc.PartyGSTIN,
		&doc.PlaceOfSupply, &doc.InterState, &doc.Notes,
		&doc.DiscountTotal, &doc.Subtotal, &doc.CGSTTotal, &doc.SGSTTotal,
		&doc.IGSTTotal, &doc.CESSTotal, &doc.TaxTotal, &doc.RoundOff, &doc.GrandTotal)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Quotation not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	if err := checkDocAccess(ctx, permissions.QuotationView, &branchID); err != nil {
		return PrintDoc{}, err
	}
	doc.DocType = "quotation"
	if num != nil {
		doc.Number = *num
	} else {
		doc.Number = "DRAFT"
	}
	doc.Date = dt.Format("02 Jan 2006")
	doc.DueLabel = "Valid until"
	doc.DueOrValid = validTo.Format("02 Jan 2006")
	doc.SupplierAddr = formatAddr(supAddr)
	doc.DiscountTotal = money.FormatDB(doc.DiscountTotal)
	doc.Subtotal = money.FormatDB(doc.Subtotal)
	doc.CGSTTotal = money.FormatDB(doc.CGSTTotal)
	doc.SGSTTotal = money.FormatDB(doc.SGSTTotal)
	doc.IGSTTotal = money.FormatDB(doc.IGSTTotal)
	doc.CESSTotal = money.FormatDB(doc.CESSTotal)
	doc.TaxTotal = money.FormatDB(doc.TaxTotal)
	doc.RoundOff = money.FormatDB(doc.RoundOff)
	doc.GrandTotal = money.FormatDB(doc.GrandTotal)

	rows, err := tx.Query(ctx, `SELECT position, sku, name, COALESCE(hsn_code, ''), unit_code,
		qty::text, unit_price::text, taxable_value::text, tax_rate::text, tax_total::text, line_total::text
		FROM quotation_items WHERE quotation_id = $1 ORDER BY position ASC`, id)
	if err != nil {
		return PrintDoc{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var l LineRow
		if err := rows.Scan(&l.Position, &l.SKU, &l.Name, &l.HSN, &l.Unit, &l.Qty,
			&l.Rate, &l.Taxable, &l.TaxRate, &l.TaxTotal, &l.Total); err != nil {
			return PrintDoc{}, err
		}
		l.Position++
		l.Qty = trimNum(l.Qty)
		l.Rate = money.FormatDB(l.Rate)
		l.Taxable = money.FormatDB(l.Taxable)
		l.TaxRate = trimNum(l.TaxRate)
		l.TaxTotal = money.FormatDB(l.TaxTotal)
		l.Total = money.FormatDB(l.Total)
		doc.Lines = append(doc.Lines, l)
	}
	return doc, rows.Err()
}

func loadPaymentDoc(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PrintDoc, error) {
	var (
		doc              PrintDoc
		branchID         uuid.UUID
		recOn            time.Time
		num              *string
		supAddr          []byte
		mode, ref, unall string
	)
	err := tx.QueryRow(ctx, `
		SELECT pay.branch_id, pay.source, pay.number, pay.status, pay.received_on,
			be.legal_name, COALESCE(be.tax_id, ''), be.address, b.name,
			COALESCE(c.name, 'Walk-in'), COALESCE(c.phone, ''), COALESCE(c.gstin, ''),
			pm.name, pay.reference, pay.notes, pay.amount::text, pay.unallocated_amount::text
		FROM payments pay
		JOIN business_entities be ON be.id = pay.business_entity_id
		JOIN branches b ON b.id = pay.branch_id
		JOIN payment_modes pm ON pm.id = pay.payment_mode_id
		LEFT JOIN customers c ON c.id = pay.customer_id
		WHERE pay.id = $1`, id).Scan(
		&branchID, &doc.DocKind, &num, &doc.Status, &recOn,
		&doc.SupplierName, &doc.SupplierGSTIN, &supAddr, &doc.BranchName,
		&doc.PartyName, &doc.PartyPhone, &doc.PartyGSTIN,
		&mode, &ref, &doc.Notes, &doc.GrandTotal, &unall)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Payment not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	if err := checkDocAccess(ctx, permissions.PaymentView, &branchID); err != nil {
		return PrintDoc{}, err
	}
	doc.DocType = "payment"
	if num != nil {
		doc.Number = *num
	} else {
		doc.Number = "COUNTER-" + id.String()[:8]
	}
	doc.Date = recOn.Format("02 Jan 2006")
	doc.SupplierAddr = formatAddr(supAddr)
	doc.GrandTotal = money.FormatDB(doc.GrandTotal)
	doc.SummaryPairs = []KeyVal{
		{Label: "Payment mode", Value: mode},
		{Label: "Reference", Value: ref},
		{Label: "Amount received", Value: "₹" + doc.GrandTotal},
		{Label: "Unallocated balance", Value: "₹" + money.FormatDB(unall)},
	}
	return doc, nil
}

func loadCreditNoteDoc(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PrintDoc, error) {
	var (
		doc      PrintDoc
		branchID uuid.UUID
		dt       time.Time
		supAddr  []byte
		invNum   string
	)
	err := tx.QueryRow(ctx, `
		SELECT cn.branch_id, cn.number, cn.credit_date, cn.reason, COALESCE(i.number, ''),
			be.legal_name, COALESCE(be.tax_id, ''), be.address, b.name,
			i.customer_name, COALESCE(i.customer_phone, ''), COALESCE(i.customer_gstin, ''),
			i.place_of_supply_state, i.inter_state,
			cn.subtotal::text, cn.cgst_total::text, cn.sgst_total::text, cn.igst_total::text,
			cn.cess_total::text, cn.tax_total::text, cn.round_off::text, cn.grand_total::text
		FROM credit_notes cn
		JOIN invoices i ON i.id = cn.invoice_id
		JOIN business_entities be ON be.id = cn.business_entity_id
		JOIN branches b ON b.id = cn.branch_id
		WHERE cn.id = $1`, id).Scan(
		&branchID, &doc.Number, &dt, &doc.Notes, &invNum,
		&doc.SupplierName, &doc.SupplierGSTIN, &supAddr, &doc.BranchName,
		&doc.PartyName, &doc.PartyPhone, &doc.PartyGSTIN,
		&doc.PlaceOfSupply, &doc.InterState,
		&doc.Subtotal, &doc.CGSTTotal, &doc.SGSTTotal, &doc.IGSTTotal,
		&doc.CESSTotal, &doc.TaxTotal, &doc.RoundOff, &doc.GrandTotal)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Credit note not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	if err := checkDocAccess(ctx, permissions.InvoiceView, &branchID); err != nil {
		return PrintDoc{}, err
	}
	doc.DocType = "credit_note"
	doc.Status = "issued"
	doc.Date = dt.Format("02 Jan 2006")
	doc.SupplierAddr = formatAddr(supAddr)
	doc.DiscountTotal = "0.00"
	doc.Subtotal = money.FormatDB(doc.Subtotal)
	doc.CGSTTotal = money.FormatDB(doc.CGSTTotal)
	doc.SGSTTotal = money.FormatDB(doc.SGSTTotal)
	doc.IGSTTotal = money.FormatDB(doc.IGSTTotal)
	doc.CESSTotal = money.FormatDB(doc.CESSTotal)
	doc.TaxTotal = money.FormatDB(doc.TaxTotal)
	doc.RoundOff = money.FormatDB(doc.RoundOff)
	doc.GrandTotal = money.FormatDB(doc.GrandTotal)
	doc.SummaryPairs = []KeyVal{{Label: "Original invoice", Value: invNum}}

	rows, err := tx.Query(ctx, `SELECT cni.position, ii.sku, ii.name, COALESCE(ii.hsn_code, ''), ii.unit_code,
		cni.qty::text, ii.unit_price::text, cni.taxable_value::text, ii.tax_rate::text, cni.tax_total::text, cni.line_total::text
		FROM credit_note_items cni
		JOIN invoice_items ii ON ii.id = cni.invoice_item_id
		WHERE cni.credit_note_id = $1 ORDER BY cni.position ASC`, id)
	if err != nil {
		return PrintDoc{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var l LineRow
		if err := rows.Scan(&l.Position, &l.SKU, &l.Name, &l.HSN, &l.Unit, &l.Qty,
			&l.Rate, &l.Taxable, &l.TaxRate, &l.TaxTotal, &l.Total); err != nil {
			return PrintDoc{}, err
		}
		l.Position++
		l.Qty = trimNum(l.Qty)
		l.Rate = money.FormatDB(l.Rate)
		l.Taxable = money.FormatDB(l.Taxable)
		l.TaxRate = trimNum(l.TaxRate)
		l.TaxTotal = money.FormatDB(l.TaxTotal)
		l.Total = money.FormatDB(l.Total)
		doc.Lines = append(doc.Lines, l)
	}
	return doc, rows.Err()
}

func loadStatementDoc(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) (PrintDoc, error) {
	if err := checkDocAccess(ctx, permissions.LedgerView, nil); err != nil {
		return PrintDoc{}, err
	}
	var (
		doc                PrintDoc
		openBal, curBal    string
		supAddr            []byte
		custPhone, custGST string
	)
	err := tx.QueryRow(ctx, `
		SELECT c.code, c.name, COALESCE(c.phone, ''), COALESCE(c.gstin, ''),
			c.opening_balance::text,
			(c.opening_balance + COALESCE((SELECT SUM(debit - credit) FROM ledger_entries WHERE customer_id = c.id), 0))::text
		FROM customers c WHERE c.id = $1`, customerID).
		Scan(&doc.Number, &doc.PartyName, &custPhone, &custGST, &openBal, &curBal)
	if errors.Is(err, pgx.ErrNoRows) {
		return PrintDoc{}, apperr.NotFound("Customer not found.")
	}
	if err != nil {
		return PrintDoc{}, err
	}
	_ = tx.QueryRow(ctx, `SELECT legal_name, COALESCE(tax_id, ''), address
		FROM business_entities WHERE is_default ORDER BY created_at ASC LIMIT 1`).
		Scan(&doc.SupplierName, &doc.SupplierGSTIN, &supAddr)

	doc.DocType = "statement"
	doc.Status = "active"
	doc.Date = time.Now().Format("02 Jan 2006")
	doc.SupplierAddr = formatAddr(supAddr)
	doc.PartyPhone = custPhone
	doc.PartyGSTIN = custGST
	doc.GrandTotal = money.FormatDB(curBal)
	doc.SummaryPairs = []KeyVal{
		{Label: "Opening balance", Value: "₹" + money.FormatDB(openBal)},
		{Label: "Closing balance", Value: "₹" + doc.GrandTotal},
	}

	rows, err := tx.Query(ctx, `
		SELECT entry_date, doc_type, doc_number, debit::text, credit::text,
			($2::numeric + SUM(debit - credit) OVER (ORDER BY entry_date ASC, created_at ASC, id ASC))::text
		FROM ledger_entries WHERE customer_id = $1
		ORDER BY entry_date ASC, created_at ASC, id ASC LIMIT 200`, customerID, openBal)
	if err != nil {
		return PrintDoc{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var r LedgerRow
		var dt time.Time
		if err := rows.Scan(&dt, &r.DocType, &r.Ref, &r.Debit, &r.Credit, &r.Balance); err != nil {
			return PrintDoc{}, err
		}
		r.Date = dt.Format("02 Jan 2006")
		r.Debit = money.FormatDB(r.Debit)
		r.Credit = money.FormatDB(r.Credit)
		r.Balance = money.FormatDB(r.Balance)
		doc.LedgerRows = append(doc.LedgerRows, r)
	}
	return doc, rows.Err()
}
