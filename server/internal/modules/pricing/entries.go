package pricing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// Owner is the level a dated price entry belongs to. Fields are trusted
// constants, never user input.
type Owner struct {
	table      string // entries table
	column     string // owner column in the entries table
	ownerTable string
	notFound   string
	entity     string // audit entity type
	overlap    string // exclusion constraint
}

var (
	GroupPrices = Owner{table: "price_group_items", column: "price_group_id", ownerTable: "price_groups",
		notFound: "Price group not found.", entity: "price_group_item", overlap: "price_group_items_no_overlap"}
	CustomerPrices = Owner{table: "customer_prices", column: "customer_id", ownerTable: "customers",
		notFound: "Customer not found.", entity: "customer_price", overlap: "customer_prices_no_overlap"}
)

// VariantRef identifies a sellable variant in price listings.
type VariantRef struct {
	ID          uuid.UUID `json:"id"`
	ProductID   uuid.UUID `json:"product_id"`
	ProductName string    `json:"product_name"`
	Name        string    `json:"name"`
	SKU         string    `json:"sku"`
	UnitCode    string    `json:"unit_code"`
}

// PriceEntry is a dated price at the customer or price-group level.
type PriceEntry struct {
	ID            uuid.UUID  `json:"id"`
	Variant       VariantRef `json:"variant"`
	Branch        *Ref       `json:"branch"` // null = all branches
	UnitID        uuid.UUID  `json:"unit_id"`
	Price         string     `json:"price"`
	EffectiveFrom string     `json:"effective_from"`
	EffectiveTo   *string    `json:"effective_to"` // exclusive; null = open-ended
	UpdatedAt     time.Time  `json:"updated_at"`
}

type EntryInput struct {
	VariantID     uuid.UUID  `json:"variant_id"` // create only; fixed afterwards
	BranchID      *uuid.UUID `json:"branch_id"`
	Price         string     `json:"price"`
	EffectiveFrom *string    `json:"effective_from"` // default: today
	EffectiveTo   *string    `json:"effective_to"`
}

type entryFields struct {
	branchID *uuid.UUID
	price    string
	from     time.Time
	to       *time.Time
}

