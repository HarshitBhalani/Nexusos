package catalog

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// ───────────────────────────── Types ─────────────────────────────

type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type UnitRef struct {
	ID              uuid.UUID `json:"id"`
	Code            string    `json:"code"`
	DecimalsAllowed int       `json:"decimals_allowed"`
}

type Variant struct {
	ID            uuid.UUID         `json:"id"`
	Name          string            `json:"name"`
	SKU           string            `json:"sku"`
	Barcode       *string           `json:"barcode"`
	Attributes    map[string]string `json:"attributes"`
	StandardPrice string            `json:"standard_price"`
	MRP           *string           `json:"mrp"`
	// CostPrice is null when the caller lacks products.cost.view.
	CostPrice  *string    `json:"cost_price"`
	IsDefault  bool       `json:"is_default"`
	Status     string     `json:"status"`
	ArchivedAt *time.Time `json:"archived_at"`
	Version    int        `json:"version"`
}

type Product struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Category    *Ref       `json:"category"`
	Brand       *Ref       `json:"brand"`
	Unit        UnitRef    `json:"unit"`
	TaxClass    *Ref       `json:"tax_class"`
	HasVariants bool       `json:"has_variants"`
	TrackStock  bool       `json:"track_stock"`
	Status      string     `json:"status"`
	ArchivedAt  *time.Time `json:"archived_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Version     int        `json:"version"`
	Variants    []Variant  `json:"variants"`
}

type ProductListItem struct {
	ID             uuid.UUID `json:"id"`
	Name           string    `json:"name"`
	Category       *Ref      `json:"category"`
	Brand          *Ref      `json:"brand"`
	Unit           UnitRef   `json:"unit"`
	TaxClass       *Ref      `json:"tax_class"`
	HasVariants    bool      `json:"has_variants"`
	VariantCount   int       `json:"variant_count"`
	DefaultVariant struct {
		ID            uuid.UUID `json:"id"`
		SKU           string    `json:"sku"`
		Barcode       *string   `json:"barcode"`
		StandardPrice string    `json:"standard_price"`
		MRP           *string   `json:"mrp"`
	} `json:"default_variant"`
	PrimaryImage *ImageLink `json:"primary_image"`
	Status       string     `json:"status"`
	ArchivedAt   *time.Time `json:"archived_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
}

type VariantInput struct {
	Name          string            `json:"name"`
	SKU           string            `json:"sku"`
	Barcode       *string           `json:"barcode"`
	Attributes    map[string]string `json:"attributes"`
	StandardPrice string            `json:"standard_price"`
	MRP           *string           `json:"mrp"`
	CostPrice     *string           `json:"cost_price"`
	Status        *string           `json:"status"`
	IsDefault     *bool             `json:"is_default"` // update only: true makes this the default
	Version       *int              `json:"version"`    // update only

	price, mrp, cost *decimal.Decimal
}

type ProductInput struct {
	Name        string         `json:"name"`
	Description *string        `json:"description"`
	CategoryID  *uuid.UUID     `json:"category_id"`
	BrandID     *uuid.UUID     `json:"brand_id"`
	UnitID      uuid.UUID      `json:"unit_id"`
	TaxClassID  *uuid.UUID     `json:"tax_class_id"`
	HasVariants bool           `json:"has_variants"`
	TrackStock  *bool          `json:"track_stock"`
	Status      *string        `json:"status"`
	Variants    []VariantInput `json:"variants"` // create only
	Version     *int           `json:"version"`  // update only
}

// Caller carries what the caller may see.
type Caller struct{ CanSeeCost bool }

// ───────────────────────────── Validation ─────────────────────────────

