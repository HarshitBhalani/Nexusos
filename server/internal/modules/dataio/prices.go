package dataio

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/pricing"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
)

// Prices of one price list (options.price_list_id), keyed by SKU, in the
// variant's sale unit.
type priceItemsKind struct{}

func (priceItemsKind) columns(Caller) []column {
	return []column{
		{Key: "sku", Header: "SKU", Required: true, Help: "SKU of the item."},
		{Key: "product_name", Header: "Product name", Export: true, Help: "For reference; ignored on import."},
		{Key: "price", Header: "Price", Required: true, Numeric: true, Help: "Price in the item's sale unit."},
	}
}

func (priceItemsKind) options(ctx context.Context, tx pgx.Tx, in map[string]any) (map[string]any, error) {
	raw, _ := in["price_list_id"].(string)
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, rowops.FieldErr("options.price_list_id", "Choose the price list.")
	}
	var archived *time.Time
	err = tx.QueryRow(ctx, `SELECT archived_at FROM price_lists WHERE id = $1`, id).Scan(&archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, rowops.FieldErr("options.price_list_id", "No such price list.")
	}
	if err != nil {
		return nil, err
	}
	if archived != nil {
		return nil, rowops.FieldErr("options.price_list_id", "The price list is archived.")
	}
	return map[string]any{"price_list_id": id.String()}, nil
}

func listID(opts map[string]any) uuid.UUID {
	s, _ := opts["price_list_id"].(string)
	id, _ := uuid.Parse(s)
	return id
}

func (priceItemsKind) lookups(context.Context, pgx.Tx, ImportJob) (any, error) { return nil, nil }

type priceRow struct {
	listID, variantID uuid.UUID
	itemID            *uuid.UUID
	current           *string
	price             decimal.Decimal
}

func (priceItemsKind) parse(ctx context.Context, tx pgx.Tx, _ any, job ImportJob, d map[string]string) parsed {
	f := httpx.FieldErrors{}
	p := parsed{errs: f, keyCol: "sku"}
	r := priceRow{listID: listID(job.Options)}
	sku := d["sku"]
	if sku == "" {
		f.Add("sku", "Required.")
	} else {
		p.key = "sku:" + strings.ToUpper(sku)
		err := tx.QueryRow(ctx, `SELECT v.id FROM product_variants v JOIN products p ON p.id = v.product_id
			WHERE upper(v.sku) = upper($1) AND v.archived_at IS NULL AND p.archived_at IS NULL`, sku).Scan(&r.variantID)
		if errors.Is(err, pgx.ErrNoRows) {
			f.Add("sku", "No active item has this SKU.")
		} else if err != nil {
			return parsed{errs: httpx.FieldErrors{"sku": "Could not be checked; try again."}}
		} else {
			var id uuid.UUID
			var cur string
			err := tx.QueryRow(ctx, `SELECT id, price::text FROM price_list_items WHERE price_list_id = $1 AND variant_id = $2
				ORDER BY id LIMIT 1`, r.listID, r.variantID).Scan(&id, &cur)
			if err == nil {
				r.itemID, r.current, p.match = &id, &cur, &id
			}
		}
	}
	if d["price"] == "" {
		f.Add("price", "Required.")
	} else if v := parseMoney(d["price"], "price", money.Price, f); v != nil {
		r.price = *v
	}
	p.input = r
	return p
}

func (priceItemsKind) apply(ctx context.Context, s *Service, _ ImportJob, p parsed) outcome {
	r := p.input.(priceRow)
	if r.itemID != nil && sameMoney(decStr(&r.price), r.current) {
		return outcome{status: "skipped", target: r.itemID, message: "No changes."}
	}
	if _, err := s.pricing.UpsertListItems(ctx, r.listID, pricing.ListItemsInput{
		Items: []pricing.ListItemInput{{VariantID: r.variantID, Price: r.price.String()}}}); err != nil {
		msg, fields := userMessage(err)
		return outcome{status: "failed", message: msg, errs: fields}
	}
	var id uuid.UUID
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT id FROM price_list_items WHERE price_list_id = $1 AND variant_id = $2
			ORDER BY id LIMIT 1`, r.listID, r.variantID).Scan(&id)
	})
	if err != nil {
		return outcome{status: "committed", message: "Saved."}
	}
	msg := "Created."
	if r.itemID != nil {
		msg = "Updated."
	}
	return outcome{status: "committed", target: &id, message: msg}
}

func (k priceItemsKind) export(ctx context.Context, tx pgx.Tx, params map[string]any, c Caller) (sheet.Sheet, error) {
	rows, err := tx.Query(ctx, `
		SELECT v.sku, p.name || CASE WHEN v.name <> '' THEN ' — ' || v.name ELSE '' END, i.price::text
		FROM price_list_items i
		JOIN product_variants v ON v.id = i.variant_id
		JOIN products p ON p.id = v.product_id
		WHERE i.price_list_id = $1
		ORDER BY lower(p.name), upper(v.sku)`, listID(params))
	if err != nil {
		return sheet.Sheet{}, err
	}
	defer rows.Close()
	sh := sheet.Sheet{Name: "Prices"}
	for _, col := range k.columns(c) {
		sh.Header = append(sh.Header, col.Header)
		sh.Numeric = append(sh.Numeric, col.Numeric)
	}
	for rows.Next() {
		var sku, name, price string
		if err := rows.Scan(&sku, &name, &price); err != nil {
			return sheet.Sheet{}, err
		}
		sh.Rows = append(sh.Rows, []string{sku, name, money.FormatDB(price)})
	}
	return sh, rows.Err()
}
