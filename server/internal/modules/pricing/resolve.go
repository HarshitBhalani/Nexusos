package pricing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// Price sources, in precedence order (R4).
const (
	SourceCustomer  = "customer_price"
	SourceGroup     = "price_group"
	SourceList      = "price_list"
	SourceStandard  = "standard"
	maxResolveLines = 200
)

type ResolveInput struct {
	CustomerID *uuid.UUID  `json:"customer_id"` // null = walk-in
	BranchID   uuid.UUID   `json:"branch_id"`
	Channel    string      `json:"channel"`      // retail | bulk
	Date       *string     `json:"pricing_date"` // default: today in the tenant's timezone
	VariantIDs []uuid.UUID `json:"variant_ids"`
}

// ResolvedLine is the snapshot a document line stores (R4).
type ResolvedLine struct {
	VariantID     uuid.UUID `json:"variant_id"`
	UnitID        uuid.UUID `json:"unit_id"`
	UnitPrice     string    `json:"unit_price"`
	StandardPrice string    `json:"standard_price"`
	PriceSource   string    `json:"price_source"`
	// PriceSourceRefID is the winning price row (customer price, price-group
	// item or price-list item); null for the standard price.
	PriceSourceRefID *uuid.UUID `json:"price_source_ref_id"`
	// PriceSourceOwner is the price group or price list the row belongs to.
	PriceSourceOwner *Ref `json:"price_source_owner"`
}

type Resolution struct {
	PricingDate  string         `json:"pricing_date"`
	BranchID     uuid.UUID      `json:"branch_id"`
	Channel      string         `json:"channel"`
	CustomerID   *uuid.UUID     `json:"customer_id"`
	PriceGroupID *uuid.UUID     `json:"price_group_id"`
	Lines        []ResolvedLine `json:"lines"`
}

type hit struct {
	refID uuid.UUID
	price string
	owner *Ref
}

// Resolve prices each variant on the pricing date: customer price → the
// customer's price group → applicable price list → standard price. Within the
// customer and price-group levels a branch-specific price beats an
// all-branches one. Lines come back in request order; duplicates are allowed.
func (s *Service) Resolve(ctx context.Context, in ResolveInput) (Resolution, error) {
	f := httpx.FieldErrors{}
	if in.BranchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if in.Channel != "retail" && in.Channel != "bulk" {
		f.Add("channel", "Use retail or bulk.")
	}
	if len(in.VariantIDs) == 0 || len(in.VariantIDs) > maxResolveLines {
		f.Add("variant_ids", fmt.Sprintf("Send 1–%d variants.", maxResolveLines))
	}
	var date *time.Time
	if in.Date != nil {
		date = parseDate(*in.Date, "pricing_date", f)
	}
	if err := f.Err(); err != nil {
		return Resolution{}, err
	}

	var res Resolution
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		res, err = s.ResolveTx(ctx, tx, in, date)
		return err
	})
	return res, err
}

