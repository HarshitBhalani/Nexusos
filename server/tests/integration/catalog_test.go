//go:build integration

package integration

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"
)

type idv struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}

type productDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     int    `json:"version"`
	HasVariants bool   `json:"has_variants"`
	Unit        struct {
		Code string `json:"code"`
	} `json:"unit"`
	Variants []struct {
		ID            string  `json:"id"`
		Name          string  `json:"name"`
		SKU           string  `json:"sku"`
		Barcode       *string `json:"barcode"`
		StandardPrice string  `json:"standard_price"`
		CostPrice     *string `json:"cost_price"`
		IsDefault     bool    `json:"is_default"`
		Version       int     `json:"version"`
	} `json:"variants"`
}

// catalogBasics creates a unit and tax class for tenant tests.
func catalogBasics(t *testing.T, a *app, tok string) (unit, tax idv) {
	t.Helper()
	a.do(t, "POST", "/units", map[string]any{"code": "pcs", "name": "Pieces"}, call{token: tok}).must(t, 201).into(t, &unit)
	a.do(t, "POST", "/tax-classes", map[string]any{"name": "GST 18%", "code": "8471", "rate": "18"},
		call{token: tok}).must(t, 201).into(t, &tax)
	return unit, tax
}

func TestCatalogMasters(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("cat"), "Catalog Co")
	tok := call{token: o.AccessToken}

	t.Run("categories: tree, duplicates, cycles, depth, archive", func(t *testing.T) {
		var root, child idv
		a.do(t, "POST", "/categories", map[string]any{"name": "Beverages"}, tok).must(t, 201).into(t, &root)
		a.do(t, "POST", "/categories", map[string]any{"name": "beverages"}, tok).code(t, 409, "DUPLICATE_NAME")
		a.do(t, "POST", "/categories", map[string]any{"name": "Tea", "parent_id": root.ID}, tok).must(t, 201).into(t, &child)
		// Same name under a different parent is fine.
		a.do(t, "POST", "/categories", map[string]any{"name": "Beverages", "parent_id": child.ID}, tok).must(t, 201)
		a.do(t, "PATCH", "/categories/"+root.ID, map[string]any{"name": "Beverages", "parent_id": child.ID, "version": root.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PATCH", "/categories/"+root.ID, map[string]any{"name": "Drinks", "version": root.Version + 5}, tok).
			code(t, 409, "VERSION_CONFLICT")

		parent := child.ID
		for i := 0; i < 2; i++ { // depth 2 → 4
			var c idv
			a.do(t, "POST", "/categories", map[string]any{"name": fmt.Sprintf("L%d", i), "parent_id": parent}, tok).must(t, 201).into(t, &c)
			parent = c.ID
		}
		var l5 idv
		a.do(t, "POST", "/categories", map[string]any{"name": "L5", "parent_id": parent}, tok).must(t, 201).into(t, &l5)
		a.do(t, "POST", "/categories", map[string]any{"name": "L6", "parent_id": l5.ID}, tok).code(t, 422, "VALIDATION_FAILED")

		a.do(t, "POST", "/categories/"+root.ID+"/archive", nil, tok).code(t, 409, "HAS_CHILDREN")
		a.do(t, "POST", "/categories/"+l5.ID+"/archive", nil, tok).must(t, 204)
		a.do(t, "POST", "/categories/"+l5.ID+"/archive", nil, tok).must(t, 204) // idempotent
		var live, all []idv
		a.do(t, "GET", "/categories", nil, tok).must(t, 200).into(t, &live)
		a.do(t, "GET", "/categories?include_archived=true", nil, tok).must(t, 200).into(t, &all)
		if len(all) != len(live)+1 {
			t.Fatalf("archived category: live=%d all=%d", len(live), len(all))
		}
	})

	t.Run("units and brands", func(t *testing.T) {
		var u idv
		a.do(t, "POST", "/units", map[string]any{"code": "kg", "name": "Kilogram", "decimals_allowed": 3}, tok).must(t, 201).into(t, &u)
		a.do(t, "POST", "/units", map[string]any{"code": "KG", "name": "Kilo"}, tok).code(t, 409, "DUPLICATE_CODE")
		a.do(t, "POST", "/units", map[string]any{"code": "1x", "name": "Bad", "decimals_allowed": 9}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/brands", map[string]any{"name": "Tata"}, tok).must(t, 201)
		a.do(t, "POST", "/brands", map[string]any{"name": " TATA "}, tok).code(t, 409, "DUPLICATE_NAME")
	})

	t.Run("tax class rate history", func(t *testing.T) {
		var tc struct {
			ID          string `json:"id"`
			Version     int    `json:"version"`
			CurrentRate *struct {
				Rate string `json:"rate"`
			} `json:"current_rate"`
			Rates []struct {
				ID            string  `json:"id"`
				Rate          string  `json:"rate"`
				EffectiveFrom string  `json:"effective_from"`
				EffectiveTo   *string `json:"effective_to"`
			} `json:"rates"`
		}
		a.do(t, "POST", "/tax-classes", map[string]any{"name": "Biscuits", "code": "1905", "rate": "18", "cess_rate": "0"}, tok).
			must(t, 201).into(t, &tc)
		if tc.CurrentRate == nil || tc.CurrentRate.Rate != "18" || tc.Rates[0].EffectiveFrom != "2017-07-01" {
			t.Fatalf("created: %+v", tc)
		}
		a.do(t, "POST", "/tax-classes", map[string]any{"name": "Bad", "code": "12345", "rate": "101"}, tok).code(t, 422, "VALIDATION_FAILED")

		future := time.Now().AddDate(0, 1, 0).Format("2006-01-02")
		a.do(t, "POST", "/tax-classes/"+tc.ID+"/rates", map[string]any{"rate": "5", "effective_from": future}, tok).must(t, 201).into(t, &tc)
		if tc.CurrentRate == nil || tc.CurrentRate.Rate != "18" || len(tc.Rates) != 2 || tc.Rates[0].Rate != "5" ||
			tc.Rates[1].EffectiveTo == nil || *tc.Rates[1].EffectiveTo != future {
			t.Fatalf("scheduled: %+v", tc)
		}
		a.do(t, "POST", "/tax-classes/"+tc.ID+"/rates", map[string]any{"rate": "12", "effective_from": "2020-01-01"}, tok).
			code(t, 422, "VALIDATION_FAILED")
		// Rates can't be edited through PATCH.
		a.do(t, "PATCH", "/tax-classes/"+tc.ID, map[string]any{"name": "Biscuits", "code": "1905", "rate": "0", "version": tc.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		// The in-force rate can't be deleted; the scheduled one can, reopening the previous.
		a.do(t, "DELETE", "/tax-classes/"+tc.ID+"/rates/"+tc.Rates[1].ID, nil, tok).code(t, 409, "RATE_IN_EFFECT")
		a.do(t, "DELETE", "/tax-classes/"+tc.ID+"/rates/"+tc.Rates[0].ID, nil, tok).must(t, 200).into(t, &tc)
		if len(tc.Rates) != 1 || tc.Rates[0].EffectiveTo != nil {
			t.Fatalf("after delete: %+v", tc)
		}
	})
}

func TestProducts(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("prod"), "Product Co")
	tok := call{token: o.AccessToken}
	unit, tax := catalogBasics(t, a, o.AccessToken)

	var simple productDTO
	a.do(t, "POST", "/products", map[string]any{
		"name": "Masala Chai 250g", "unit_id": unit.ID, "tax_class_id": tax.ID,
		"variants": []map[string]any{{"sku": "CHAI-250", "barcode": "8901234567890", "standard_price": "120.5", "mrp": "130", "cost_price": "80"}},
	}, tok).must(t, 201).into(t, &simple)
	if len(simple.Variants) != 1 || !simple.Variants[0].IsDefault || simple.Variants[0].StandardPrice != "120.50" ||
		simple.Variants[0].CostPrice == nil || *simple.Variants[0].CostPrice != "80.00" {
		t.Fatalf("simple product: %+v", simple)
	}

	t.Run("validation", func(t *testing.T) {
		r := a.do(t, "POST", "/products", map[string]any{"name": "", "unit_id": unit.ID, "has_variants": true,
			"variants": []map[string]any{{"name": "A", "standard_price": "10", "mrp": "5"}, {"name": "a", "standard_price": "-1"}}}, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, k := range []string{"name", "variants[0].standard_price", "variants[1].name", "variants[1].standard_price"} {
			if fields[k] == nil {
				t.Errorf("missing %s in %v", k, fields)
			}
		}
		// Prices are strings; numbers are rejected by the strict decoder.
		a.do(t, "POST", "/products", map[string]any{"name": "X", "unit_id": unit.ID,
			"variants": []map[string]any{{"standard_price": 10}}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/products", map[string]any{"name": "X", "unit_id": uuid.NewString(),
			"variants": []map[string]any{{"standard_price": "10"}}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("duplicate SKU and barcode, case-insensitive", func(t *testing.T) {
		a.do(t, "POST", "/products", map[string]any{"name": "Other", "unit_id": unit.ID,
			"variants": []map[string]any{{"sku": "chai-250", "standard_price": "10"}}}, tok).code(t, 409, "DUPLICATE_SKU")
		a.do(t, "POST", "/products", map[string]any{"name": "Other", "unit_id": unit.ID,
			"variants": []map[string]any{{"barcode": "8901234567890", "standard_price": "10"}}}, tok).code(t, 409, "DUPLICATE_BARCODE")
	})

	var shirt productDTO
	a.do(t, "POST", "/products", map[string]any{
		"name": "Cotton Shirt", "unit_id": unit.ID, "has_variants": true,
		"variants": []map[string]any{
			{"name": "Red / M", "attributes": map[string]string{"colour": "Red", "size": "M"}, "standard_price": "499"},
			{"name": "Red / L", "attributes": map[string]string{"colour": "Red", "size": "L"}, "standard_price": "549"},
		},
	}, tok).must(t, 201).into(t, &shirt)
	if len(shirt.Variants) != 2 || shirt.Variants[0].SKU == "" {
		t.Fatalf("variant product: %+v", shirt)
	}

	t.Run("variants: add, default switch, archive rules", func(t *testing.T) {
		a.do(t, "POST", "/products/"+simple.ID+"/variants", map[string]any{"name": "Big", "standard_price": "1"}, tok).code(t, 409, "NO_VARIANTS")
		a.do(t, "POST", "/products/"+shirt.ID+"/variants", map[string]any{"name": "red / m", "standard_price": "1"}, tok).code(t, 422, "VALIDATION_FAILED")
		var p productDTO
		a.do(t, "POST", "/products/"+shirt.ID+"/variants", map[string]any{"name": "Blue / M", "sku": "SHIRT-BM", "standard_price": "499"}, tok).
			must(t, 201).into(t, &p)
		def := p.Variants[0]
		var blue = p.Variants[len(p.Variants)-1]
		for _, v := range p.Variants {
			if v.SKU == "SHIRT-BM" {
				blue = v
			}
		}
		a.do(t, "POST", "/products/"+shirt.ID+"/variants/"+def.ID+"/archive", nil, tok).code(t, 409, "DEFAULT_VARIANT")
		a.do(t, "PATCH", "/products/"+shirt.ID+"/variants/"+blue.ID, map[string]any{"name": "Blue / M", "sku": "SHIRT-BM",
			"standard_price": "459", "is_default": true, "version": blue.Version}, tok).must(t, 200).into(t, &p)
		if p.Variants[0].ID != blue.ID || p.Variants[0].StandardPrice != "459.00" {
			t.Fatalf("default not switched: %+v", p.Variants)
		}
		a.do(t, "POST", "/products/"+shirt.ID+"/variants/"+def.ID+"/archive", nil, tok).must(t, 200)
		// Turning variants off needs a single live variant.
		a.do(t, "PATCH", "/products/"+shirt.ID, map[string]any{"name": "Cotton Shirt", "unit_id": unit.ID, "has_variants": false,
			"version": p.Version + 1}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("lookup by barcode and SKU", func(t *testing.T) {
		var res struct {
			Product struct {
				ID string `json:"id"`
			} `json:"product"`
			Variant struct {
				SKU string `json:"sku"`
			} `json:"variant"`
		}
		a.do(t, "GET", "/products/lookup?code=8901234567890", nil, tok).must(t, 200).into(t, &res)
		if res.Product.ID != simple.ID {
			t.Fatalf("barcode lookup: %+v", res)
		}
		a.do(t, "GET", "/products/lookup?code=chai-250", nil, tok).must(t, 200).into(t, &res)
		if res.Variant.SKU != "CHAI-250" {
			t.Fatalf("sku lookup: %+v", res)
		}
		a.do(t, "GET", "/products/lookup?code=nope-123", nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("list: search, filter, sort, paginate", func(t *testing.T) {
		for i := 0; i < 5; i++ {
			a.do(t, "POST", "/products", map[string]any{"name": fmt.Sprintf("Bulk Item %02d", i), "unit_id": unit.ID, "status": "inactive",
				"variants": []map[string]any{{"standard_price": fmt.Sprintf("%d", 10+i)}}}, tok).must(t, 201)
		}
		type item struct {
			Name           string `json:"name"`
			DefaultVariant struct {
				StandardPrice string `json:"standard_price"`
			} `json:"default_variant"`
		}
		get := func(q string) ([]item, resp) {
			r := a.do(t, "GET", "/products?"+q, nil, tok).must(t, 200)
			var items []item
			r.into(t, &items)
			return items, r
		}
		items, _ := get("q=chai")
		if len(items) != 1 || items[0].Name != "Masala Chai 250g" {
			t.Fatalf("search by name: %+v", items)
		}
		if items, _ := get("q=SHIRT-BM"); len(items) != 1 {
			t.Fatalf("search by sku: %+v", items)
		}
		items, r := get("status=inactive&sort=-standard_price&page_size=2&page=1")
		if r.Meta.Total != 5 || r.Meta.TotalPages != 3 || len(items) != 2 || items[0].DefaultVariant.StandardPrice != "14.00" {
			t.Fatalf("filter/sort/page: %+v %+v", items, r.Meta)
		}
		a.do(t, "GET", "/products?sort=cost_price", nil, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "GET", "/products?status=deleted", nil, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("archive hides from list and lookup", func(t *testing.T) {
		a.do(t, "POST", "/products/"+simple.ID+"/archive", nil, tok).must(t, 204)
		a.do(t, "GET", "/products/lookup?code=CHAI-250", nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
		if total, _ := metaOf(t, a, tok, "q=chai"); total != 0 {
			t.Fatal("archived product listed")
		}
		if total, _ := metaOf(t, a, tok, "q=chai&archived=true"); total != 1 {
			t.Fatal("archived filter")
		}
		a.do(t, "POST", "/products/"+simple.ID+"/restore", nil, tok).must(t, 204)
	})

	t.Run("cost price is hidden and protected without products.cost.view", func(t *testing.T) {
		staffEmail := uniqueEmail("cashier")
		staff := a.signUp(t, staffEmail, "Cashier Home")
		addMember(t, o.Tenant.ID, staff.User.ID, "cashier")
		var sw session
		a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": o.Tenant.ID}, call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
		var p productDTO
		a.do(t, "GET", "/products/"+simple.ID, nil, call{token: sw.AccessToken}).must(t, 200).into(t, &p)
		if p.Variants[0].CostPrice != nil {
			t.Fatal("cashier sees cost price")
		}
		a.do(t, "POST", "/products", map[string]any{"name": "X", "unit_id": unit.ID,
			"variants": []map[string]any{{"standard_price": "1"}}}, call{token: sw.AccessToken}).code(t, 403, "FORBIDDEN")
	})

	t.Run("tenant isolation", func(t *testing.T) {
		other := a.signUp(t, uniqueEmail("prod-b"), "Other Shop")
		ot := call{token: other.AccessToken}
		a.do(t, "GET", "/products/"+simple.ID, nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "GET", "/products/lookup?code=8901234567890", nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
		// Another tenant's unit can't be referenced.
		a.do(t, "POST", "/products", map[string]any{"name": "X", "unit_id": unit.ID,
			"variants": []map[string]any{{"standard_price": "1"}}}, ot).code(t, 422, "VALIDATION_FAILED")
		// SKUs are unique per tenant only.
		u2, _ := catalogBasics(t, a, other.AccessToken)
		a.do(t, "POST", "/products", map[string]any{"name": "Chai", "unit_id": u2.ID,
			"variants": []map[string]any{{"sku": "CHAI-250", "barcode": "8901234567890", "standard_price": "1"}}}, ot).must(t, 201)
		if total, _ := metaOf(t, a, ot, ""); total != 1 {
			t.Fatalf("tenant B sees %d products", total)
		}
	})
}

// metaOf returns pagination totals for GET /products?q.
func metaOf(t *testing.T, a *app, c call, q string) (total, pages int) {
	t.Helper()
	r := a.do(t, "GET", "/products?"+q, nil, c).must(t, 200)
	return r.Meta.Total, r.Meta.TotalPages
}