func (in EntryInput) parse(ctx context.Context, tx pgx.Tx) (entryFields, error) {
	f := httpx.FieldErrors{}
	var e entryFields
	e.branchID = in.BranchID
	if p, err := money.Parse(in.Price, money.Price); err != nil {
		f.Add("price", err.Error())
	} else {
		e.price = p.String()
	}
	if in.EffectiveFrom != nil {
		if d := parseDate(*in.EffectiveFrom, "effective_from", f); d != nil {
			e.from = *d
		}
	} else {
		today, err := tenantToday(ctx, tx)
		if err != nil {
			return e, err
		}
		e.from = today
	}
	if in.EffectiveTo != nil {
		e.to = parseDate(*in.EffectiveTo, "effective_to", f)
		if e.to != nil && !e.to.After(e.from) {
			f.Add("effective_to", "The end date must be after the start date (the end date is not included).")
		}
	}
	if err := f.Err(); err != nil {
		return e, err
	}
	if e.branchID != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM branches WHERE id = $1)`, *e.branchID).Scan(&ok); err != nil {
			return e, err
		}
		if !ok {
			return e, fieldErr("branch_id", "Branch not found.")
		}
	}
	return e, nil
}

// lockOwner checks that the owner row exists and is live, and locks it so
// concurrent edits of the same owner's prices serialise.
func lockOwner(ctx context.Context, tx pgx.Tx, o Owner, ownerID uuid.UUID) error {
	var archived *time.Time
	err := tx.QueryRow(ctx, `SELECT archived_at FROM `+o.ownerTable+` WHERE id = $1 FOR UPDATE`, ownerID).Scan(&archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound(o.notFound)
	}
	if err != nil {
		return err
	}
	if archived != nil {
		return apperr.Conflict("ARCHIVED", "Restore it before changing its prices.")
	}
	return nil
}

// saleUnit returns the sale unit of a live variant (the product's unit, A15b).
func saleUnit(ctx context.Context, tx pgx.Tx, variantID uuid.UUID, field string) (uuid.UUID, error) {
	var unit uuid.UUID
	err := tx.QueryRow(ctx, `SELECT p.unit_id FROM product_variants v JOIN products p ON p.id = v.product_id
		WHERE v.id = $1 AND v.archived_at IS NULL AND p.archived_at IS NULL`, variantID).Scan(&unit)
	if errors.Is(err, pgx.ErrNoRows) {
		return unit, fieldErr(field, "Product variant not found or archived.")
	}
	return unit, err
}

// checkOverlap reports a clash with another entry in the same scope, naming it.
// The exclusion constraint is the final guard against concurrent writers.
func checkOverlap(ctx context.Context, tx pgx.Tx, o Owner, ownerID, variantID, unitID uuid.UUID, e entryFields, self *uuid.UUID) error {
	var (
		id   uuid.UUID
		from time.Time
		to   *time.Time
	)
	err := tx.QueryRow(ctx, `SELECT id, effective_from, effective_to FROM `+o.table+`
		WHERE `+o.column+` = $1 AND variant_id = $2 AND unit_id = $3 AND branch_id IS NOT DISTINCT FROM $4
		  AND daterange(effective_from, effective_to, '[)') && daterange($5, $6, '[)')
		  AND ($7::uuid IS NULL OR id <> $7)
		ORDER BY effective_from LIMIT 1`, ownerID, variantID, unitID, e.branchID, e.from, e.to, self).Scan(&id, &from, &to)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return overlapErr(id, from, to)
}

func overlapErr(id uuid.UUID, from time.Time, to *time.Time) error {
	d := map[string]any{"conflicting_id": id, "effective_from": from.Format(dateLayout)}
	if to != nil {
		d["effective_to"] = to.Format(dateLayout)
	} else {
		d["effective_to"] = nil
	}
	return apperr.Conflict("PRICE_OVERLAP",
		"Another price for this item and branch scope covers some of these dates. End it first or pick other dates.").WithDetails(d)
}

func entryWriteErr(o Owner, err error) error {
	if database.IsExclusionViolation(err, o.overlap) {
		return apperr.Conflict("PRICE_OVERLAP", "Another price for this item and branch scope covers some of these dates.")
	}
	return err
}

const entrySelect = `SELECT e.id, v.id, p.id, p.name, v.name, v.sku, u.code, b.id, b.name, e.unit_id,
	e.price::text, e.effective_from, e.effective_to, e.updated_at`

func entryJoins(o Owner) string {
	return ` FROM ` + o.table + ` e
	JOIN product_variants v ON v.id = e.variant_id
	JOIN products p ON p.id = v.product_id
	JOIN units u ON u.id = e.unit_id
	LEFT JOIN branches b ON b.id = e.branch_id`
}

func scanEntry(row pgx.Row) (PriceEntry, error) {
	var (
		e     PriceEntry
		bid   *uuid.UUID
		bname *string
		price string
		from  time.Time
		to    *time.Time
	)
	err := row.Scan(&e.ID, &e.Variant.ID, &e.Variant.ProductID, &e.Variant.ProductName, &e.Variant.Name, &e.Variant.SKU,
		&e.Variant.UnitCode, &bid, &bname, &e.UnitID, &price, &from, &to, &e.UpdatedAt)
	if err != nil {
		return e, err
	}
	if bid != nil {
		e.Branch = &Ref{ID: *bid, Name: *bname}
	}
	e.Price = money.FormatDB(price)
	e.EffectiveFrom = from.Format(dateLayout)
	e.EffectiveTo = fmtDate(to)
	return e, nil
}

func loadEntry(ctx context.Context, tx pgx.Tx, o Owner, ownerID, id uuid.UUID) (PriceEntry, error) {
	e, err := scanEntry(tx.QueryRow(ctx, entrySelect+entryJoins(o)+` WHERE e.id = $1 AND e.`+o.column+` = $2`, id, ownerID))
	if errors.Is(err, pgx.ErrNoRows) {
		return e, apperr.NotFound("Price not found.")
	}
	return e, err
}

var EntryListSpec = listq.Spec{
	Sorts: map[string]string{
		"product_name": "lower(p.name)", "sku": "upper(v.sku)", "price": "e.price",
		"effective_from": "e.effective_from", "updated_at": "e.updated_at",
	},
	DefaultSort: "product_name,sku,effective_from",
	IDColumn:    "e.id",
}

type EntryFilter struct {
	VariantID *uuid.UUID
	BranchID  *uuid.UUID
	ActiveOn  *time.Time // only entries in force on this date
}

func (s *Service) Entries(ctx context.Context, o Owner, ownerID uuid.UUID, p listq.Params, f EntryFilter) ([]PriceEntry, listq.Meta, error) {
	var w listq.Where
	w.Add("e."+o.column+" = ?", ownerID)
	if f.VariantID != nil {
		w.Add("e.variant_id = ?", *f.VariantID)
	}
	if f.BranchID != nil {
		w.Add("e.branch_id = ?", *f.BranchID)
	}
	if f.ActiveOn != nil {
		w.Add("e.effective_from <= ? AND (e.effective_to IS NULL OR e.effective_to > ?)", *f.ActiveOn, *f.ActiveOn)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(p.name ILIKE ? OR v.name ILIKE ? OR v.sku ILIKE ?)", like, like, like)
	}
	var (
		out   = []PriceEntry{}
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+o.ownerTable+` WHERE id = $1)`, ownerID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.NotFound(o.notFound)
		}
		if err := tx.QueryRow(ctx, `SELECT count(*)`+entryJoins(o)+` `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, entrySelect+entryJoins(o)+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PriceEntry, error) { return scanEntry(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) CreateEntry(ctx context.Context, o Owner, ownerID uuid.UUID, in EntryInput) (PriceEntry, error) {
	if in.VariantID == uuid.Nil {
		return PriceEntry{}, fieldErr("variant_id", "Choose a product variant.")
	}
	var out PriceEntry
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, o, ownerID); err != nil {
			return err
		}
		e, err := in.parse(ctx, tx)
		if err != nil {
			return err
		}
		unit, err := saleUnit(ctx, tx, in.VariantID, "variant_id")
		if err != nil {
			return err
		}
		if err := checkOverlap(ctx, tx, o, ownerID, in.VariantID, unit, e, nil); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		uid := tc(ctx).UserID
		_, err = tx.Exec(ctx, `INSERT INTO `+o.table+` (id, tenant_id, `+o.column+`, variant_id, branch_id, unit_id, price,
				effective_from, effective_to, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7::numeric, $8, $9, $10, $10)`,
			id, tc(ctx).TenantID, ownerID, in.VariantID, e.branchID, unit, e.price, e.from, e.to, uid)
		if err != nil {
			return entryWriteErr(o, err)
		}
		if out, err = loadEntry(ctx, tx, o, ownerID, id); err != nil {
			return err
		}
		return record(ctx, tx, o.entity+".created", o.entity, id, nil, out)
	})
	return out, err
}

// UpdateEntry replaces branch, price and dates; the variant is fixed.
func (s *Service) UpdateEntry(ctx context.Context, o Owner, ownerID, id uuid.UUID, in EntryInput) (PriceEntry, error) {
	var out PriceEntry
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, o, ownerID); err != nil {
			return err
		}
		before, err := loadEntry(ctx, tx, o, ownerID, id)
		if err != nil {
			return err
		}
		if in.VariantID != uuid.Nil && in.VariantID != before.Variant.ID {
			return fieldErr("variant_id", "The item of a price can't change. Add a new price instead.")
		}
		e, err := in.parse(ctx, tx)
		if err != nil {
			return err
		}
		if err := checkOverlap(ctx, tx, o, ownerID, before.Variant.ID, before.UnitID, e, &id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE `+o.table+` SET branch_id = $2, price = $3::numeric, effective_from = $4,
			effective_to = $5, updated_by = $6 WHERE id = $1`, id, e.branchID, e.price, e.from, e.to, tc(ctx).UserID)
		if err != nil {
			return entryWriteErr(o, err)
		}
		if out, err = loadEntry(ctx, tx, o, ownerID, id); err != nil {
			return err
		}
		return record(ctx, tx, o.entity+".updated", o.entity, id, before, out)
	})
	return out, err
}

func (s *Service) DeleteEntry(ctx context.Context, o Owner, ownerID, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, o, ownerID); err != nil {
			return err
		}
		before, err := loadEntry(ctx, tx, o, ownerID, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM `+o.table+` WHERE id = $1`, id); err != nil {
			return err
		}
		return record(ctx, tx, o.entity+".deleted", o.entity, id, before, nil)
	})
}
