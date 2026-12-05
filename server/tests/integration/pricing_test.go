//go:build integration

package integration

import (
	"testing"

	"github.com/google/uuid"
)

type resolution struct {
	PricingDate  string  `json:"pricing_date"`
	PriceGroupID *string `json:"price_group_id"`
	Lines        []struct {
		VariantID        string  `json:"variant_id"`
		UnitPrice        string  `json:"unit_price"`
		StandardPrice    string  `json:"standard_price"`
		PriceSource      string  `json:"price_source"`
		PriceSourceRefID *string `json:"price_source_ref_id"`
		PriceSourceOwner *struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"price_source_owner"`
	} `json:"lines"`
}

type pricingFixture struct {
	a          *app
	tok        call
	b1, b2     string
	unit, kg   string
	prodA      productDTO
	varA, varB string
}

func newPricingFixture(t *testing.T) (*pricingFixture, session) {
	t.Helper()
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("price"), "Pricing Co")
	fx := &pricingFixture{a: a, tok: call{token: o.AccessToken}}
	var ent, br idv
	a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Pricing Co", "tax_regime": "unregistered"}, fx.tok).
		must(t, 201).into(t, &ent)
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "North", "code": "NORTH"}, fx.tok).
		must(t, 201).into(t, &br)
	fx.b1 = br.ID
	a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "South", "code": "SOUTH"}, fx.tok).
		must(t, 201).into(t, &br)
	fx.b2 = br.ID
	unit, _ := catalogBasics(t, a, o.AccessToken)
	fx.unit = unit.ID
	var kg idv
	a.do(t, "POST", "/units", map[string]any{"code": "KG", "name": "Kilogram", "decimals_allowed": 3}, fx.tok).must(t, 201).into(t, &kg)
	fx.kg = kg.ID
	a.do(t, "POST", "/products", map[string]any{"name": "Rice 1kg", "unit_id": fx.unit,
		"variants": []map[string]any{{"sku": "RICE-1", "standard_price": "100"}}}, fx.tok).must(t, 201).into(t, &fx.prodA)
	fx.varA = fx.prodA.Variants[0].ID
	var b productDTO
	a.do(t, "POST", "/products", map[string]any{"name": "Salt", "unit_id": fx.unit,
		"variants": []map[string]any{{"sku": "SALT-1", "standard_price": "20"}}}, fx.tok).must(t, 201).into(t, &b)
	fx.varB = b.Variants[0].ID
	return fx, o
}

func (fx *pricingFixture) resolve(t *testing.T, c call, body map[string]any) resolution {
	t.Helper()
	if body["variant_ids"] == nil {
		body["variant_ids"] = []string{fx.varA, fx.varB}
	}
	if body["branch_id"] == nil {
		body["branch_id"] = fx.b1
	}
	if body["channel"] == nil {
		body["channel"] = "retail"
	}
	var res resolution
	fx.a.do(t, "POST", "/pricing/resolve", body, c).must(t, 200).into(t, &res)
	return res
}

// expect checks line 0 (variant A) and that variant B stays at standard.
func expect(t *testing.T, res resolution, price, source, owner string) {
	t.Helper()
	l := res.Lines[0]
	if l.UnitPrice != price || l.PriceSource != source {
		t.Fatalf("A: got %s from %s, want %s from %s", l.UnitPrice, l.PriceSource, price, source)
	}
	if owner != "" && (l.PriceSourceOwner == nil || l.PriceSourceOwner.Name != owner) {
		t.Fatalf("A: owner %+v, want %s", l.PriceSourceOwner, owner)
	}
	if source == "standard" && l.PriceSourceRefID != nil {
		t.Fatal("standard price has a ref id")
	}
	if source != "standard" && l.PriceSourceRefID == nil {
		t.Fatal("missing price_source_ref_id")
	}
	if b := res.Lines[1]; b.UnitPrice != "20.00" || b.PriceSource != "standard" {
		t.Fatalf("B: %+v", b)
	}
}

func TestPricingResolution(t *testing.T) {
	fx, o := newPricingFixture(t)
	a, tok := fx.a, fx.tok
	on := func(date string, extra map[string]any) map[string]any {
		m := map[string]any{"pricing_date": date}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	t.Run("standard price when nothing else applies", func(t *testing.T) {
		res := fx.resolve(t, tok, on("2026-03-01", nil))
		expect(t, res, "100.00", "standard", "")
		if res.PricingDate != "2026-03-01" {
			t.Fatalf("date %s", res.PricingDate)
		}
	})

	// Price lists: winner = highest priority → latest effective_from → highest sequence.
	mk := func(name string, priority int, channel, from string, price string, extra map[string]any) idv {
		body := map[string]any{"name": name, "priority": priority, "channel": channel, "effective_from": from}
		for k, v := range extra {
			body[k] = v
		}
		var l idv
		a.do(t, "POST", "/price-lists", body, tok).must(t, 201).into(t, &l)
		a.do(t, "PUT", "/price-lists/"+l.ID+"/items", map[string]any{"items": []map[string]any{
			{"variant_id": fx.varA, "price": price}}}, tok).must(t, 200)
		return l
	}

	t.Run("price lists: priority, channel, effective date, sequence, branch, status", func(t *testing.T) {
		mk("Base", 0, "all", "2026-01-01", "90", nil)
		expect(t, fx.resolve(t, tok, on("2026-03-01", nil)), "90.00", "price_list", "Base")
		expect(t, fx.resolve(t, tok, on("2025-12-31", nil)), "100.00", "standard", "") // not yet effective

		mk("Retail P5", 5, "retail", "2026-01-01", "85", nil)
		expect(t, fx.resolve(t, tok, on("2026-03-01", nil)), "85.00", "price_list", "Retail P5")
		expect(t, fx.resolve(t, tok, on("2026-03-01", map[string]any{"channel": "bulk"})), "90.00", "price_list", "Base")

		// Same priority: the later effective_from wins once it is in force.
		mk("Retail P5 June", 5, "retail", "2026-06-01", "84", nil)
		expect(t, fx.resolve(t, tok, on("2026-03-01", nil)), "85.00", "price_list", "Retail P5")
		expect(t, fx.resolve(t, tok, on("2026-06-15", nil)), "84.00", "price_list", "Retail P5 June")

		// Same priority and date: the highest sequence wins (auto-assigned sequences grow).
		mk("Retail P5 June B", 5, "retail", "2026-06-01", "83", nil)
		expect(t, fx.resolve(t, tok, on("2026-06-15", nil)), "83.00", "price_list", "Retail P5 June B")
		var lists []struct {
			Name     string `json:"name"`
			Sequence int    `json:"sequence"`
		}
		a.do(t, "GET", "/price-lists", nil, tok).must(t, 200).into(t, &lists)
		a.do(t, "POST", "/price-lists", map[string]any{"name": "Dup seq", "sequence": lists[0].Sequence}, tok).
			code(t, 409, "DUPLICATE_SEQUENCE")
		// An explicitly higher sequence on the older-named list flips the tie.
		var low idv
		a.do(t, "POST", "/price-lists", map[string]any{"name": "Retail P5 June C", "priority": 5, "channel": "retail",
			"effective_from": "2026-06-01", "sequence": 999}, tok).must(t, 201).into(t, &low)
		a.do(t, "PUT", "/price-lists/"+low.ID+"/items", map[string]any{"items": []map[string]any{
			{"variant_id": fx.varA, "price": "82"}}}, tok).must(t, 200)
		expect(t, fx.resolve(t, tok, on("2026-06-15", nil)), "82.00", "price_list", "Retail P5 June C")

		// Branch-restricted list applies only in its branches.
		south := mk("South promo", 100, "all", "2026-01-01", "70", map[string]any{"branch_ids": []string{fx.b2}})
		expect(t, fx.resolve(t, tok, on("2026-06-15", nil)), "82.00", "price_list", "Retail P5 June C")
		expect(t, fx.resolve(t, tok, on("2026-06-15", map[string]any{"branch_id": fx.b2})), "70.00", "price_list", "South promo")

		// Inactive and archived lists don't apply.
		var sl struct {
			Version int `json:"version"`
		}
		a.do(t, "GET", "/price-lists/"+south.ID, nil, tok).must(t, 200).into(t, &sl)
		a.do(t, "PATCH", "/price-lists/"+south.ID, map[string]any{"status": "inactive", "version": sl.Version}, tok).must(t, 200)
		expect(t, fx.resolve(t, tok, on("2026-06-15", map[string]any{"branch_id": fx.b2})), "82.00", "price_list", "Retail P5 June C")
		a.do(t, "POST", "/price-lists/"+low.ID+"/archive", nil, tok).must(t, 204)
		expect(t, fx.resolve(t, tok, on("2026-06-15", nil)), "83.00", "price_list", "Retail P5 June B")

		// A closed window ([from, to)) stops applying on its end date.
		mk("January only", 500, "all", "2026-01-01", "60", map[string]any{"effective_to": "2026-02-01"})
		expect(t, fx.resolve(t, tok, on("2026-01-31", nil)), "60.00", "price_list", "January only")
		expect(t, fx.resolve(t, tok, on("2026-02-01", nil)), "85.00", "price_list", "Retail P5")
	})

	// A customer in a price group, with prices at every level.
	var pg idv
	a.do(t, "POST", "/price-groups", map[string]any{"name": "Wholesale"}, tok).must(t, 201).into(t, &pg)
	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Big Buyer", "price_group_id": pg.ID}, tok).must(t, 201).into(t, &cust)
	{
		// The customer list filters by price group ("which customers use this group").
		var other customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Walk-in Regular"}, tok).must(t, 201).into(t, &other)
		var inGroup []customerDTO
		a.do(t, "GET", "/customers?price_group_id="+pg.ID, nil, tok).must(t, 200).into(t, &inGroup)
		if len(inGroup) != 1 || inGroup[0].ID != cust.ID {
			t.Fatalf("price_group_id filter: got %+v", inGroup)
		}
		a.do(t, "GET", "/customers?price_group_id=nope", nil, tok).code(t, 422, "VALIDATION_FAILED")
	}
	withCust := func(date string, extra map[string]any) map[string]any {
		m := on(date, extra)
		m["customer_id"] = cust.ID
		return m
	}
	type entry struct {
		ID string `json:"id"`
	}

	t.Run("price group beats any price list; branch-specific beats all-branches", func(t *testing.T) {
		var all entry
		a.do(t, "POST", "/price-groups/"+pg.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "65",
			"effective_from": "2026-01-01"}, tok).must(t, 201).into(t, &all)
		res := fx.resolve(t, tok, withCust("2026-01-15", nil))
		expect(t, res, "65.00", "price_group", "Wholesale")
		if res.PriceGroupID == nil || *res.PriceGroupID != pg.ID || *res.Lines[0].PriceSourceRefID != all.ID {
			t.Fatalf("group context: %+v", res)
		}
		// Walk-in sales ignore customer-level prices.
		expect(t, fx.resolve(t, tok, on("2026-01-15", nil)), "60.00", "price_list", "January only")

		// A branch-specific group price overlapping the all-branches one is a different scope: allowed.
		a.do(t, "POST", "/price-groups/"+pg.ID+"/prices", map[string]any{"variant_id": fx.varA, "branch_id": fx.b1,
			"price": "63", "effective_from": "2026-01-01"}, tok).must(t, 201)
		expect(t, fx.resolve(t, tok, withCust("2026-01-15", nil)), "63.00", "price_group", "Wholesale")
		expect(t, fx.resolve(t, tok, withCust("2026-01-15", map[string]any{"branch_id": fx.b2})), "65.00", "price_group", "Wholesale")
	})

	t.Run("same-scope overlap is rejected; adjacent windows are fine", func(t *testing.T) {
		var all []struct {
			ID     string `json:"id"`
			Branch *struct {
				ID string `json:"id"`
			} `json:"branch"`
		}
		a.do(t, "GET", "/price-groups/"+pg.ID+"/prices?sort=effective_from", nil, tok).must(t, 200).into(t, &all)
		var allBranches string
		for _, e := range all {
			if e.Branch == nil {
				allBranches = e.ID
			}
		}
		r := a.do(t, "POST", "/price-groups/"+pg.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "64",
			"effective_from": "2026-05-01"}, tok)
		r.code(t, 409, "PRICE_OVERLAP")
		if r.Error.Details["conflicting_id"] != allBranches {
			t.Fatalf("conflict details: %v", r.Error.Details)
		}
		// End the old window on 2026-05-01, then start the new one that day.
		a.do(t, "PUT", "/price-groups/"+pg.ID+"/prices/"+allBranches, map[string]any{"price": "65",
			"effective_from": "2026-01-01", "effective_to": "2026-05-01"}, tok).must(t, 200)
		a.do(t, "POST", "/price-groups/"+pg.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "64",
			"effective_from": "2026-05-01"}, tok).must(t, 201)
		expect(t, fx.resolve(t, tok, withCust("2026-04-30", map[string]any{"branch_id": fx.b2})), "65.00", "price_group", "Wholesale")
		expect(t, fx.resolve(t, tok, withCust("2026-05-01", map[string]any{"branch_id": fx.b2})), "64.00", "price_group", "Wholesale")
		// Moving the variant of a price isn't allowed.
		a.do(t, "PUT", "/price-groups/"+pg.ID+"/prices/"+allBranches, map[string]any{"variant_id": fx.varB, "price": "1",
			"effective_from": "2026-01-01", "effective_to": "2026-05-01"}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("customer price beats everything; overlaps across levels are allowed", func(t *testing.T) {
		var cp entry
		a.do(t, "POST", "/customers/"+cust.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "55.5",
			"effective_from": "2026-03-01", "effective_to": "2026-09-01"}, tok).must(t, 201).into(t, &cp)
		res := fx.resolve(t, tok, withCust("2026-03-01", nil))
		expect(t, res, "55.50", "customer_price", "")
		if *res.Lines[0].PriceSourceRefID != cp.ID {
			t.Fatalf("ref %v, want %s", *res.Lines[0].PriceSourceRefID, cp.ID)
		}
		// Outside its window the group price applies again.
		expect(t, fx.resolve(t, tok, withCust("2026-09-01", nil)), "63.00", "price_group", "Wholesale")
		a.do(t, "POST", "/customers/"+cust.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "50",
			"effective_from": "2026-08-01"}, tok).code(t, 409, "PRICE_OVERLAP")
		// Branch-specific customer price beats the customer's all-branches one.
		a.do(t, "POST", "/customers/"+cust.ID+"/prices", map[string]any{"variant_id": fx.varA, "branch_id": fx.b2,
			"price": "54", "effective_from": "2026-03-01"}, tok).must(t, 201)
		expect(t, fx.resolve(t, tok, withCust("2026-04-01", map[string]any{"branch_id": fx.b2})), "54.00", "customer_price", "")
		expect(t, fx.resolve(t, tok, withCust("2026-04-01", nil)), "55.50", "customer_price", "")
		// Deleting the price falls back to the next level.
		a.do(t, "DELETE", "/customers/"+cust.ID+"/prices/"+cp.ID, nil, tok).must(t, 204)
		expect(t, fx.resolve(t, tok, withCust("2026-04-01", nil)), "63.00", "price_group", "Wholesale")
	})

	t.Run("archived variant, bad input, duplicates keep request order", func(t *testing.T) {
		res := fx.resolve(t, tok, on("2026-04-01", map[string]any{"variant_ids": []string{fx.varA, fx.varB, fx.varA}}))
		if len(res.Lines) != 3 || res.Lines[2].VariantID != fx.varA || res.Lines[1].VariantID != fx.varB {
			t.Fatalf("order: %+v", res.Lines)
		}
		r := a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": fx.b1, "channel": "retail",
			"variant_ids": []string{fx.varA, uuid.NewString()}}, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		if f, _ := r.Error.Details["fields"].(map[string]any); f["variant_ids[1]"] == nil {
			t.Fatalf("fields: %v", r.Error.Details)
		}
		a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": fx.b1, "channel": "online",
			"variant_ids": []string{fx.varA}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": uuid.NewString(), "channel": "retail",
			"variant_ids": []string{fx.varA}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": fx.b1, "channel": "retail", "customer_id": uuid.NewString(),
			"variant_ids": []string{fx.varA}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("price list items: upsert replaces, validates, deletes", func(t *testing.T) {
		var l struct {
			ID        string `json:"id"`
			ItemCount int    `json:"item_count"`
		}
		a.do(t, "POST", "/price-lists", map[string]any{"name": "Items test", "priority": -5}, tok).must(t, 201).into(t, &l)
		items := func(rows ...map[string]any) resp {
			return a.do(t, "PUT", "/price-lists/"+l.ID+"/items", map[string]any{"items": rows}, tok)
		}
		items(map[string]any{"variant_id": fx.varA, "price": "1"}, map[string]any{"variant_id": fx.varA, "price": "2"}).
			code(t, 422, "VALIDATION_FAILED")
		items(map[string]any{"variant_id": uuid.NewString(), "price": "1"}).code(t, 422, "VALIDATION_FAILED")
		items(map[string]any{"variant_id": fx.varA, "price": "-1"}).code(t, 422, "VALIDATION_FAILED")
		items(map[string]any{"variant_id": fx.varA, "price": "11"}, map[string]any{"variant_id": fx.varB, "price": "12"}).must(t, 200)
		items(map[string]any{"variant_id": fx.varB, "price": "13.25"}).must(t, 200)
		var rows []struct {
			ID      string `json:"id"`
			Price   string `json:"price"`
			Variant struct {
				SKU string `json:"sku"`
			} `json:"variant"`
		}
		r := a.do(t, "GET", "/price-lists/"+l.ID+"/items?sort=sku", nil, tok).must(t, 200)
		r.into(t, &rows)
		if len(rows) != 2 || rows[1].Variant.SKU != "SALT-1" || rows[1].Price != "13.25" || r.Meta.Total != 2 {
			t.Fatalf("items: %+v", rows)
		}
		a.do(t, "DELETE", "/price-lists/"+l.ID+"/items/"+rows[0].ID, nil, tok).must(t, 204)
		a.do(t, "DELETE", "/price-lists/"+l.ID+"/items/"+rows[0].ID, nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "GET", "/price-lists/"+l.ID, nil, tok).must(t, 200).into(t, &l)
		if l.ItemCount != 1 {
			t.Fatalf("item_count %d", l.ItemCount)
		}
	})

	t.Run("product unit can't change while priced", func(t *testing.T) {
		var p productDTO
		a.do(t, "GET", "/products/"+fx.prodA.ID, nil, tok).must(t, 200).into(t, &p)
		a.do(t, "PATCH", "/products/"+p.ID, map[string]any{"name": "Rice 1kg", "unit_id": fx.kg, "version": p.Version}, tok).
			code(t, 409, "UNIT_IN_USE")
	})

	t.Run("price groups: archive rules and customer assignment", func(t *testing.T) {
		a.do(t, "POST", "/price-groups/"+pg.ID+"/archive", nil, tok).code(t, 409, "IN_USE")
		a.do(t, "POST", "/price-groups", map[string]any{"name": "wholesale"}, tok).code(t, 409, "DUPLICATE_NAME")
		var spare idv
		a.do(t, "POST", "/price-groups", map[string]any{"name": "Spare"}, tok).must(t, 201).into(t, &spare)
		a.do(t, "POST", "/price-groups/"+spare.ID+"/archive", nil, tok).must(t, 204)
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "price_group_id": spare.ID}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/price-groups/"+spare.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "1"}, tok).
			code(t, 409, "ARCHIVED")

		// Changing an approved customer's price group is an approver decision.
		sales := call{token: staffToken(t, a, o, "salesperson")}
		var c customerDTO
		a.do(t, "GET", "/customers/"+cust.ID, nil, tok).must(t, 200).into(t, &c)
		a.do(t, "PATCH", "/customers/"+cust.ID, map[string]any{"price_group_id": nil, "version": c.Version}, sales).
			code(t, 403, "FORBIDDEN")
		a.do(t, "PATCH", "/customers/"+cust.ID, map[string]any{"price_group_id": nil, "version": c.Version}, tok).must(t, 200)
		expect(t, fx.resolve(t, tok, withCust("2026-04-01", nil)), "85.00", "price_list", "Retail P5")
	})
}

func TestPricingAccess(t *testing.T) {
	fx, o := newPricingFixture(t)
	a, tok := fx.a, fx.tok

	// A cashier limited to the North branch.
	staff := a.signUp(t, uniqueEmail("pcash"), "Cashier home")
	addMember(t, o.Tenant.ID, staff.User.ID, "cashier", fx.b1)
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": o.Tenant.ID}, call{token: staff.AccessToken}).
		must(t, 200).into(t, &sw)
	cashier := call{token: sw.AccessToken}

	expect(t, fx.resolve(t, cashier, map[string]any{}), "100.00", "standard", "")
	a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": fx.b2, "channel": "retail",
		"variant_ids": []string{fx.varA}}, cashier).code(t, 403, "BRANCH_ACCESS_DENIED")
	a.do(t, "POST", "/price-lists", map[string]any{"name": "Nope"}, cashier).code(t, 403, "FORBIDDEN")
	a.do(t, "GET", "/price-lists", nil, cashier).must(t, 200)

	// Tenant isolation: another tenant can't see or use these records.
	var cust customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Iso"}, tok).must(t, 201).into(t, &cust)
	var pg idv
	a.do(t, "POST", "/price-groups", map[string]any{"name": "Iso group"}, tok).must(t, 201).into(t, &pg)
	other := a.signUp(t, uniqueEmail("price-b"), "Other Co")
	ot := call{token: other.AccessToken}
	a.do(t, "GET", "/customers/"+cust.ID+"/prices", nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "GET", "/price-groups/"+pg.ID, nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "POST", "/price-groups/"+pg.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "1"}, ot).
		code(t, 404, "RESOURCE_NOT_FOUND")
	a.do(t, "POST", "/customers", map[string]any{"name": "X", "price_group_id": pg.ID}, ot).code(t, 422, "VALIDATION_FAILED")
	// Tenant A's branch and variants are unknown to tenant B.
	a.do(t, "POST", "/pricing/resolve", map[string]any{"branch_id": fx.b1, "channel": "retail",
		"variant_ids": []string{fx.varA}}, ot).code(t, 422, "VALIDATION_FAILED")
	var otherPG idv
	a.do(t, "POST", "/price-groups", map[string]any{"name": "Mine"}, ot).must(t, 201).into(t, &otherPG)
	a.do(t, "POST", "/price-groups/"+otherPG.ID+"/prices", map[string]any{"variant_id": fx.varA, "price": "1"}, ot).
		code(t, 422, "VALIDATION_FAILED")
}