var (
	skuPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,39}$`)
	barcodePattern = regexp.MustCompile(`^[A-Za-z0-9-]{4,48}$`)
)

func validStatus(s *string) bool { return s == nil || *s == "active" || *s == "inactive" }

// validate checks one variant; prefix is e.g. "variants[0]." for nested errors.
func (v *VariantInput) validate(f httpx.FieldErrors, prefix string, named bool, c Caller, update bool) {
	v.Name = strings.TrimSpace(v.Name)
	v.SKU = strings.TrimSpace(v.SKU)
	if named && v.Name == "" {
		f.Add(prefix+"name", "Name each variant, e.g. \"Red / L\".")
	}
	if !named && v.Name != "" {
		f.Add(prefix+"name", "A product without variants has no variant name.")
	}
	if runes(v.Name) > 120 {
		f.Add(prefix+"name", "Use at most 120 characters.")
	}
	if v.SKU != "" && !skuPattern.MatchString(v.SKU) {
		f.Add(prefix+"sku", "Use up to 40 letters, digits, . _ / or -.")
	}
	if update && v.SKU == "" {
		f.Add(prefix+"sku", "Enter the SKU.")
	}
	if v.Barcode != nil {
		b := strings.TrimSpace(*v.Barcode)
		if b == "" {
			v.Barcode = nil
		} else if !barcodePattern.MatchString(b) {
			f.Add(prefix+"barcode", "Use 4–48 letters, digits or hyphens.")
		} else {
			v.Barcode = &b
		}
	}
	if len(v.Attributes) > 10 {
		f.Add(prefix+"attributes", "Use at most 10 attributes.")
	}
	for k, val := range v.Attributes {
		if k = strings.TrimSpace(k); k == "" || runes(k) > 30 || runes(val) > 60 {
			f.Add(prefix+"attributes", "Attribute names are 1–30 characters and values at most 60.")
			break
		}
	}
	if p, err := money.Parse(v.StandardPrice, money.Price); err != nil {
		f.Add(prefix+"standard_price", err.Error())
	} else {
		v.price = &p
	}
	if v.MRP != nil {
		if m, err := money.Parse(*v.MRP, money.Price); err != nil {
			f.Add(prefix+"mrp", err.Error())
		} else {
			v.mrp = &m
			if v.price != nil && v.price.GreaterThan(m) {
				f.Add(prefix+"standard_price", "The price can't be above the MRP.")
			}
		}
	}
	if v.CostPrice != nil {
		if !c.CanSeeCost {
			f.Add(prefix+"cost_price", "You don't have permission to set cost prices.")
		} else if cp, err := money.Parse(*v.CostPrice, money.Price); err != nil {
			f.Add(prefix+"cost_price", err.Error())
		} else {
			v.cost = &cp
		}
	}
	if !validStatus(v.Status) {
		f.Add(prefix+"status", "Use active or inactive.")
	}
	if update && v.Version == nil {
		f.Add(prefix+"version", "Send the version you edited.")
	}
}

func (in *ProductInput) validate(c Caller, update bool) error {
	f := httpx.FieldErrors{}
	in.Name = strings.TrimSpace(in.Name)
	if n := runes(in.Name); n < 1 || n > 200 {
		f.Add("name", "Enter the product name (up to 200 characters).")
	}
	if in.Description != nil && runes(*in.Description) > 4000 {
		f.Add("description", "Use at most 4000 characters.")
	}
	if in.UnitID == uuid.Nil {
		f.Add("unit_id", "Choose a unit.")
	}
	if !validStatus(in.Status) {
		f.Add("status", "Use active or inactive.")
	}
	if update {
		if in.Version == nil {
			f.Add("version", "Send the version you edited.")
		}
		if in.Variants != nil {
			f.Add("variants", "Edit variants with the variant endpoints.")
		}
		return f.Err()
	}
	switch {
	case len(in.Variants) == 0:
		f.Add("variants", "Add at least one variant with its price.")
	case !in.HasVariants && len(in.Variants) != 1:
		f.Add("variants", "A product without variants has exactly one entry here.")
	case len(in.Variants) > 100:
		f.Add("variants", "Use at most 100 variants per product.")
	}
	names := map[string]bool{}
	skus := map[string]bool{}
	for i := range in.Variants {
		v := &in.Variants[i]
		p := fmt.Sprintf("variants[%d].", i)
		v.validate(f, p, in.HasVariants, c, false)
		if v.IsDefault != nil || v.Version != nil {
			f.Add(p+"is_default", "The first variant is the default; is_default and version are for updates.")
		}
		if n := strings.ToLower(v.Name); in.HasVariants && n != "" {
			if names[n] {
				f.Add(p+"name", "Variant names must be different.")
			}
			names[n] = true
		}
		if s := strings.ToUpper(v.SKU); s != "" {
			if skus[s] {
				f.Add(p+"sku", "SKUs must be different.")
			}
			skus[s] = true
		}
	}
	return f.Err()
}

// checkRefs verifies the referenced master data exists and is live. Existing
// references to since-archived records are kept on update (keep* ids).
func checkRefs(ctx context.Context, tx pgx.Tx, in ProductInput, keep ProductInput) error {
	f := httpx.FieldErrors{}
	check := func(field, table, label string, id *uuid.UUID, kept *uuid.UUID) error {
		if id == nil || (kept != nil && *kept == *id) {
			return nil
		}
		var archived bool
		err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM `+table+` WHERE id = $1`, *id).Scan(&archived)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			f.Add(field, label+" not found.")
		case err != nil:
			return err
		case archived:
			f.Add(field, label+" is archived.")
		}
		return nil
	}
	unit, keepUnit := in.UnitID, keep.UnitID
	var keepUnitPtr *uuid.UUID
	if keepUnit != uuid.Nil {
		keepUnitPtr = &keepUnit
	}
	for _, c := range []struct {
		field, table, label string
		id, kept            *uuid.UUID
	}{
		{"category_id", "categories", "Category", in.CategoryID, keep.CategoryID},
		{"brand_id", "brands", "Brand", in.BrandID, keep.BrandID},
		{"unit_id", "units", "Unit", &unit, keepUnitPtr},
		{"tax_class_id", "tax_classes", "Tax class", in.TaxClassID, keep.TaxClassID},
	} {
		if err := check(c.field, c.table, c.label, c.id, c.kept); err != nil {
			return err
		}
	}
	return f.Err()
}

