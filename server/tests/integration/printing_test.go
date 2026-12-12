//go:build integration

package integration

import (
	"bytes"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
)

type printTemplateDTO struct {
	ID             uuid.UUID `json:"id"`
	DocType        string    `json:"doc_type"`
	Paper          string    `json:"paper"`
	Name           string    `json:"name"`
	IsDefault      bool      `json:"is_default"`
	CurrentVersion int       `json:"current_version"`
	Version        int       `json:"version"`
	Config         struct {
		HeaderTitle    string `json:"header_title"`
		ShowLogo       bool   `json:"show_logo"`
		ShowGSTIN      bool   `json:"show_gstin"`
		ShowHSN        bool   `json:"show_hsn"`
		ShowTaxBreakup bool   `json:"show_tax_breakup"`
		ShowQR         bool   `json:"show_qr"`
		FooterText     string `json:"footer_text"`
		AccentColor    string `json:"accent_color"`
	} `json:"config"`
}

func TestPrintTemplatesCRUDVersionsDuplicateAndDefault(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta Print")
	tok := w.tok
	cashier := call{token: staffTokenIn(t, a, w.owner, "cashier", w.b1)}

	// Seeded defaults: 8 templates across 7 document types.
	var list []printTemplateDTO
	a.do(t, "GET", "/print-templates", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 8 {
		t.Fatalf("expected 8 seeded templates, got %d", len(list))
	}
	var invList []printTemplateDTO
	a.do(t, "GET", "/print-templates?doc_type=invoice", nil, cashier).must(t, 200).into(t, &invList)
	if len(invList) != 1 || !invList[0].IsDefault {
		t.Fatalf("expected 1 default invoice template, got %+v", invList)
	}

	// Cashier can view templates, cannot mutate.
	a.do(t, "POST", "/print-templates", map[string]any{
		"doc_type": "invoice", "paper": "a4p", "name": "Nope",
		"config": map[string]any{"header_title": "TEST"},
	}, cashier).code(t, 403, "FORBIDDEN")

	// Create custom A4 landscape invoice template.
	var custom printTemplateDTO
	a.do(t, "POST", "/print-templates", map[string]any{
		"doc_type": "invoice", "paper": "a4l", "name": "Wide GST Invoice", "is_default": false,
		"config": map[string]any{
			"header_title": "WIDE TAX INVOICE V1", "show_logo": true, "show_gstin": true,
			"show_hsn": true, "show_tax_breakup": true, "footer_text": "Wide footer", "accent_color": "#0F766E",
		},
	}, tok).must(t, 201).into(t, &custom)
	if custom.CurrentVersion != 1 || custom.IsDefault {
		t.Fatalf("unexpected created template: %+v", custom)
	}

	// Update config -> creates version 2 cleanly.
	a.do(t, "PATCH", "/print-templates/"+custom.ID.String(), map[string]any{
		"version": custom.Version,
		"config": map[string]any{
			"header_title": "WIDE TAX INVOICE V2", "show_logo": true, "show_gstin": true,
			"show_hsn": false, "show_tax_breakup": true, "footer_text": "Updated footer", "accent_color": "#0F766E",
		},
	}, tok).must(t, 200).into(t, &custom)
	if custom.CurrentVersion != 2 {
		t.Fatalf("expected current_version=2, got %d", custom.CurrentVersion)
	}
	var vers []struct {
		Version int `json:"version"`
		Config  struct {
			HeaderTitle string `json:"header_title"`
		} `json:"config"`
	}
	a.do(t, "GET", "/print-templates/"+custom.ID.String()+"/versions", nil, tok).must(t, 200).into(t, &vers)
	if len(vers) != 2 || vers[0].Version != 2 || vers[1].Version != 1 {
		t.Fatalf("expected versions [2, 1], got %+v", vers)
	}

	// Duplicate + set default + delete rules.
	var dup printTemplateDTO
	a.do(t, "POST", "/print-templates/"+custom.ID.String()+"/duplicate", nil, tok).must(t, 201).into(t, &dup)
	if dup.IsDefault || dup.Name != "Wide GST Invoice (Copy)" {
		t.Fatalf("unexpected duplicate: %+v", dup)
	}
	a.do(t, "POST", "/print-templates/"+custom.ID.String()+"/set-default", nil, tok).must(t, 200).into(t, &custom)
	if !custom.IsDefault {
		t.Fatalf("expected custom to become default")
	}

	// Cannot delete default template; deleting non-default duplicate works.
	a.do(t, "DELETE", "/print-templates/"+custom.ID.String(), nil, tok).code(t, 409, "CANNOT_DELETE_DEFAULT")
	a.do(t, "DELETE", "/print-templates/"+dup.ID.String(), nil, tok).must(t, 204)

	// Tenant isolation.
	w2 := newShopWorld(t, a, "Other Print")
	a.do(t, "GET", "/print-templates/"+custom.ID.String(), nil, w2.tok).code(t, 404, "RESOURCE_NOT_FOUND")
}

func getRaw(t *testing.T, url, token string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequestWithContext(testCtx(t), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	res, err := (&http.Client{}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res, b
}

func TestPrintRenderHTMLAndHeadlessPDF(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Mehta PDF")
	tok := w.tok
	b1Sales := call{token: staffTokenIn(t, a, w.owner, "salesperson", w.b1)}

	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Apex Retail", "type": "business", "credit_limit": "500000",
		"gst_registration": "registered", "gstin": validGSTIN(t, "27AABCA1234K1Z"),
		"addresses": []map[string]any{{"line1": "55 Fort", "city": "Mumbai", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &cust)

	dc := orderTypeByKey(t, a, tok, "dc")
	var ord orderDTO
	a.do(t, "POST", "/orders", map[string]any{
		"order_type_id": dc.ID, "branch_id": w.b2, "customer_id": cust.ID,
		"ship_to_address_id": cust.Addresses[0].ID,
		"lines":              []any{oline(w.tea, "2")},
	}, tok).must(t, 201).into(t, &ord)
	a.do(t, "POST", "/orders/"+ord.ID+"/confirm", map[string]any{"version": ord.Version}, tok).must(t, 200).into(t, &ord)

	var inv invoiceDetailDTO
	a.do(t, "POST", "/invoices", map[string]any{
		"branch_id": w.b2,
		"lines":     []any{map[string]any{"order_id": ord.ID, "order_item_id": ord.Lines[0].ID, "qty": "2"}},
	}, tok).must(t, 201).into(t, &inv)
	a.do(t, "POST", "/invoices/"+inv.ID+"/finalise", map[string]any{"version": inv.Version}, tok.with("fin-prt-1")).
		must(t, 200).into(t, &inv)

	// Custom template with v1/v2.
	var tpl printTemplateDTO
	a.do(t, "POST", "/print-templates", map[string]any{
		"doc_type": "invoice", "paper": "a4p", "name": "Branded Invoice", "is_default": false,
		"config": map[string]any{"header_title": "BRANDED V1", "show_gstin": true, "show_hsn": true, "show_tax_breakup": true},
	}, tok).must(t, 201).into(t, &tpl)
	a.do(t, "PATCH", "/print-templates/"+tpl.ID.String(), map[string]any{
		"version": tpl.Version,
		"config":  map[string]any{"header_title": "BRANDED V2", "show_gstin": true, "show_hsn": true, "show_tax_breakup": true},
	}, tok).must(t, 200).into(t, &tpl)

	// Render HTML with explicit template + historical version=1 and current version=2.
	res1, body1 := getRaw(t, a.srv.URL+"/api/v1/print/render/invoice/"+inv.ID+"?template="+tpl.ID.String()+"&version=1", tok.token)
	if res1.StatusCode != 200 || !strings.Contains(string(body1), "BRANDED V1") || inv.Number == nil || !strings.Contains(string(body1), *inv.Number) {
		t.Fatalf("unexpected v1 HTML (status %d): %s", res1.StatusCode, string(body1))
	}
	res2, body2 := getRaw(t, a.srv.URL+"/api/v1/print/render/invoice/"+inv.ID+"?template="+tpl.ID.String(), tok.token)
	if res2.StatusCode != 200 || !strings.Contains(string(body2), "BRANDED V2") || !strings.Contains(string(body2), "Apex Retail") {
		t.Fatalf("unexpected v2 HTML (status %d)", res2.StatusCode)
	}

	// Render POS receipt thermal HTML + Order + Statement HTML.
	resT, bodyT := getRaw(t, a.srv.URL+"/api/v1/print/render/pos_receipt/"+inv.ID, tok.token)
	if resT.StatusCode != 200 || !strings.Contains(string(bodyT), "80mm auto") {
		t.Fatalf("expected 80mm thermal CSS on pos_receipt render")
	}
	resOrd, _ := getRaw(t, a.srv.URL+"/api/v1/print/render/order/"+ord.ID, tok.token)
	if resOrd.StatusCode != 200 {
		t.Fatalf("order render status %d", resOrd.StatusCode)
	}
	resStmt, bodyStmt := getRaw(t, a.srv.URL+"/api/v1/print/render/statement/"+cust.ID, tok.token)
	if resStmt.StatusCode != 200 || !strings.Contains(string(bodyStmt), "Apex Retail") {
		t.Fatalf("statement render failed: %d", resStmt.StatusCode)
	}

	// Branch access check: b1 salesperson cannot print b2 invoice.
	a.do(t, "GET", "/print/render/invoice/"+inv.ID, nil, b1Sales).code(t, 403, "BRANCH_ACCESS_DENIED")

	// Server PDF generation via headless Chromium/Edge.
	resPDF, pdfBytes := getRaw(t, a.srv.URL+"/api/v1/print/pdf/invoice/"+inv.ID, tok.token)
	if resPDF.StatusCode == http.StatusServiceUnavailable {
		t.Skip("headless Chromium/Edge not installed on host")
	}
	if resPDF.StatusCode != 200 || !strings.HasPrefix(resPDF.Header.Get("Content-Type"), "application/pdf") || !bytes.HasPrefix(pdfBytes, []byte("%PDF-")) {
		t.Fatalf("expected valid PDF output, got status=%d ct=%q len=%d",
			resPDF.StatusCode, resPDF.Header.Get("Content-Type"), len(pdfBytes))
	}
}
