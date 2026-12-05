//go:build integration

package integration

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

type importJobDTO struct {
	ID            string  `json:"id"`
	Kind          string  `json:"kind"`
	Status        string  `json:"status"`
	Mode          *string `json:"mode"`
	TotalRows     int     `json:"total_rows"`
	ErrorRows     int     `json:"error_rows"`
	CreateRows    int     `json:"create_rows"`
	UpdateRows    int     `json:"update_rows"`
	CommittedRows int     `json:"committed_rows"`
	SkippedRows   int     `json:"skipped_rows"`
	FailedRows    int     `json:"failed_rows"`
	Error         *string `json:"error"`
}

func (j importJobDTO) counts() string {
	return fmt.Sprintf("%s total=%d errors=%d create=%d update=%d committed=%d skipped=%d failed=%d",
		j.Status, j.TotalRows, j.ErrorRows, j.CreateRows, j.UpdateRows, j.CommittedRows, j.SkippedRows, j.FailedRows)
}

type importRowDTO struct {
	RowNo   int               `json:"row_no"`
	Data    map[string]string `json:"data"`
	Errors  map[string]string `json:"errors"`
	Status  string            `json:"status"`
	Action  *string           `json:"action"`
	Message *string           `json:"message"`
}

// startImport uploads data and creates the job. Tasks run inline in tests,
// so the job comes back validated (or failed).
func startImport(t *testing.T, a *app, tok call, kind, name string, data []byte, opts map[string]any) importJobDTO {
	t.Helper()
	ct := "text/csv"
	if strings.HasSuffix(name, ".xlsx") {
		ct = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	}
	f := uploadFile(t, a, tok, "import", name, ct, data)
	var j importJobDTO
	a.do(t, "POST", "/imports", map[string]any{"kind": kind, "file_id": f.ID, "options": opts}, tok).must(t, 202).into(t, &j)
	a.do(t, "GET", "/imports/"+j.ID, nil, tok).must(t, 200).into(t, &j)
	return j
}

func commitImport(t *testing.T, a *app, tok call, id, mode string) importJobDTO {
	t.Helper()
	var j importJobDTO
	a.do(t, "POST", "/imports/"+id+"/commit", map[string]any{"mode": mode}, tok).must(t, 202)
	a.do(t, "GET", "/imports/"+id, nil, tok).must(t, 200).into(t, &j)
	return j
}

func importRows(t *testing.T, a *app, tok call, id, status string) []importRowDTO {
	t.Helper()
	var rows []importRowDTO
	q := ""
	if status != "" {
		q = "?status=" + status
	}
	a.do(t, "GET", "/imports/"+id+"/rows"+q, nil, tok).must(t, 200).into(t, &rows)
	return rows
}

func expectCounts(t *testing.T, j importJobDTO, want string) {
	t.Helper()
	if got := j.counts(); got != want {
		msg := ""
		if j.Error != nil {
			msg = " error=" + *j.Error
		}
		t.Fatalf("got  %s%s\nwant %s", got, msg, want)
	}
}

func lookupVariant(t *testing.T, a *app, tok call, sku string) (productDTO, map[string]any) {
	t.Helper()
	var res struct {
		Product productDTO     `json:"product"`
		Variant map[string]any `json:"variant"`
	}
	a.do(t, "GET", "/products/lookup?code="+sku, nil, tok).must(t, 200).into(t, &res)
	return res.Product, res.Variant
}

type exportJobDTO struct {
	ID       string  `json:"id"`
	Status   string  `json:"status"`
	RowCount *int    `json:"row_count"`
	Error    *string `json:"error"`
	Download *struct {
		URL string `json:"url"`
	} `json:"download"`
}

func runExport(t *testing.T, a *app, tok call, kind, format string, params map[string]any) (exportJobDTO, []byte) {
	t.Helper()
	var j exportJobDTO
	a.do(t, "POST", "/exports", map[string]any{"kind": kind, "format": format, "params": params}, tok).must(t, 202).into(t, &j)
	a.do(t, "GET", "/exports/"+j.ID, nil, tok).must(t, 200).into(t, &j)
	if j.Status != "completed" || j.Download == nil {
		t.Fatalf("export: %+v", j)
	}
	_, b := download(t, a, j.Download.URL)
	return j, b
}

