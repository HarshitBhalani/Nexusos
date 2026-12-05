package dataio

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/catalog"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

// One row = one variant, keyed by SKU. A new SKU creates a simple product
// (one variant); products with several variants are created in the app and
// can then be updated by import.
type productsKind struct{}

var (
	skuPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$`)
	barcodePattern = regexp.MustCompile(`^[A-Za-z0-9-]{4,48}$`)
)

func (productsKind) columns(c Caller) []column {
	cols := []column{
		{Key: "sku", Header: "SKU", Required: true, Help: "Unique code of the item. An existing SKU updates that item; a new one creates a product."},
		{Key: "name", Header: "Name", Required: true, Help: "Product name (required for new products)."},
		{Key: "variant_name", Header: "Variant name", Export: true, Help: "Shown in exports for products with variants; ignored on import."},
		{Key: "unit", Header: "Unit", Required: true, Help: "Unit code, e.g. PCS or KG (required for new products)."},
		{Key: "category", Header: "Category", Help: "Category name, or a path like \"Beverages > Tea\" when names repeat."},
		{Key: "brand", Header: "Brand", Help: "Brand name."},
		{Key: "tax_class", Header: "Tax class", Help: "Tax class name, e.g. \"GST 18%\"."},
		{Key: "standard_price", Header: "Standard price", Required: true, Numeric: true, Help: "Selling price (required for new products)."},
		{Key: "mrp", Header: "MRP", Numeric: true, Help: "Maximum retail price."},
		{Key: "cost_price", Header: "Cost price", Numeric: true, CostOnly: true, Help: "Purchase cost."},
		{Key: "barcode", Header: "Barcode", Help: "4–48 letters, digits or hyphens; unique."},
		{Key: "track_stock", Header: "Track stock", Help: "yes or no (default yes)."},
		{Key: "status", Header: "Status", Help: "active or inactive (default active)."},
		{Key: "description", Header: "Description", Help: "Up to 4000 characters."},
	}
	if c.CanSeeCost {
		return cols
	}
	out := cols[:0:0]
	for _, col := range cols {
		if !col.CostOnly {
			out = append(out, col)
		}
	}
	return out
}

func (productsKind) options(context.Context, pgx.Tx, map[string]any) (map[string]any, error) {
	return map[string]any{}, nil
}

type productLookups struct {
	units      map[string]uuid.UUID // upper(code)
	catPaths   map[string]uuid.UUID // lower("a > b")
	catNames   nameIndex
	catPathOf  map[uuid.UUID]string // display path, for exports
	brands     nameIndex
	taxClasses nameIndex
}

func loadProductLookups(ctx context.Context, tx pgx.Tx) (*productLookups, error) {
	lk := &productLookups{units: map[string]uuid.UUID{}, catPaths: map[string]uuid.UUID{}, catPathOf: map[uuid.UUID]string{}}
	rows, err := tx.Query(ctx, `SELECT id, code FROM units WHERE archived_at IS NULL`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		var code string
		if err := rows.Scan(&id, &code); err != nil {
			rows.Close()
			return nil, err
		}
		lk.units[strings.ToUpper(code)] = id
	}
	rows.Close()

	type cat struct {
		name   string
		parent *uuid.UUID
		live   bool
	}
	cats := map[uuid.UUID]cat{}
	rows, err = tx.Query(ctx, `SELECT id, name, parent_id, archived_at IS NULL FROM categories`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id uuid.UUID
		var c cat
		if err := rows.Scan(&id, &c.name, &c.parent, &c.live); err != nil {
			rows.Close()
			return nil, err
		}
		cats[id] = c
	}
	rows.Close()
	lk.catNames = nameIndex{}
	for id, c := range cats {
		parts := []string{c.name}
		for p, depth := c.parent, 0; p != nil && depth < 10; depth++ {
			pc := cats[*p]
			parts = append([]string{pc.name}, parts...)
			p = pc.parent
		}
		path := strings.Join(parts, " > ")
		lk.catPathOf[id] = path
		if c.live {
			lk.catPaths[strings.ToLower(path)] = id
			k := strings.ToLower(c.name)
			lk.catNames[k] = append(lk.catNames[k], id)
		}
	}
	if lk.brands, err = loadNames(ctx, tx, `SELECT id, name FROM brands WHERE archived_at IS NULL`); err != nil {
		return nil, err
	}
	if lk.taxClasses, err = loadNames(ctx, tx, `SELECT id, name FROM tax_classes WHERE archived_at IS NULL`); err != nil {
		return nil, err
	}
	return lk, nil
}

func (productsKind) lookups(ctx context.Context, tx pgx.Tx, _ ImportJob) (any, error) {
	return loadProductLookups(ctx, tx)
}

func (lk *productLookups) category(cell string, f httpx.FieldErrors) *uuid.UUID {
	if cell == "" {
		return nil
	}
	if strings.Contains(cell, ">") {
		parts := strings.Split(cell, ">")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if id, ok := lk.catPaths[strings.ToLower(strings.Join(parts, " > "))]; ok {
			return &id
		}
		f.Add("category", "No category with the path \""+cell+"\".")
		return nil
	}
	id, _ := lk.catNames.find(cell, "category", "category", f)
	if f["category"] != "" && len(lk.catNames[strings.ToLower(cell)]) > 1 {
		f["category"] = "Several categories are named \"" + cell + "\"; use the full path, e.g. \"Parent > " + cell + "\"."
	}
	return id
}

// productRow is a parsed products row. Nil fields were empty: on create they
// take defaults, on update they keep the current value.
type productRow struct {
	productID, variantID               *uuid.UUID
	sku, name, description             string
	unitID, categoryID, brandID, taxID *uuid.UUID
	price, mrp, cost                   *decimal.Decimal
	barcode                            *string
	trackStock                         *bool
	status                             *string
}

func (productsKind) parse(ctx context.Context, tx pgx.Tx, lkAny any, job ImportJob, d map[string]string) parsed {
	lk := lkAny.(*productLookups)
	f := httpx.FieldErrors{}
	p := parsed{errs: f, keyCol: "sku"}
	r := productRow{sku: d["sku"], name: d["name"], description: d["description"]}
	switch {
	case r.sku == "":
		f.Add("sku", "Required.")
		return p
	case !skuPattern.MatchString(r.sku):
		f.Add("sku", "1–40 letters, digits and . _ / - (starting with a letter or digit).")
		return p
	}
	p.key = "sku:" + strings.ToUpper(r.sku)

	var pid, vid uuid.UUID
	var archived *time.Time
	err := tx.QueryRow(ctx, `SELECT v.product_id, v.id, coalesce(p.archived_at, v.archived_at)
		FROM product_variants v JOIN products p ON p.id = v.product_id WHERE upper(v.sku) = upper($1)`, r.sku).
		Scan(&pid, &vid, &archived)
	switch {
	case err == nil && archived != nil:
		f.Add("sku", "This SKU belongs to an archived product or variant; restore it first.")
	case err == nil:
		r.productID, r.variantID = &pid, &vid
		p.match = &vid
	case !errors.Is(err, pgx.ErrNoRows):
		f.Add("sku", "Could not be checked; try again.")
	}
	create := p.match == nil

	if create && r.name == "" {
		f.Add("name", "Required for a new product.")
	} else if utf8.RuneCountInString(r.name) > 200 {
		f.Add("name", "Use at most 200 characters.")
	}
	if create && d["variant_name"] != "" {
		f.Add("variant_name", "Products with variants can't be created by import; create them in the app.")
	}
	if u := d["unit"]; u != "" {
		if id, ok := lk.units[strings.ToUpper(u)]; ok {
			r.unitID = &id
		} else {
			f.Add("unit", "No unit with the code \""+u+"\".")
		}
	} else if create {
		f.Add("unit", "Required for a new product.")
	}
	r.categoryID = lk.category(d["category"], f)
	r.brandID, _ = lk.brands.find(d["brand"], "brand", "brand", f)
	r.taxID, _ = lk.taxClasses.find(d["tax_class"], "tax_class", "tax class", f)
	r.price = parseMoney(d["standard_price"], "standard_price", money.Price, f)
	if create && d["standard_price"] == "" {
		f.Add("standard_price", "Required for a new product.")
	}
	r.mrp = parseMoney(d["mrp"], "mrp", money.Price, f)
	r.cost = parseMoney(d["cost_price"], "cost_price", money.Price, f)
	if b := d["barcode"]; b != "" {
		if !barcodePattern.MatchString(b) {
			f.Add("barcode", "4–48 letters, digits or hyphens.")
		} else {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM product_variants WHERE barcode = $1 AND id IS DISTINCT FROM $2)`,
				b, r.variantID).Scan(&taken); err == nil && taken {
				f.Add("barcode", "Another item already has this barcode.")
			}
			r.barcode = &b
		}
	}
	r.trackStock = parseBool(d["track_stock"], "track_stock", f)
	r.status = oneOf(d["status"], "status", []string{"active", "inactive"}, f)
	if utf8.RuneCountInString(r.description) > 4000 {
		f.Add("description", "Use at most 4000 characters.")
	}
	p.input = r
	return p
}