func variantWriteErr(err error, sku string, barcode *string) error {
	switch {
	case database.IsUniqueViolation(err, "product_variants_sku_uq"):
		return apperr.Conflict("DUPLICATE_SKU", "Another item already uses this SKU.").WithDetails(map[string]any{"sku": sku})
	case database.IsUniqueViolation(err, "product_variants_barcode_uq"):
		b := ""
		if barcode != nil {
			b = *barcode
		}
		return apperr.Conflict("DUPLICATE_BARCODE", "Another item already uses this barcode.").WithDetails(map[string]any{"barcode": b})
	}
	return err
}

func generateSKU() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return "SKU-" + string(b)
}

func decText(d *decimal.Decimal) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

// ───────────────────────────── Reads ─────────────────────────────

const variantCols = `id, name, sku, barcode, attributes, standard_price::text, mrp::text, cost_price::text,
	is_default, status, archived_at, version`

func scanVariant(row pgx.Row, c Caller) (Variant, error) {
	var (
		v         Variant
		attrs     []byte
		price     string
		mrp, cost *string
	)
	if err := row.Scan(&v.ID, &v.Name, &v.SKU, &v.Barcode, &attrs, &price, &mrp, &cost, &v.IsDefault, &v.Status, &v.ArchivedAt, &v.Version); err != nil {
		return v, err
	}
	v.Attributes = map[string]string{}
	if err := json.Unmarshal(attrs, &v.Attributes); err != nil {
		return v, err
	}
	v.StandardPrice = money.FormatDB(price)
	if mrp != nil {
		m := money.FormatDB(*mrp)
		v.MRP = &m
	}
	if cost != nil && c.CanSeeCost {
		cp := money.FormatDB(*cost)
		v.CostPrice = &cp
	}
	return v, nil
}

func loadProduct(ctx context.Context, tx pgx.Tx, id uuid.UUID, c Caller) (Product, error) {
	var (
		p                       Product
		catID, brandID, taxID   *uuid.UUID
		catName, brand, taxName *string
	)
	err := tx.QueryRow(ctx, `
		SELECT p.id, p.name, p.description, p.has_variants, p.track_stock, p.status, p.archived_at, p.created_at, p.updated_at, p.version,
		       c.id, c.name, b.id, b.name, u.id, u.code, u.decimals_allowed, t.id, t.name
		FROM products p
		LEFT JOIN categories c ON c.id = p.category_id
		LEFT JOIN brands b ON b.id = p.brand_id
		JOIN units u ON u.id = p.unit_id
		LEFT JOIN tax_classes t ON t.id = p.tax_class_id
		WHERE p.id = $1`, id).
		Scan(&p.ID, &p.Name, &p.Description, &p.HasVariants, &p.TrackStock, &p.Status, &p.ArchivedAt, &p.CreatedAt, &p.UpdatedAt, &p.Version,
			&catID, &catName, &brandID, &brand, &p.Unit.ID, &p.Unit.Code, &p.Unit.DecimalsAllowed, &taxID, &taxName)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, apperr.NotFound("Product not found.")
	}
	if err != nil {
		return p, err
	}
	p.Category, p.Brand, p.TaxClass = ref(catID, catName), ref(brandID, brand), ref(taxID, taxName)
	rows, err := tx.Query(ctx, `SELECT `+variantCols+` FROM product_variants WHERE product_id = $1
		ORDER BY is_default DESC, archived_at NULLS FIRST, lower(name), id`, id)
	if err != nil {
		return p, err
	}
	p.Variants, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Variant, error) { return scanVariant(r, c) })
	return p, err
}