// ResolveTx resolves prices inside the caller's transaction, so a document
// can snapshot exactly the prices it charges (R4). date nil means today in
// the tenant's time zone. The caller validates channel and line count.
func (s *Service) ResolveTx(ctx context.Context, tx pgx.Tx, in ResolveInput, date *time.Time) (Resolution, error) {
	f := httpx.FieldErrors{}
	res := Resolution{BranchID: in.BranchID, Channel: in.Channel, CustomerID: in.CustomerID}
	err := func() error {
		if date == nil {
			today, err := tenantToday(ctx, tx)
			if err != nil {
				return err
			}
			date = &today
		}
		res.PricingDate = date.Format(dateLayout)

		var branchOK bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM branches WHERE id = $1)`, in.BranchID).Scan(&branchOK); err != nil {
			return err
		}
		if !branchOK {
			return fieldErr("branch_id", "Branch not found.")
		}
		if in.CustomerID != nil {
			var group *uuid.UUID
			err := tx.QueryRow(ctx, `SELECT g.id FROM customers c
				LEFT JOIN price_groups g ON g.id = c.price_group_id AND g.archived_at IS NULL
				WHERE c.id = $1`, *in.CustomerID).Scan(&group)
			if errors.Is(err, pgx.ErrNoRows) {
				return fieldErr("customer_id", "Customer not found.")
			}
			if err != nil {
				return err
			}
			res.PriceGroupID = group
		}

		// Standard prices and sale units of live variants.
		type base struct {
			unit  uuid.UUID
			price string
		}
		bases := map[uuid.UUID]base{}
		rows, err := tx.Query(ctx, `SELECT v.id, p.unit_id, v.standard_price::text FROM product_variants v
			JOIN products p ON p.id = v.product_id
			WHERE v.id = ANY($1) AND v.archived_at IS NULL AND p.archived_at IS NULL`, in.VariantIDs)
		if err != nil {
			return err
		}
		var (
			vid, uid uuid.UUID
			price    string
		)
		if _, err := pgx.ForEachRow(rows, []any{&vid, &uid, &price}, func() error {
			bases[vid] = base{unit: uid, price: price}
			return nil
		}); err != nil {
			return err
		}
		for i, v := range in.VariantIDs {
			if _, ok := bases[v]; !ok {
				f.Add(fmt.Sprintf("variant_ids[%d]", i), "Product variant not found or archived.")
			}
		}
		if err := f.Err(); err != nil {
			return err
		}

		var customerHits, groupHits map[uuid.UUID]hit
		if in.CustomerID != nil {
			if customerHits, err = levelHits(ctx, tx, "customer_prices", "customer_id", *in.CustomerID, in, *date); err != nil {
				return err
			}
		}
		if res.PriceGroupID != nil {
			if groupHits, err = levelHits(ctx, tx, "price_group_items", "price_group_id", *res.PriceGroupID, in, *date); err != nil {
				return err
			}
			var name string
			if err := tx.QueryRow(ctx, `SELECT name FROM price_groups WHERE id = $1`, *res.PriceGroupID).Scan(&name); err != nil {
				return err
			}
			for k, h := range groupHits {
				h.owner = &Ref{ID: *res.PriceGroupID, Name: name}
				groupHits[k] = h
			}
		}
		listHits, err := priceListHits(ctx, tx, in, *date)
		if err != nil {
			return err
		}

		res.Lines = make([]ResolvedLine, len(in.VariantIDs))
		for i, v := range in.VariantIDs {
			b := bases[v]
			line := ResolvedLine{VariantID: v, UnitID: b.unit, StandardPrice: money.FormatDB(b.price)}
			pick := func(h hit, ok bool, source string) bool {
				if !ok {
					return false
				}
				id := h.refID
				line.UnitPrice, line.PriceSource, line.PriceSourceRefID, line.PriceSourceOwner = money.FormatDB(h.price), source, &id, h.owner
				return true
			}
			h1, ok1 := customerHits[v]
			h2, ok2 := groupHits[v]
			h3, ok3 := listHits[v]
			if !pick(h1, ok1, SourceCustomer) && !pick(h2, ok2, SourceGroup) && !pick(h3, ok3, SourceList) {
				line.UnitPrice, line.PriceSource = line.StandardPrice, SourceStandard
			}
			res.Lines[i] = line
		}
		return nil
	}()
	return res, err
}

// levelHits returns the price in force per variant at a dated level, the
// branch-specific row winning over an all-branches one. table and column are
// trusted constants.
func levelHits(ctx context.Context, tx pgx.Tx, table, column string, ownerID uuid.UUID, in ResolveInput, date time.Time) (map[uuid.UUID]hit, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (e.variant_id) e.variant_id, e.id, e.price::text
		FROM `+table+` e
		JOIN product_variants v ON v.id = e.variant_id
		JOIN products p ON p.id = v.product_id AND p.unit_id = e.unit_id
		WHERE e.`+column+` = $1 AND e.variant_id = ANY($2)
		  AND (e.branch_id = $3 OR e.branch_id IS NULL)
		  AND e.effective_from <= $4 AND (e.effective_to IS NULL OR e.effective_to > $4)
		ORDER BY e.variant_id, (e.branch_id IS NULL), e.effective_from DESC`,
		ownerID, in.VariantIDs, in.BranchID, date)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]hit{}
	var (
		vid uuid.UUID
		h   hit
	)
	_, err = pgx.ForEachRow(rows, []any{&vid, &h.refID, &h.price}, func() error {
		out[vid] = hit{refID: h.refID, price: h.price}
		return nil
	})
	return out, err
}

// priceListHits picks, per variant, the item of the winning applicable list:
// highest priority → latest effective_from → highest sequence (R4).
func priceListHits(ctx context.Context, tx pgx.Tx, in ResolveInput, date time.Time) (map[uuid.UUID]hit, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (i.variant_id) i.variant_id, i.id, i.price::text, l.id, l.name
		FROM price_list_items i
		JOIN price_lists l ON l.id = i.price_list_id
		JOIN product_variants v ON v.id = i.variant_id
		JOIN products p ON p.id = v.product_id AND p.unit_id = i.unit_id
		WHERE i.variant_id = ANY($1)
		  AND l.archived_at IS NULL AND l.status = 'active'
		  AND l.channel IN ($2, 'all')
		  AND l.effective_from <= $3 AND (l.effective_to IS NULL OR l.effective_to > $3)
		  AND (NOT EXISTS (SELECT 1 FROM price_list_branches b WHERE b.price_list_id = l.id)
		       OR EXISTS (SELECT 1 FROM price_list_branches b WHERE b.price_list_id = l.id AND b.branch_id = $4))
		ORDER BY i.variant_id, l.priority DESC, l.effective_from DESC, l.sequence DESC`,
		in.VariantIDs, in.Channel, date, in.BranchID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]hit{}
	var (
		vid, refID, listID uuid.UUID
		price, name        string
	)
	_, err = pgx.ForEachRow(rows, []any{&vid, &refID, &price, &listID, &name}, func() error {
		out[vid] = hit{refID: refID, price: price, owner: &Ref{ID: listID, Name: name}}
		return nil
	})
	return out, err
}
