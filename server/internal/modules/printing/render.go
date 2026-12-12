package printing

import (
	"bytes"
	"context"
	"html/template"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

type renderView struct {
	Doc         PrintDoc
	Template    TemplateDetail
	Accent      template.CSS
	PageCSS     template.CSS
	IsThermal   bool
	ShowSummary bool
}

var htmlTpl = template.Must(template.New("print").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>{{.Template.Config.HeaderTitle}} · {{.Doc.Number}}</title>
<style>
{{.PageCSS}}
* { box-sizing: border-box; }
body {
  font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Arial, sans-serif;
  color: #141414;
  margin: 0;
  padding: {{if .IsThermal}}6px{{else}}16px{{end}};
  font-size: {{if .IsThermal}}11px{{else}}12px{{end}};
  line-height: 1.45;
}
.hdr {
  border-bottom: 2px solid {{.Accent}};
  padding-bottom: 8px;
  margin-bottom: 12px;
  display: flex;
  justify-content: space-between;
  align-items: flex-start;
  gap: 12px;
}
.hdr h1 {
  margin: 0;
  font-size: {{if .IsThermal}}14px{{else}}18px{{end}};
  color: {{.Accent}};
  letter-spacing: 0.4px;
}
.meta, .party { margin-bottom: 10px; }
.meta-row { display: flex; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.muted { color: #595959; }
table { width: 100%; border-collapse: collapse; margin: 10px 0; }
th, td {
  border-bottom: 1px solid #e5e5e5;
  padding: {{if .IsThermal}}4px 2px{{else}}6px 8px{{end}};
  text-align: left;
  vertical-align: top;
}
th { background: #fafafa; font-weight: 600; font-size: {{if .IsThermal}}10px{{else}}11px{{end}}; }
.num { text-align: right; font-variant-numeric: tabular-nums; white-space: nowrap; }
.totals { margin-left: auto; width: {{if .IsThermal}}100%{{else}}280px{{end}}; }
.totals td { border-bottom: none; padding: 3px 6px; }
.totals .grand td {
  border-top: 2px solid {{.Accent}};
  font-weight: 700;
  font-size: {{if .IsThermal}}13px{{else}}14px{{end}};
  padding-top: 6px;
}
.footer {
  margin-top: 16px;
  padding-top: 8px;
  border-top: 1px dashed #d9d9d9;
  font-size: 11px;
  color: #595959;
  text-align: {{if .IsThermal}}center{{else}}left{{end}};
}
</style>
</head>
<body>
  <div class="hdr">
    <div>
      <h1>{{.Template.Config.HeaderTitle}}</h1>
      {{if .Doc.SupplierName}}<div><strong>{{.Doc.SupplierName}}</strong></div>{{end}}
      {{if .Doc.BranchName}}<div class="muted">Branch: {{.Doc.BranchName}}</div>{{end}}
      {{if and .Template.Config.ShowGSTIN .Doc.SupplierGSTIN}}<div class="muted">GSTIN: {{.Doc.SupplierGSTIN}}</div>{{end}}
      {{if .Doc.SupplierAddr}}<div class="muted">{{.Doc.SupplierAddr}}</div>{{end}}
    </div>
    <div style="text-align:right">
      <div><strong># {{.Doc.Number}}</strong></div>
      <div class="muted">Date: {{.Doc.Date}}</div>
      {{if .Doc.DueOrValid}}<div class="muted">{{.Doc.DueLabel}}: {{.Doc.DueOrValid}}</div>{{end}}
      {{if .Doc.Status}}<div class="muted">Status: {{.Doc.Status}}</div>{{end}}
    </div>
  </div>

  {{if .Doc.PartyName}}
  <div class="party">
    <div><strong>To:</strong> {{.Doc.PartyName}}</div>
    {{if .Doc.PartyPhone}}<div class="muted">Phone: {{.Doc.PartyPhone}}</div>{{end}}
    {{if and .Template.Config.ShowGSTIN .Doc.PartyGSTIN}}<div class="muted">GSTIN: {{.Doc.PartyGSTIN}}</div>{{end}}
    {{if .Doc.PlaceOfSupply}}<div class="muted">Place of supply: {{.Doc.PlaceOfSupply}} ({{if .Doc.InterState}}Inter-state IGST{{else}}Intra-state CGST+SGST{{end}})</div>{{end}}
  </div>
  {{end}}

  {{if .Doc.Lines}}
  <table>
    <thead>
      <tr>
        <th>#</th>
        <th>Item</th>
        {{if and .Template.Config.ShowHSN (not .IsThermal)}}<th>HSN</th>{{end}}
        <th class="num">Qty</th>
        <th class="num">Rate</th>
        {{if and .Template.Config.ShowTaxBreakup (not .IsThermal)}}<th class="num">Tax %</th><th class="num">Tax</th>{{end}}
        <th class="num">Amount</th>
      </tr>
    </thead>
    <tbody>
      {{range .Doc.Lines}}
      <tr>
        <td>{{.Position}}</td>
        <td>{{.Name}}{{if .SKU}} <span class="muted">({{.SKU}})</span>{{end}}</td>
        {{if and $.Template.Config.ShowHSN (not $.IsThermal)}}<td>{{.HSN}}</td>{{end}}
        <td class="num">{{.Qty}} {{.Unit}}</td>
        <td class="num">₹{{.Rate}}</td>
        {{if and $.Template.Config.ShowTaxBreakup (not $.IsThermal)}}<td class="num">{{.TaxRate}}%</td><td class="num">₹{{.TaxTotal}}</td>{{end}}
        <td class="num">₹{{.Total}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{end}}

  {{if .Doc.LedgerRows}}
  <table>
    <thead>
      <tr>
        <th>Date</th>
        <th>Type</th>
        <th>Reference</th>
        <th class="num">Debit</th>
        <th class="num">Credit</th>
        <th class="num">Balance</th>
      </tr>
    </thead>
    <tbody>
      {{range .Doc.LedgerRows}}
      <tr>
        <td>{{.Date}}</td>
        <td>{{.DocType}}</td>
        <td>{{.Ref}}</td>
        <td class="num">₹{{.Debit}}</td>
        <td class="num">₹{{.Credit}}</td>
        <td class="num">₹{{.Balance}}</td>
      </tr>
      {{end}}
    </tbody>
  </table>
  {{end}}

  {{if .Doc.Lines}}
  <table class="totals">
    <tr><td>Taxable subtotal</td><td class="num">₹{{.Doc.Subtotal}}</td></tr>
    {{if and .Template.Config.ShowTaxBreakup .Doc.TaxTotal}}
      {{if .Doc.InterState}}
        <tr><td>IGST</td><td class="num">₹{{.Doc.IGSTTotal}}</td></tr>
      {{else}}
        <tr><td>CGST</td><td class="num">₹{{.Doc.CGSTTotal}}</td></tr>
        <tr><td>SGST</td><td class="num">₹{{.Doc.SGSTTotal}}</td></tr>
      {{end}}
      {{if ne .Doc.CESSTotal "0.00"}}<tr><td>Cess</td><td class="num">₹{{.Doc.CESSTotal}}</td></tr>{{end}}
    {{end}}
    {{if ne .Doc.RoundOff "0.00"}}<tr><td>Round off</td><td class="num">₹{{.Doc.RoundOff}}</td></tr>{{end}}
    <tr class="grand"><td>Grand Total</td><td class="num">₹{{.Doc.GrandTotal}}</td></tr>
  </table>
  {{end}}

  {{if .ShowSummary}}
  <table class="totals" style="margin-top:8px">
    {{range .Doc.SummaryPairs}}
    <tr><td class="muted">{{.Label}}</td><td class="num">{{.Value}}</td></tr>
    {{end}}
  </table>
  {{end}}

  {{if .Doc.Notes}}<div class="muted" style="margin-top:8px">Notes: {{.Doc.Notes}}</div>{{end}}
  {{if .Template.Config.FooterText}}<div class="footer">{{.Template.Config.FooterText}}</div>{{end}}
</body>
</html>`))

func paperCSS(paper string) (css string, thermal bool) {
	switch paper {
	case "a4l":
		return "@page { size: A4 landscape; margin: 12mm; }", false
	case "t58":
		return "@page { size: 58mm auto; margin: 2mm; } body { max-width: 58mm; }", true
	case "t80":
		return "@page { size: 80mm auto; margin: 3mm; } body { max-width: 80mm; }", true
	default:
		return "@page { size: A4 portrait; margin: 14mm; }", false
	}
}

func renderDocumentHTML(doc PrintDoc, tpl TemplateDetail) (string, error) {
	accent := strings.TrimSpace(tpl.Config.AccentColor)
	if accent == "" {
		accent = "#1677ff"
	}
	css, thermal := paperCSS(tpl.Paper)
	view := renderView{
		Doc:         doc,
		Template:    tpl,
		Accent:      template.CSS(accent),
		PageCSS:     template.CSS(css),
		IsThermal:   thermal,
		ShowSummary: len(doc.SummaryPairs) > 0,
	}
	var buf bytes.Buffer
	if err := htmlTpl.Execute(&buf, view); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func (s *Service) RenderHTML(ctx context.Context, docType string, id uuid.UUID, templateID *uuid.UUID, version *int) (string, string, error) {
	var htmlOut, filename string
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		doc, err := loadPrintDocTx(ctx, tx, docType, id)
		if err != nil {
			return err
		}
		tpl, err := resolveTemplateTx(ctx, tx, docType, templateID, version)
		if err != nil {
			return err
		}
		htmlOut, err = renderDocumentHTML(doc, tpl)
		if err != nil {
			return err
		}
		safeNum := strings.ReplaceAll(doc.Number, "/", "-")
		filename = docType + "-" + safeNum + ".pdf"
		return nil
	})
	return htmlOut, filename, err
}

func (s *Service) RenderPDF(ctx context.Context, docType string, id uuid.UUID, templateID *uuid.UUID, version *int) ([]byte, string, error) {
	htmlOut, filename, err := s.RenderHTML(ctx, docType, id, templateID, version)
	if err != nil {
		return nil, "", err
	}
	pdfBytes, err := s.pdf.RenderPDF(ctx, htmlOut)
	if err != nil {
		return nil, "", err
	}
	return pdfBytes, filename, nil
}