func ref(id *uuid.UUID, name *string) *Ref {
	if id == nil || name == nil {
		return nil
	}
	return &Ref{ID: *id, Name: *name}
}

func (s *Service) Product(ctx context.Context, id uuid.UUID, c Caller) (Product, error) {
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		p, err = loadProduct(ctx, tx, id, c)
		return err
	})
	return p, err
}

var ProductListSpec = listq.Spec{
	Sorts: map[string]string{
		"name": "lower(p.name)", "created_at": "p.created_at", "updated_at": "p.updated_at",
		"standard_price": "dv.standard_price", "sku": "upper(dv.sku)",
	},
	DefaultSort: "name",
	IDColumn:    "p.id",
}

type ProductFilter struct {
	CategoryID      *uuid.UUID // includes subcategories
	BrandID         *uuid.UUID
	TaxClassID      *uuid.UUID
	Status          []string
	IncludeArchived bool
	ArchivedOnly    bool
}

func (s *Service) Products(ctx context.Context, p listq.Params, f ProductFilter) ([]ProductListItem, listq.Meta, error) {
	var w listq.Where
	switch {
	case f.ArchivedOnly:
		w.Add("p.archived_at IS NOT NULL")
	case !f.IncludeArchived:
		w.Add("p.archived_at IS NULL")
	}
	if f.CategoryID != nil {
		w.Add(`p.category_id IN (WITH RECURSIVE sub AS (SELECT id, 0 AS d FROM categories WHERE id = ?
			UNION ALL SELECT c.id, sub.d + 1 FROM categories c JOIN sub ON c.parent_id = sub.id WHERE sub.d < 10) SELECT id FROM sub)`, *f.CategoryID)
	}
	if f.BrandID != nil {
		w.Add("p.brand_id = ?", *f.BrandID)
	}
	if f.TaxClassID != nil {
		w.Add("p.tax_class_id = ?", *f.TaxClassID)
	}
	if len(f.Status) > 0 {
		w.Add("p.status = ANY(?)", f.Status)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add(`(p.name ILIKE ? OR EXISTS (SELECT 1 FROM product_variants sv WHERE sv.product_id = p.id
			AND (sv.sku ILIKE ? OR sv.barcode = ? OR sv.name ILIKE ?)))`, like, like, p.Q, like)
	}
	var (
		out   = []ProductListItem{}
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM products p `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `
			SELECT p.id, p.name, p.has_variants, p.status, p.archived_at, p.updated_at,
			       c.id, c.name, b.id, b.name, u.id, u.code, u.decimals_allowed, t.id, t.name,
			       dv.id, dv.sku, dv.barcode, dv.standard_price::text, dv.mrp::text,
			       (SELECT count(*) FROM product_variants v WHERE v.product_id = p.id AND v.archived_at IS NULL)
			FROM products p
			LEFT JOIN categories c ON c.id = p.category_id
			LEFT JOIN brands b ON b.id = p.brand_id
			JOIN units u ON u.id = p.unit_id
			LEFT JOIN tax_classes t ON t.id = p.tax_class_id
			JOIN product_variants dv ON dv.product_id = p.id AND dv.is_default
			`+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ProductListItem, error) {
			var (
				it                      ProductListItem
				catID, brandID, taxID   *uuid.UUID
				catName, brand, taxName *string
				price                   string
				mrp                     *string
			)
			err := r.Scan(&it.ID, &it.Name, &it.HasVariants, &it.Status, &it.ArchivedAt, &it.UpdatedAt,
				&catID, &catName, &brandID, &brand, &it.Unit.ID, &it.Unit.Code, &it.Unit.DecimalsAllowed, &taxID, &taxName,
				&it.DefaultVariant.ID, &it.DefaultVariant.SKU, &it.DefaultVariant.Barcode, &price, &mrp, &it.VariantCount)
			it.Category, it.Brand, it.TaxClass = ref(catID, catName), ref(brandID, brand), ref(taxID, taxName)
			it.DefaultVariant.StandardPrice = money.FormatDB(price)
			if mrp != nil {
				m := money.FormatDB(*mrp)
				it.DefaultVariant.MRP = &m
			}
			return it, err
		})
		if err != nil {
			return err
		}
		ids := make([]uuid.UUID, len(out))
		for i := range out {
			ids[i] = out[i].ID
		}
		imgs, err := s.primaryImages(ctx, tx, ids)
		for i := range out {
			out[i].PrimaryImage = imgs[out[i].ID]
		}
		return err
	})
	return out, p.Meta(total), err
}

// LookupResult is a sellable variant found by barcode or SKU.
type LookupResult struct {
	Product ProductListItem `json:"product"`
	Variant Variant         `json:"variant"`
}

// Lookup finds a live variant by exact barcode, else by SKU (case-insensitive).
func (s *Service) Lookup(ctx context.Context, code string, c Caller) (LookupResult, error) {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 48 {
		return LookupResult{}, fieldErr("code", "Enter a barcode or SKU.")
	}
	var res LookupResult
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var productID uuid.UUID
		v, err := scanVariantWithProduct(tx.QueryRow(ctx, `
			SELECT v.product_id, `+prefixed("v", variantCols)+` FROM product_variants v JOIN products p ON p.id = v.product_id
			WHERE (v.barcode = $1 OR upper(v.sku) = upper($1)) AND v.archived_at IS NULL AND p.archived_at IS NULL
			ORDER BY (v.barcode = $1) DESC LIMIT 1`, code), c, &productID)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("No product has this barcode or SKU.")
		}
		if err != nil {
			return err
		}
		prod, err := loadProduct(ctx, tx, productID, c)
		if err != nil {
			return err
		}
		res.Variant = v
		res.Product = summary(prod)
		imgs, err := s.primaryImages(ctx, tx, []uuid.UUID{productID})
		res.Product.PrimaryImage = imgs[productID]
		return err
	})
	return res, err
}

func prefixed(alias, cols string) string {
	parts := strings.Split(cols, ",")
	for i, p := range parts {
		parts[i] = alias + "." + strings.TrimSpace(p)
	}
	return strings.Join(parts, ", ")
}

func scanVariantWithProduct(row pgx.Row, c Caller, productID *uuid.UUID) (Variant, error) {
	var (
		v         Variant
		attrs     []byte
		price     string
		mrp, cost *string
	)
	if err := row.Scan(productID, &v.ID, &v.Name, &v.SKU, &v.Barcode, &attrs, &price, &mrp, &cost, &v.IsDefault, &v.Status, &v.ArchivedAt, &v.Version); err != nil {
		return v, err
	}
	v.Attributes = map[string]string{}
	_ = json.Unmarshal(attrs, &v.Attributes)
	v.StandardPrice = money.FormatDB(price)
	if mrp != nil {
		m := money.FormatDB(*mrp)
		v.MRP = &m
	}
	if cost != nil && c.CanSeeCost {
		cp := money.FormatDB(*cost)
		v.CostPrice = &cp
	}
	return v, nil
}

func summary(p Product) ProductListItem {
	it := ProductListItem{ID: p.ID, Name: p.Name, Category: p.Category, Brand: p.Brand, Unit: p.Unit, TaxClass: p.TaxClass,
		HasVariants: p.HasVariants, Status: p.Status, ArchivedAt: p.ArchivedAt, UpdatedAt: p.UpdatedAt}
	for _, v := range p.Variants {
		if v.ArchivedAt == nil {
			it.VariantCount++
		}
		if v.IsDefault {
			it.DefaultVariant.ID, it.DefaultVariant.SKU, it.DefaultVariant.Barcode = v.ID, v.SKU, v.Barcode
			it.DefaultVariant.StandardPrice, it.DefaultVariant.MRP = v.StandardPrice, v.MRP
		}
	}
	return it
}

// ───────────────────────────── Writes ─────────────────────────────

func insertVariant(ctx context.Context, tx pgx.Tx, productID uuid.UUID, v VariantInput, isDefault bool) error {
	if v.SKU == "" {
		v.SKU = generateSKU()
	}
	attrs := v.Attributes
	if attrs == nil {
		attrs = map[string]string{}
	}
	status := "active"
	if v.Status != nil {
		status = *v.Status
	}
	_, err := tx.Exec(ctx, `INSERT INTO product_variants (id, tenant_id, product_id, name, sku, barcode, attributes,
		standard_price, mrp, cost_price, is_default, status)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::numeric, $9::numeric, $10::numeric, $11, $12)`,
		uuid.Must(uuid.NewV7()), tc(ctx).TenantID, productID, v.Name, v.SKU, v.Barcode, attrs,
		v.price.String(), decText(v.mrp), decText(v.cost), isDefault, status)
	return variantWriteErr(err, v.SKU, v.Barcode)
}

func (s *Service) CreateProduct(ctx context.Context, in ProductInput, c Caller) (Product, error) {
	if err := in.validate(c, false); err != nil {
		return Product{}, err
	}
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkRefs(ctx, tx, in, ProductInput{}); err != nil {
			return err
		}
		t := tc(ctx)
		id := uuid.Must(uuid.NewV7())
		desc := ""
		if in.Description != nil {
			desc = strings.TrimSpace(*in.Description)
		}
		track, status := true, "active"
		if in.TrackStock != nil {
			track = *in.TrackStock
		}
		if in.Status != nil {
			status = *in.Status
		}
		if _, err := tx.Exec(ctx, `INSERT INTO products (id, tenant_id, name, description, category_id, brand_id, unit_id,
			tax_class_id, has_variants, track_stock, status, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $12)`,
			id, t.TenantID, in.Name, desc, in.CategoryID, in.BrandID, in.UnitID, in.TaxClassID, in.HasVariants, track, status, t.UserID); err != nil {
			return err
		}
		for i, v := range in.Variants {
			if err := insertVariant(ctx, tx, id, v, i == 0); err != nil {
				return err
			}
		}
		var err error
		if p, err = loadProduct(ctx, tx, id, Caller{CanSeeCost: true}); err != nil {
			return err
		}
		if err := record(ctx, tx, "product.created", "product", id, nil, p); err != nil {
			return err
		}
		p, err = loadProduct(ctx, tx, id, c)
		return err
	})
	return p, err
}

func (s *Service) UpdateProduct(ctx context.Context, id uuid.UUID, in ProductInput, c Caller) (Product, error) {
	if err := in.validate(c, true); err != nil {
		return Product{}, err
	}
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "products", id, *in.Version, "Product not found."); err != nil {
			return err
		}
		before, err := loadProduct(ctx, tx, id, Caller{CanSeeCost: true})
		if err != nil {
			return err
		}
		keep := ProductInput{UnitID: before.Unit.ID}
		if before.Category != nil {
			keep.CategoryID = &before.Category.ID
		}
		if before.Brand != nil {
			keep.BrandID = &before.Brand.ID
		}
		if before.TaxClass != nil {
			keep.TaxClassID = &before.TaxClass.ID
		}
		if err := checkRefs(ctx, tx, in, keep); err != nil {
			return err
		}
		live := 0
		for _, v := range before.Variants {
			if v.ArchivedAt == nil {
				live++
				if in.HasVariants && v.Name == "" && before.HasVariants != in.HasVariants {
					return fieldErr("has_variants", "Name the existing variant before turning on variants.")
				}
			}
		}
		if before.HasVariants && !in.HasVariants && live > 1 {
			return fieldErr("has_variants", "Archive all but one variant before turning off variants.")
		}
		if in.UnitID != before.Unit.ID {
			// Prices are stated per sale unit (R4); changing the unit would
			// silently re-denominate them.
			var priced bool
			err := tx.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM product_variants v WHERE v.product_id = $1 AND (
						EXISTS (SELECT 1 FROM customer_prices x WHERE x.variant_id = v.id) OR
						EXISTS (SELECT 1 FROM price_group_items x WHERE x.variant_id = v.id) OR
						EXISTS (SELECT 1 FROM price_list_items x WHERE x.variant_id = v.id)))`, id).Scan(&priced)
			if err != nil {
				return err
			}
			if priced {
				return apperr.Conflict("UNIT_IN_USE",
					"Price lists, price groups or customer prices use this product's unit. Remove those prices before changing the unit.")
			}
		}
		desc := before.Description
		if in.Description != nil {
			desc = strings.TrimSpace(*in.Description)
		}
		track, status := before.TrackStock, before.Status
		if in.TrackStock != nil {
			track = *in.TrackStock
		}
		if in.Status != nil {
			status = *in.Status
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET name = $2, description = $3, category_id = $4, brand_id = $5, unit_id = $6,
			tax_class_id = $7, has_variants = $8, track_stock = $9, status = $10, updated_by = $11, version = version + 1 WHERE id = $1`,
			id, in.Name, desc, in.CategoryID, in.BrandID, in.UnitID, in.TaxClassID, in.HasVariants, track, status, tc(ctx).UserID); err != nil {
			return err
		}
		after, err := loadProduct(ctx, tx, id, Caller{CanSeeCost: true})
		if err != nil {
			return err
		}
		if err := record(ctx, tx, "product.updated", "product", id, withoutVariants(before), withoutVariants(after)); err != nil {
			return err
		}
		p, err = loadProduct(ctx, tx, id, c)
		return err
	})
	return p, err
}

func withoutVariants(p Product) Product {
	p.Variants = nil
	return p
}

func (s *Service) ArchiveProduct(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if !archive {
			// Restoring must not resurrect a SKU/barcode conflict; those are
			// unique even across archived rows, so there's nothing to check.
			var unitArchived bool
			err := tx.QueryRow(ctx, `SELECT u.archived_at IS NOT NULL FROM products p JOIN units u ON u.id = p.unit_id WHERE p.id = $1`, id).Scan(&unitArchived)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return apperr.NotFound("Product not found.")
			case err != nil:
				return err
			case unitArchived:
				return apperr.Conflict("UNIT_ARCHIVED", "Restore the product's unit first, or change the unit.")
			}
		}
		if err := setArchived(ctx, tx, "products", id, archive, "Product not found."); err != nil {
			return err
		}
		return record(ctx, tx, map[bool]string{true: "product.archived", false: "product.restored"}[archive], "product", id, nil, nil)
	})
}

func (s *Service) AddVariant(ctx context.Context, productID uuid.UUID, in VariantInput, c Caller) (Product, error) {
	f := httpx.FieldErrors{}
	in.validate(f, "", true, c, false)
	if in.IsDefault != nil || in.Version != nil {
		f.Add("is_default", "is_default and version are for updates.")
	}
	if err := f.Err(); err != nil {
		return Product{}, err
	}
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var hasVariants bool
		var archived bool
		err := tx.QueryRow(ctx, `SELECT has_variants, archived_at IS NOT NULL FROM products WHERE id = $1 FOR UPDATE`, productID).Scan(&hasVariants, &archived)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Product not found.")
		}
		if err != nil {
			return err
		}
		if !hasVariants {
			return apperr.Conflict("NO_VARIANTS", "Turn on variants for this product first.")
		}
		if archived {
			return apperr.Conflict("ARCHIVED", "Restore the product first.")
		}
		if err := uniqueVariantName(ctx, tx, productID, uuid.Nil, in.Name); err != nil {
			return err
		}
		if err := insertVariant(ctx, tx, productID, in, false); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET version = version + 1, updated_by = $2 WHERE id = $1`, productID, tc(ctx).UserID); err != nil {
			return err
		}
		if err := record(ctx, tx, "product.variant_added", "product", productID, nil, map[string]any{"sku": in.SKU, "name": in.Name}); err != nil {
			return err
		}
		p, err = loadProduct(ctx, tx, productID, c)
		return err
	})
	return p, err
}