func TestImportProducts(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("imp"), "Import Co")
	tok := call{token: o.AccessToken}

	unit, _ := catalogBasics(t, a, o.AccessToken) // unit PCS, tax class "GST 18%"
	var bev idv
	a.do(t, "POST", "/categories", map[string]any{"name": "Beverages"}, tok).must(t, 201).into(t, &bev)
	a.do(t, "POST", "/categories", map[string]any{"name": "Tea", "parent_id": bev.ID}, tok).must(t, 201)
	a.do(t, "POST", "/brands", map[string]any{"name": "Tata"}, tok).must(t, 201)
	for sku, price := range map[string]string{"EXIST-1": "100", "EXIST-2": "50"} {
		a.do(t, "POST", "/products", map[string]any{"name": "Existing " + sku, "unit_id": unit.ID,
			"variants": []map[string]any{{"sku": sku, "standard_price": price, "cost_price": "10"}}}, tok).must(t, 201)
	}

	csv := strings.Join([]string{
		"SKU *,Name *,Unit,Category,Brand,Tax class,Standard price,MRP,Barcode,Track stock,Status",
		"TEA-1,Masala Tea 250g,pcs,Beverages > Tea,tata,GST 18%,120.50,150,8901234567890,yes,active",
		`TEA-2,"Green Tea, 100 bags",PCS,Tea,,,"1,099.00",,,no,`,
		"BAD-1,Bad unit,BOX,,,,10,,,,",
		"BAD-2,No price,pcs,,,,,,,,",
		"tea-1,Repeated SKU,pcs,,,,5,,,,",
		"EXIST-1,,,,,,99,,,,",
		"EXIST-2,,,,,,50.00,,,,",
		"BAD-3,Bad barcode,pcs,Snacks,,,10,,ab,maybe,",
		",,,,,,,,,,",
	}, "\r\n")
	j := startImport(t, a, tok, "products", "products.csv", []byte(csv), nil)

	t.Run("validation: every row checked, nothing written", func(t *testing.T) {
		expectCounts(t, j, "validated total=8 errors=4 create=2 update=2 committed=0 skipped=0 failed=0")
		errs := importRows(t, a, tok, j.ID, "error")
		got := map[int]string{}
		for _, r := range errs {
			got[r.RowNo] = fmt.Sprint(r.Errors)
		}
		want := map[int]string{
			4: `map[unit:No unit with the code "BOX".]`,
			5: `map[standard_price:Required for a new product.]`,
			6: `map[sku:Repeats row 2.]`,
			9: `map[barcode:4–48 letters, digits or hyphens. category:No category named "Snacks". track_stock:Use yes or no.]`,
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("errors\n got %v\nwant %v", got, want)
		}
		all := importRows(t, a, tok, j.ID, "")
		if len(all) != 8 || *all[0].Action != "create" || *all[5].Action != "update" || all[0].Data["category"] != "Beverages > Tea" {
			t.Fatalf("rows %+v", all)
		}
		a.do(t, "GET", "/products/lookup?code=TEA-1", nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("commit with skip_duplicates", func(t *testing.T) {
		done := commitImport(t, a, tok, j.ID, "skip_duplicates")
		expectCounts(t, done, "completed total=8 errors=4 create=2 update=2 committed=2 skipped=2 failed=0")
		p, v := lookupVariant(t, a, tok, "TEA-1")
		if p.Name != "Masala Tea 250g" || v["standard_price"] != "120.50" || v["mrp"] != "150.00" || v["barcode"] != "8901234567890" {
			t.Fatalf("TEA-1: %+v %+v", p, v)
		}
		p, v = lookupVariant(t, a, tok, "TEA-2")
		if p.Name != "Green Tea, 100 bags" || v["standard_price"] != "1099.00" {
			t.Fatalf("TEA-2: %+v %+v", p, v)
		}
		if _, v := lookupVariant(t, a, tok, "EXIST-1"); v["standard_price"] != "100.00" {
			t.Fatalf("skipped row was written: %v", v)
		}
		// Repeating the commit is a no-op; another mode is refused.
		again := commitImport(t, a, tok, j.ID, "skip_duplicates")
		expectCounts(t, again, done.counts())
		a.do(t, "POST", "/imports/"+j.ID+"/commit", map[string]any{"mode": "update_existing"}, tok).code(t, 409, "INVALID_STATE")
	})

	t.Run("update_existing from XLSX: empty cells keep values, unchanged rows are skipped", func(t *testing.T) {
		var buf bytes.Buffer
		if err := sheet.WriteXLSX(&buf, sheet.Sheet{Name: "P",
			Header:  []string{"SKU", "Name", "Unit", "Standard price", "Cost price"},
			Rows:    [][]string{{"EXIST-1", "", "", "99", "12.5"}, {"EXIST-2", "", "", "50", ""}, {"NEW-9", "New thing", "pcs", "7", ""}},
			Numeric: []bool{false, false, false, true, true}}); err != nil {
			t.Fatal(err)
		}
		j := startImport(t, a, tok, "products", "update.xlsx", buf.Bytes(), nil)
		expectCounts(t, j, "validated total=3 errors=0 create=1 update=2 committed=0 skipped=0 failed=0")
		done := commitImport(t, a, tok, j.ID, "update_existing")
		expectCounts(t, done, "completed total=3 errors=0 create=1 update=2 committed=2 skipped=1 failed=0")
		p, v := lookupVariant(t, a, tok, "EXIST-1")
		if p.Name != "Existing EXIST-1" || v["standard_price"] != "99.00" || v["cost_price"] != "12.50" {
			t.Fatalf("EXIST-1: %+v %v", p, v)
		}
		rows := importRows(t, a, tok, j.ID, "skipped")
		if len(rows) != 1 || rows[0].Data["sku"] != "EXIST-2" || *rows[0].Message != "No changes." {
			t.Fatalf("%+v", rows)
		}
	})

	t.Run("export → import round trip changes nothing", func(t *testing.T) {
		exp, data := runExport(t, a, tok, "products", "csv", nil)
		if *exp.RowCount != 5 || !bytes.HasPrefix(data, []byte("\xEF\xBB\xBFSKU,Name,Variant name,Unit,Category")) {
			t.Fatalf("export %+v %q", exp, data[:80])
		}
		j := startImport(t, a, tok, "products", "export.csv", data, nil)
		expectCounts(t, j, "validated total=5 errors=0 create=0 update=5 committed=0 skipped=0 failed=0")
		done := commitImport(t, a, tok, j.ID, "update_existing")
		expectCounts(t, done, "completed total=5 errors=0 create=0 update=5 committed=0 skipped=5 failed=0")

		_, xdata := runExport(t, a, tok, "products", "xlsx", nil)
		tbl, err := sheet.Read(xdata, sheet.XLSX, sheet.DefaultLimits)
		if err != nil || len(tbl.Rows) != 5 || tbl.Header[9] != "Cost price" {
			t.Fatalf("xlsx export: %v %v", tbl.Header, err)
		}
	})

	t.Run("whole-file problems fail the job with a reason", func(t *testing.T) {
		for name, c := range map[string]struct{ data, want string }{
			"unknown column":   {"SKU,Name,Unit,Standard price,Colour\nA,B,pcs,1,red\n", "Unknown columns: Colour"},
			"missing required": {"SKU,Name\nA,B\n", "Missing required columns: Unit, Standard price"},
			"repeated column":  {"SKU,Name,Unit,Standard price,sku\n", "appears twice"},
			"header only":      {"SKU,Name,Unit,Standard price\n", "no rows"},
		} {
			j := startImport(t, a, tok, "products", "bad.csv", []byte(c.data), nil)
			if j.Status != "failed" || j.Error == nil || !strings.Contains(*j.Error, c.want) {
				t.Fatalf("%s: %+v", name, j)
			}
			a.do(t, "POST", "/imports/"+j.ID+"/commit", map[string]any{"mode": "skip_duplicates"}, tok).code(t, 409, "INVALID_STATE")
		}
	})

	t.Run("permissions: cost column, kinds, private jobs", func(t *testing.T) {
		inv := call{token: staffToken(t, a, o, "inventory_manager")}
		j := startImport(t, a, inv, "products", "cost.csv", []byte("SKU,Name,Unit,Standard price,Cost price\nC-1,C,pcs,1,1\n"), nil)
		if j.Status != "failed" || !strings.Contains(*j.Error, "permission") {
			t.Fatalf("%+v", j)
		}
		cashier := call{token: staffToken(t, a, o, "cashier")}
		f := uploadFile(t, a, cashier, "import", "p.csv", "text/csv", []byte("SKU\nA\n"))
		a.do(t, "POST", "/imports", map[string]any{"kind": "products", "file_id": f.ID}, cashier).code(t, 403, "FORBIDDEN")
		a.do(t, "GET", "/imports/"+j.ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND") // another user's job
		// A file uploaded by someone else can't be imported.
		a.do(t, "POST", "/imports", map[string]any{"kind": "customers", "file_id": f.ID}, tok).code(t, 422, "VALIDATION_FAILED")
		other := a.signUp(t, uniqueEmail("imp-b"), "Other Co")
		a.do(t, "GET", "/imports/"+j.ID+"/rows", nil, call{token: other.AccessToken}).code(t, 404, "RESOURCE_NOT_FOUND")
	})
}

func TestImportTemplates(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("tpl"), "Template Co")
	get := func(tok, path string) []byte {
		r := a.rawAuth(t, "GET", "/api/v1"+path, tok)
		if r.status != 200 {
			t.Fatalf("%s: %d", path, r.status)
		}
		return r.body
	}
	csv := get(o.AccessToken, "/imports/templates/products?format=csv")
	if !strings.Contains(string(csv), "SKU,Name,Unit,Category,Brand,Tax class,Standard price,MRP,Cost price,Barcode") {
		t.Fatalf("owner template %q", csv)
	}
	inv := staffToken(t, a, o, "inventory_manager")
	if strings.Contains(string(get(inv, "/imports/templates/products?format=csv")), "Cost price") {
		t.Fatal("cost column offered without products.cost.view")
	}
	x := get(o.AccessToken, "/imports/templates/customers")
	tbl, err := sheet.Read(x, sheet.XLSX, sheet.DefaultLimits)
	if err != nil || tbl.Header[0] != "Code" || len(tbl.Rows) != 0 {
		t.Fatalf("xlsx template: %v %v", tbl, err)
	}
	if r := a.rawAuth(t, "GET", "/api/v1/imports/templates/products", staffToken(t, a, o, "cashier")); r.status != 403 {
		t.Fatalf("cashier template: %d", r.status)
	}
}

func TestImportCustomersAndPrices(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("impc"), "Customer Import Co")
	tok := call{token: o.AccessToken}
	a.do(t, "POST", "/customer-groups", map[string]any{"name": "Wholesale"}, tok).must(t, 201)
	gstin := validGSTIN(t, "27AABCU9603R1Z")

	csv := "Code,Name,Type,Phone,GST registration,GSTIN,Group,Credit limit,Credit days,Address line1,City,State code\r\n" +
		"ACME,Acme Traders,business,98200 12345,registered," + gstin + ",wholesale,50000,30,12 MG Road,Pune,27\r\n" +
		",Ravi Kumar,,,,,,,,,Pune,\r\n" +
		",Bad Phone,,12,registered,,Nope,,400,,,\r\n"
	j := startImport(t, a, tok, "customers", "customers.csv", []byte(csv), nil)
	expectCounts(t, j, "validated total=3 errors=2 create=1 update=0 committed=0 skipped=0 failed=0")
	errs := importRows(t, a, tok, j.ID, "error")
	if len(errs) != 2 || errs[0].Errors["address_line1"] == "" || len(errs[1].Errors) != 4 {
		t.Fatalf("errors %+v", errs)
	}
	expectCounts(t, commitImport(t, a, tok, j.ID, "skip_duplicates"),
		"completed total=3 errors=2 create=1 update=0 committed=1 skipped=0 failed=0")
	var c customerDTO
	var list []customerDTO
	a.do(t, "GET", "/customers?q=Acme", nil, tok).must(t, 200).into(t, &list)
	a.do(t, "GET", "/customers/"+list[0].ID, nil, tok).must(t, 200).into(t, &c)
	if c.Code != "ACME" || *c.CreditLimit != "50000.00" || c.ApprovalStatus != "approved" || len(c.Addresses) != 1 ||
		*c.Phone != "9820012345" {
		t.Fatalf("customer %+v", c)
	}

	t.Run("match by GSTIN when no code; non-approvers create pending customers", func(t *testing.T) {
		sp := call{token: staffToken(t, a, o, "salesperson")}
		j := startImport(t, a, sp, "customers", "c2.csv", []byte("Name,GSTIN,Notes\nAcme Traders,"+gstin+",VIP\nNew Shop,,\n"), nil)
		expectCounts(t, j, "validated total=2 errors=0 create=1 update=1 committed=0 skipped=0 failed=0")
		expectCounts(t, commitImport(t, a, sp, j.ID, "update_existing"),
			"completed total=2 errors=0 create=1 update=1 committed=2 skipped=0 failed=0")
		a.do(t, "GET", "/customers/"+c.ID, nil, tok).must(t, 200).into(t, &c)
		if c.Notes != "VIP" {
			t.Fatalf("notes %q", c.Notes)
		}
		a.do(t, "GET", "/customers?q=New%20Shop", nil, tok).must(t, 200).into(t, &list)
		if len(list) != 1 || list[0].ApprovalStatus != "pending" {
			t.Fatalf("%+v", list)
		}
		// Cashiers may create but not update customers.
		cashier := call{token: staffToken(t, a, o, "cashier")}
		j = startImport(t, a, cashier, "customers", "c3.csv", []byte("Code,Name\nACME,Renamed\n"), nil)
		a.do(t, "POST", "/imports/"+j.ID+"/commit", map[string]any{"mode": "update_existing"}, cashier).code(t, 403, "FORBIDDEN")
	})

	t.Run("price list items", func(t *testing.T) {
		unit, _ := catalogBasics(t, a, o.AccessToken)
		for sku, price := range map[string]string{"P-1": "100", "P-2": "200"} {
			a.do(t, "POST", "/products", map[string]any{"name": "Item " + sku, "unit_id": unit.ID,
				"variants": []map[string]any{{"sku": sku, "standard_price": price}}}, tok).must(t, 201)
		}
		var l idv
		a.do(t, "POST", "/price-lists", map[string]any{"name": "Diwali", "priority": 1, "channel": "retail",
			"effective_from": "2026-10-01"}, tok).must(t, 201).into(t, &l)
		f := uploadFile(t, a, tok, "import", "p.csv", "text/csv", []byte("SKU,Price\nP-1,90\n"))
		a.do(t, "POST", "/imports", map[string]any{"kind": "price_list_items", "file_id": f.ID}, tok).code(t, 422, "VALIDATION_FAILED")

		opts := map[string]any{"price_list_id": l.ID}
		j := startImport(t, a, tok, "price_list_items", "p.csv", []byte("SKU,Product name,Price\nP-1,ignored,90\np-2,,180.5\nNOPE,,1\n"), opts)
		expectCounts(t, j, "validated total=3 errors=1 create=2 update=0 committed=0 skipped=0 failed=0")
		expectCounts(t, commitImport(t, a, tok, j.ID, "update_existing"),
			"completed total=3 errors=1 create=2 update=0 committed=2 skipped=0 failed=0")

		_, data := runExport(t, a, tok, "price_list_items", "csv", opts)
		if !strings.Contains(string(data), "P-1,Item P-1,90.00\r\nP-2,Item P-2,180.50") {
			t.Fatalf("export %q", data)
		}
		j = startImport(t, a, tok, "price_list_items", "p2.csv", []byte("SKU,Price\nP-1,90\nP-2,175\n"), opts)
		expectCounts(t, j, "validated total=2 errors=0 create=0 update=2 committed=0 skipped=0 failed=0")
		expectCounts(t, commitImport(t, a, tok, j.ID, "update_existing"),
			"completed total=2 errors=0 create=0 update=2 committed=1 skipped=1 failed=0")
	})

	t.Run("exports respect visibility", func(t *testing.T) {
		_, data := runExport(t, a, tok, "customers", "xlsx", nil)
		tbl, err := sheet.Read(data, sheet.XLSX, sheet.DefaultLimits)
		if err != nil || len(tbl.Rows) != 2 || tbl.Header[len(tbl.Header)-1] != "Approval status" { // ACME + New Shop
			t.Fatalf("customers export %v %v", tbl.Header, err)
		}
		cashier := call{token: staffToken(t, a, o, "cashier")}
		_, pdata := runExport(t, a, cashier, "products", "csv", nil)
		if strings.Contains(string(pdata), "Cost price") {
			t.Fatal("cost exported without products.cost.view")
		}
		var j exportJobDTO
		a.do(t, "POST", "/exports", map[string]any{"kind": "products"}, cashier).must(t, 202).into(t, &j)
		a.do(t, "GET", "/exports/"+j.ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND") // private to the requester
		delivery := call{token: staffToken(t, a, o, "delivery")}
		a.do(t, "POST", "/exports", map[string]any{"kind": "customers"}, delivery).code(t, 403, "FORBIDDEN")
		a.do(t, "POST", "/exports", map[string]any{"kind": "products", "format": "pdf"}, tok).code(t, 422, "VALIDATION_FAILED")
	})
}