func (productsKind) apply(ctx context.Context, s *Service, job ImportJob, p parsed) outcome {
	r := p.input.(productRow)
	c := catalog.Caller{CanSeeCost: job.caller.CanSeeCost}
	fail := func(err error) outcome {
		msg, fields := userMessage(err)
		return outcome{status: "failed", message: msg, errs: fields}
	}
	if r.variantID == nil {
		in := catalog.ProductInput{Name: r.name, Description: strPtr(r.description), CategoryID: r.categoryID,
			BrandID: r.brandID, UnitID: *r.unitID, TaxClassID: r.taxID, TrackStock: r.trackStock, Status: r.status,
			Variants: []catalog.VariantInput{{SKU: r.sku, Barcode: r.barcode, StandardPrice: r.price.String(),
				MRP: decStr(r.mrp), CostPrice: decStr(r.cost)}}}
		prod, err := s.catalog.CreateProduct(ctx, in, c)
		if err != nil {
			return fail(err)
		}
		return outcome{status: "committed", target: &prod.Variants[0].ID, message: "Created."}
	}

	prod, err := s.catalog.Product(ctx, *r.productID, c)
	if err != nil {
		return fail(err)
	}
	var v *catalog.Variant
	for i := range prod.Variants {
		if prod.Variants[i].ID == *r.variantID {
			v = &prod.Variants[i]
		}
	}
	if v == nil {
		return outcome{status: "failed", message: "The item changed while importing; validate the file again."}
	}
	changed := false

	// Product-level fields.
	pin := catalog.ProductInput{Name: prod.Name, Description: &prod.Description, UnitID: prod.Unit.ID,
		HasVariants: prod.HasVariants, TrackStock: &prod.TrackStock, Status: &prod.Status, Version: &prod.Version}
	refID := func(ref *catalog.Ref) *uuid.UUID {
		if ref == nil {
			return nil
		}
		return &ref.ID
	}
	pin.CategoryID, pin.BrandID, pin.TaxClassID = refID(prod.Category), refID(prod.Brand), refID(prod.TaxClass)
	set := func(dst **uuid.UUID, v *uuid.UUID) {
		if v != nil && !sameID(*dst, v) {
			*dst, changed = v, true
		}
	}
	if r.name != "" && r.name != prod.Name {
		pin.Name, changed = r.name, true
	}
	if r.description != "" && r.description != prod.Description {
		pin.Description, changed = &r.description, true
	}
	if r.unitID != nil && *r.unitID != prod.Unit.ID {
		pin.UnitID, changed = *r.unitID, true
	}
	set(&pin.CategoryID, r.categoryID)
	set(&pin.BrandID, r.brandID)
	set(&pin.TaxClassID, r.taxID)
	if r.trackStock != nil && *r.trackStock != prod.TrackStock {
		pin.TrackStock, changed = r.trackStock, true
	}
	if r.status != nil && *r.status != prod.Status {
		pin.Status, changed = r.status, true
	}
	productChanged := changed
	if productChanged {
		if prod, err = s.catalog.UpdateProduct(ctx, prod.ID, pin, c); err != nil {
			return fail(err)
		}
		for i := range prod.Variants {
			if prod.Variants[i].ID == *r.variantID {
				v = &prod.Variants[i]
			}
		}
	}

	// Variant-level fields. A cost the caller can't see is kept by the service.
	vin := catalog.VariantInput{Name: v.Name, SKU: v.SKU, Barcode: v.Barcode, Attributes: v.Attributes,
		StandardPrice: v.StandardPrice, MRP: v.MRP, CostPrice: v.CostPrice, Status: &v.Status, Version: &v.Version}
	variantChanged := false
	if r.price != nil && !sameMoney(decStr(r.price), &v.StandardPrice) {
		vin.StandardPrice, variantChanged = r.price.String(), true
	}
	if r.mrp != nil && !sameMoney(decStr(r.mrp), v.MRP) {
		vin.MRP, variantChanged = decStr(r.mrp), true
	}
	if r.cost != nil && !sameMoney(decStr(r.cost), v.CostPrice) {
		vin.CostPrice, variantChanged = decStr(r.cost), true
	}
	if r.barcode != nil && !sameStr(r.barcode, v.Barcode) {
		vin.Barcode, variantChanged = r.barcode, true
	}
	if variantChanged {
		if _, err := s.catalog.UpdateVariant(ctx, prod.ID, v.ID, vin, c); err != nil {
			return fail(err)
		}
	}
	if !productChanged && !variantChanged {
		return outcome{status: "skipped", target: r.variantID, message: "No changes."}
	}
	return outcome{status: "committed", target: r.variantID, message: "Updated."}
}