func uniqueVariantName(ctx context.Context, tx pgx.Tx, productID, self uuid.UUID, name string) error {
	var dup bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM product_variants WHERE product_id = $1 AND id <> $2
		AND lower(name) = lower($3) AND archived_at IS NULL)`, productID, self, name).Scan(&dup); err != nil {
		return err
	}
	if dup {
		return fieldErr("name", "Another variant of this product has this name.")
	}
	return nil
}

func (s *Service) UpdateVariant(ctx context.Context, productID, variantID uuid.UUID, in VariantInput, c Caller) (Product, error) {
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var hasVariants bool
		err := tx.QueryRow(ctx, `SELECT has_variants FROM products WHERE id = $1 FOR UPDATE`, productID).Scan(&hasVariants)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Product not found.")
		}
		if err != nil {
			return err
		}
		f := httpx.FieldErrors{}
		in.validate(f, "", hasVariants, c, true)
		if err := f.Err(); err != nil {
			return err
		}
		before, err := scanVariant(tx.QueryRow(ctx, `SELECT `+variantCols+` FROM product_variants
			WHERE id = $1 AND product_id = $2 FOR UPDATE`, variantID, productID), Caller{CanSeeCost: true})
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Variant not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersion()
		}
		if hasVariants {
			if err := uniqueVariantName(ctx, tx, productID, variantID, in.Name); err != nil {
				return err
			}
		}
		cost := in.cost
		if !c.CanSeeCost && before.CostPrice != nil { // keep the hidden cost
			d := decimal.RequireFromString(*before.CostPrice)
			cost = &d
		}
		status := before.Status
		if in.Status != nil {
			status = *in.Status
		}
		makeDefault := in.IsDefault != nil && *in.IsDefault && !before.IsDefault
		if in.IsDefault != nil && !*in.IsDefault && before.IsDefault {
			return fieldErr("is_default", "Make another variant the default instead.")
		}
		if makeDefault {
			if before.ArchivedAt != nil {
				return fieldErr("is_default", "An archived variant can't be the default.")
			}
			if _, err := tx.Exec(ctx, `UPDATE product_variants SET is_default = false, version = version + 1
				WHERE product_id = $1 AND is_default`, productID); err != nil {
				return err
			}
		}
		attrs := in.Attributes
		if attrs == nil {
			attrs = map[string]string{}
		}
		if _, err := tx.Exec(ctx, `UPDATE product_variants SET name = $2, sku = $3, barcode = $4, attributes = $5,
			standard_price = $6::numeric, mrp = $7::numeric, cost_price = $8::numeric, status = $9,
			is_default = is_default OR $10, version = version + 1 WHERE id = $1`,
			variantID, in.Name, in.SKU, in.Barcode, attrs, in.price.String(), decText(in.mrp), decText(cost), status, makeDefault); err != nil {
			return variantWriteErr(err, in.SKU, in.Barcode)
		}
		after, err := scanVariant(tx.QueryRow(ctx, `SELECT `+variantCols+` FROM product_variants WHERE id = $1`, variantID), Caller{CanSeeCost: true})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET version = version + 1, updated_by = $2 WHERE id = $1`, productID, tc(ctx).UserID); err != nil {
			return err
		}
		if err := record(ctx, tx, "product.variant_updated", "product_variant", variantID, before, after); err != nil {
			return err
		}
		p, err = loadProduct(ctx, tx, productID, c)
		return err
	})
	return p, err
}

func (s *Service) ArchiveVariant(ctx context.Context, productID, variantID uuid.UUID, archive bool, c Caller) (Product, error) {
	var p Product
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var isDefault bool
		err := tx.QueryRow(ctx, `SELECT is_default FROM product_variants WHERE id = $1 AND product_id = $2 FOR UPDATE`,
			variantID, productID).Scan(&isDefault)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Variant not found.")
		}
		if err != nil {
			return err
		}
		if archive && isDefault {
			return apperr.Conflict("DEFAULT_VARIANT", "Make another variant the default before archiving this one.")
		}
		if !archive {
			var name string
			if err := tx.QueryRow(ctx, `SELECT name FROM product_variants WHERE id = $1`, variantID).Scan(&name); err != nil {
				return err
			}
			if err := uniqueVariantName(ctx, tx, productID, variantID, name); err != nil {
				return err
			}
		}
		if err := setArchived(ctx, tx, "product_variants", variantID, archive, "Variant not found."); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE products SET version = version + 1, updated_by = $2 WHERE id = $1`, productID, tc(ctx).UserID); err != nil {
			return err
		}
		action := map[bool]string{true: "product.variant_archived", false: "product.variant_restored"}[archive]
		if err := record(ctx, tx, action, "product_variant", variantID, nil, nil); err != nil {
			return err
		}
		p, err = loadProduct(ctx, tx, productID, c)
		return err
	})
	return p, err
}