func (k productsKind) export(ctx context.Context, tx pgx.Tx, params map[string]any, c Caller) (sheet.Sheet, error) {
	lk, err := loadProductLookups(ctx, tx)
	if err != nil {
		return sheet.Sheet{}, err
	}
	where := `WHERE p.archived_at IS NULL AND v.archived_at IS NULL`
	if inc, _ := params["include_archived"].(bool); inc {
		where = ``
	}
	rows, err := tx.Query(ctx, `
		SELECT v.sku, p.name, v.name, u.code, p.category_id, b.name, t.name, v.standard_price::text, v.mrp::text,
		       v.cost_price::text, v.barcode, p.track_stock, p.status, p.description
		FROM products p
		JOIN product_variants v ON v.product_id = p.id
		JOIN units u ON u.id = p.unit_id
		LEFT JOIN brands b ON b.id = p.brand_id
		LEFT JOIN tax_classes t ON t.id = p.tax_class_id
		`+where+` ORDER BY lower(p.name), p.id, v.is_default DESC, lower(v.name), v.id`)
	if err != nil {
		return sheet.Sheet{}, err
	}
	defer rows.Close()
	cols := k.columns(c)
	sh := sheet.Sheet{Name: "Products"}
	for _, col := range cols {
		sh.Header = append(sh.Header, col.Header)
		sh.Numeric = append(sh.Numeric, col.Numeric)
	}
	for rows.Next() {
		var sku, name, vname, unit, price, status, desc string
		var cat *uuid.UUID
		var brand, tax, mrp, cost, barcode *string
		var track bool
		if err := rows.Scan(&sku, &name, &vname, &unit, &cat, &brand, &tax, &price, &mrp, &cost, &barcode, &track, &status, &desc); err != nil {
			return sheet.Sheet{}, err
		}
		catPath := ""
		if cat != nil {
			catPath = lk.catPathOf[*cat]
		}
		vals := map[string]string{"sku": sku, "name": name, "variant_name": vname, "unit": unit, "category": catPath,
			"brand": deref(brand), "tax_class": deref(tax), "standard_price": money.FormatDB(price), "mrp": fmtMoney(mrp),
			"cost_price": fmtMoney(cost), "barcode": deref(barcode), "track_stock": yesNo(track), "status": status,
			"description": desc}
		row := make([]string, len(cols))
		for i, col := range cols {
			row[i] = vals[col.Key]
		}
		sh.Rows = append(sh.Rows, row)
	}
	return sh, rows.Err()
}
