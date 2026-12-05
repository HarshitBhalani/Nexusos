package pricing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// PriceList applies to sales on its channel and branches during its window.
// When several apply, the winner is the highest priority, then the latest
// effective_from, then the highest sequence (R4).
type PriceList struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Channel       string     `json:"channel"`
	Priority      int        `json:"priority"`
	Sequence      int        `json:"sequence"`
	EffectiveFrom string     `json:"effective_from"`
	EffectiveTo   *string    `json:"effective_to"`
	Status        string     `json:"status"`
	Branches      []Ref      `json:"branches"` // empty = all branches
	ItemCount     int        `json:"item_count"`
	ArchivedAt    *time.Time `json:"archived_at"`
	Version       int        `json:"version"`
}

type PriceListInput struct {
	Name          string      `json:"name"`
	Channel       *string     `json:"channel"`
	Priority      *int        `json:"priority"`
	Sequence      *int        `json:"sequence"` // default: next free
	EffectiveFrom *string     `json:"effective_from"`
	EffectiveTo   *string     `json:"effective_to"`
	Status        *string     `json:"status"`
	BranchIDs     []uuid.UUID `json:"branch_ids"`
}

type PriceListPatch struct {
	Name          httpx.Optional[string]      `json:"name"`
	Channel       httpx.Optional[string]      `json:"channel"`
	Priority      httpx.Optional[int]         `json:"priority"`
	Sequence      httpx.Optional[int]         `json:"sequence"`
	EffectiveFrom httpx.Optional[string]      `json:"effective_from"`
	EffectiveTo   httpx.Optional[string]      `json:"effective_to"`
	Status        httpx.Optional[string]      `json:"status"`
	BranchIDs     httpx.Optional[[]uuid.UUID] `json:"branch_ids"`
	Version       *int                        `json:"version"`
}

type listFields struct {
	name, channel, status string
	priority              int
	sequence              *int
	from                  time.Time
	to                    *time.Time
	branchIDs             []uuid.UUID
}

func (l *listFields) validate(f httpx.FieldErrors) {
	l.name = strings.TrimSpace(l.name)
	if n := runes(l.name); n < 1 || n > 80 {
		f.Add("name", "Use 1–80 characters.")
	}
	if l.channel != "retail" && l.channel != "bulk" && l.channel != "all" {
		f.Add("channel", "Use retail, bulk or all.")
	}
	if l.status != "active" && l.status != "inactive" {
		f.Add("status", "Use active or inactive.")
	}
	if l.priority < -1000 || l.priority > 1000 {
		f.Add("priority", "Use a number from -1000 to 1000.")
	}
	if l.sequence != nil && (*l.sequence < 1 || *l.sequence > 1_000_000) {
		f.Add("sequence", "Use a number from 1 to 1000000.")
	}
	if l.to != nil && !l.to.After(l.from) {
		f.Add("effective_to", "The end date must be after the start date (the end date is not included).")
	}
	if len(l.branchIDs) > 200 {
		f.Add("branch_ids", "Choose at most 200 branches.")
	}
	slices.SortFunc(l.branchIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	l.branchIDs = slices.Compact(l.branchIDs)
}

const priceListSelect = `SELECT l.id, l.name, l.channel, l.priority, l.sequence, l.effective_from, l.effective_to,
	l.status, l.archived_at, l.version,
	(SELECT count(*) FROM price_list_items i WHERE i.price_list_id = l.id),
	COALESCE((SELECT json_agg(json_build_object('id', b.id, 'name', b.name) ORDER BY b.name)
	          FROM price_list_branches lb JOIN branches b ON b.id = lb.branch_id WHERE lb.price_list_id = l.id), '[]')
	FROM price_lists l`

func scanPriceList(row pgx.Row) (PriceList, error) {
	var (
		l    PriceList
		from time.Time
		to   *time.Time
	)
	err := row.Scan(&l.ID, &l.Name, &l.Channel, &l.Priority, &l.Sequence, &from, &to, &l.Status, &l.ArchivedAt, &l.Version,
		&l.ItemCount, &l.Branches)
	l.EffectiveFrom, l.EffectiveTo = from.Format(dateLayout), fmtDate(to)
	return l, err
}

func (s *Service) PriceLists(ctx context.Context, includeArchived bool) ([]PriceList, error) {
	out := []PriceList{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, priceListSelect+` WHERE $1 OR l.archived_at IS NULL
			ORDER BY l.priority DESC, l.effective_from DESC, l.sequence DESC`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PriceList, error) { return scanPriceList(r) })
		return err
	})
	return out, err
}

func loadPriceList(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PriceList, error) {
	l, err := scanPriceList(tx.QueryRow(ctx, priceListSelect+` WHERE l.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return l, apperr.NotFound("Price list not found.")
	}
	return l, err
}

func (s *Service) PriceList(ctx context.Context, id uuid.UUID) (PriceList, error) {
	var l PriceList
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		l, err = loadPriceList(ctx, tx, id)
		return err
	})
	return l, err
}

func priceListWriteErr(err error) error {
	switch {
	case database.IsUniqueViolation(err, "price_lists_name_uq"):
		return apperr.Conflict("DUPLICATE_NAME", "A price list with this name already exists.")
	case database.IsUniqueViolation(err, "price_lists_tenant_id_sequence_key"):
		return apperr.Conflict("DUPLICATE_SEQUENCE", "Another price list already uses this sequence number.")
	}
	return err
}

func saveBranches(ctx context.Context, tx pgx.Tx, listID uuid.UUID, ids []uuid.UUID) error {
	if _, err := tx.Exec(ctx, `DELETE FROM price_list_branches WHERE price_list_id = $1`, listID); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	var found int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE id = ANY($1)`, ids).Scan(&found); err != nil {
		return err
	}
	if found != len(ids) {
		return fieldErr("branch_ids", "One or more branches were not found.")
	}
	_, err := tx.Exec(ctx, `INSERT INTO price_list_branches (tenant_id, price_list_id, branch_id)
		SELECT $1, $2, unnest($3::uuid[])`, tc(ctx).TenantID, listID, ids)
	return err
}

func (s *Service) CreatePriceList(ctx context.Context, in PriceListInput) (PriceList, error) {
	var out PriceList
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		f := httpx.FieldErrors{}
		l := listFields{name: in.Name, channel: "all", status: "active", sequence: in.Sequence, branchIDs: in.BranchIDs}
		if in.Channel != nil {
			l.channel = *in.Channel
		}
		if in.Status != nil {
			l.status = *in.Status
		}
		if in.Priority != nil {
			l.priority = *in.Priority
		}
		if in.EffectiveFrom != nil {
			if d := parseDate(*in.EffectiveFrom, "effective_from", f); d != nil {
				l.from = *d
			}
		} else {
			today, err := tenantToday(ctx, tx)
			if err != nil {
				return err
			}
			l.from = today
		}
		if in.EffectiveTo != nil {
			l.to = parseDate(*in.EffectiveTo, "effective_to", f)
		}
		l.validate(f)
		if err := f.Err(); err != nil {
			return err
		}
		if l.sequence == nil {
			var next int
			// Serialise sequence allocation per tenant.
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('price_list_sequence:' || $1::text))`, tc(ctx).TenantID); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT COALESCE(max(sequence), 0) + 1 FROM price_lists`).Scan(&next); err != nil {
				return err
			}
			l.sequence = &next
		}
		id := uuid.Must(uuid.NewV7())
		_, err := tx.Exec(ctx, `INSERT INTO price_lists (id, tenant_id, name, channel, priority, sequence, effective_from, effective_to, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, tc(ctx).TenantID, l.name, l.channel, l.priority, *l.sequence, l.from, l.to, l.status)
		if err != nil {
			return priceListWriteErr(err)
		}
		if err := saveBranches(ctx, tx, id, l.branchIDs); err != nil {
			return err
		}
		if out, err = loadPriceList(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "price_list.created", "price_list", id, nil, out)
	})
	return out, err
}

func (s *Service) UpdatePriceList(ctx context.Context, id uuid.UUID, in PriceListPatch) (PriceList, error) {
	if in.Version == nil {
		return PriceList{}, fieldErr("version", "Send the version you loaded.")
	}
	var out PriceList
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "price_lists", id, *in.Version, "Price list not found."); err != nil {
			return err
		}
		before, err := loadPriceList(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.ArchivedAt != nil {
			return apperr.Conflict("ARCHIVED", "Restore the price list first.")
		}
		f := httpx.FieldErrors{}
		seq := before.Sequence
		l := listFields{name: before.Name, channel: before.Channel, status: before.Status, priority: before.Priority, sequence: &seq}
		l.from, _ = time.Parse(dateLayout, before.EffectiveFrom)
		if before.EffectiveTo != nil {
			t, _ := time.Parse(dateLayout, *before.EffectiveTo)
			l.to = &t
		}
		for _, b := range before.Branches {
			l.branchIDs = append(l.branchIDs, b.ID)
		}
		set := func(o httpx.Optional[string], dst *string, field string) {
			if o.Set {
				if o.Null {
					f.Add(field, "This field can't be empty.")
				}
				*dst = o.Value
			}
		}
		set(in.Name, &l.name, "name")
		set(in.Channel, &l.channel, "channel")
		set(in.Status, &l.status, "status")
		if in.Priority.Set {
			if in.Priority.Null {
				f.Add("priority", "This field can't be empty.")
			}
			l.priority = in.Priority.Value
		}
		if in.Sequence.Set {
			if in.Sequence.Null {
				f.Add("sequence", "This field can't be empty.")
			}
			l.sequence = &in.Sequence.Value
		}
		if in.EffectiveFrom.Set {
			if in.EffectiveFrom.Null {
				f.Add("effective_from", "This field can't be empty.")
			} else if d := parseDate(in.EffectiveFrom.Value, "effective_from", f); d != nil {
				l.from = *d
			}
		}
		if in.EffectiveTo.Set {
			l.to = nil
			if !in.EffectiveTo.Null {
				l.to = parseDate(in.EffectiveTo.Value, "effective_to", f)
			}
		}
		if in.BranchIDs.Set {
			l.branchIDs = in.BranchIDs.Value // null = all branches
		}
		l.validate(f)
		if err := f.Err(); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE price_lists SET name = $2, channel = $3, priority = $4, sequence = $5,
			effective_from = $6, effective_to = $7, status = $8, version = version + 1 WHERE id = $1`,
			id, l.name, l.channel, l.priority, *l.sequence, l.from, l.to, l.status)
		if err != nil {
			return priceListWriteErr(err)
		}
		if in.BranchIDs.Set {
			if err := saveBranches(ctx, tx, id, l.branchIDs); err != nil {
				return err
			}
		}
		if out, err = loadPriceList(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "price_list.updated", "price_list", id, before, out)
	})
	return out, err
}

func (s *Service) ArchivePriceList(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := setArchived(ctx, tx, "price_lists", id, archive, "Price list not found."); err != nil {
			return priceListWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "price_list.archived", false: "price_list.restored"}[archive],
			"price_list", id, nil, nil)
	})
}

// ───────────────────────────── Price list items ─────────────────────────────

type ListItem struct {
	ID        uuid.UUID  `json:"id"`
	Variant   VariantRef `json:"variant"`
	UnitID    uuid.UUID  `json:"unit_id"`
	Price     string     `json:"price"`
	UpdatedAt time.Time  `json:"updated_at"`
}

type ListItemInput struct {
	VariantID uuid.UUID `json:"variant_id"`
	Price     string    `json:"price"`
}

type ListItemsInput struct {
	Items []ListItemInput `json:"items"`
}

const maxItemsPerCall = 500

var ListItemSpec = listq.Spec{
	Sorts:       map[string]string{"product_name": "lower(p.name)", "sku": "upper(v.sku)", "price": "i.price", "updated_at": "i.updated_at"},
	DefaultSort: "product_name,sku",
	IDColumn:    "i.id",
}

const listItemFrom = ` FROM price_list_items i
	JOIN product_variants v ON v.id = i.variant_id
	JOIN products p ON p.id = v.product_id
	JOIN units u ON u.id = i.unit_id`

func (s *Service) ListItems(ctx context.Context, listID uuid.UUID, p listq.Params) ([]ListItem, listq.Meta, error) {
	var w listq.Where
	w.Add("i.price_list_id = ?", listID)
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(p.name ILIKE ? OR v.name ILIKE ? OR v.sku ILIKE ?)", like, like, like)
	}
	var (
		out   = []ListItem{}
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := loadPriceList(ctx, tx, listID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*)`+listItemFrom+` `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT i.id, v.id, p.id, p.name, v.name, v.sku, u.code, i.unit_id, i.price::text, i.updated_at`+
			listItemFrom+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ListItem, error) {
			var (
				it    ListItem
				price string
			)
			err := r.Scan(&it.ID, &it.Variant.ID, &it.Variant.ProductID, &it.Variant.ProductName, &it.Variant.Name,
				&it.Variant.SKU, &it.Variant.UnitCode, &it.UnitID, &price, &it.UpdatedAt)
			it.Price = money.FormatDB(price)
			return it, err
		})
		return err
	})
	return out, p.Meta(total), err
}

// UpsertListItems sets the price of each variant on the list (insert or
// replace), all or nothing. It returns the number of rows written.
func (s *Service) UpsertListItems(ctx context.Context, listID uuid.UUID, in ListItemsInput) (int, error) {
	f := httpx.FieldErrors{}
	if len(in.Items) == 0 || len(in.Items) > maxItemsPerCall {
		f.Add("items", fmt.Sprintf("Send 1–%d items.", maxItemsPerCall))
	}
	seen := map[uuid.UUID]int{}
	variants := make([]uuid.UUID, 0, len(in.Items))
	prices := make([]string, 0, len(in.Items))
	for i, it := range in.Items {
		prefix := fmt.Sprintf("items[%d].", i)
		if j, dup := seen[it.VariantID]; dup {
			f.Add(prefix+"variant_id", fmt.Sprintf("Same item as items[%d].", j))
		}
		seen[it.VariantID] = i
		p, err := money.Parse(it.Price, money.Price)
		if err != nil {
			f.Add(prefix+"price", err.Error())
		}
		variants = append(variants, it.VariantID)
		prices = append(prices, p.String())
	}
	if err := f.Err(); err != nil {
		return 0, err
	}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, Owner{ownerTable: "price_lists", notFound: "Price list not found."}, listID); err != nil {
			return err
		}
		// Resolve sale units; report every unknown or archived variant at once.
		rows, err := tx.Query(ctx, `SELECT v.id, p.unit_id FROM product_variants v JOIN products p ON p.id = v.product_id
			WHERE v.id = ANY($1) AND v.archived_at IS NULL AND p.archived_at IS NULL`, variants)
		if err != nil {
			return err
		}
		units := map[uuid.UUID]uuid.UUID{}
		var vid, uid uuid.UUID
		if _, err := pgx.ForEachRow(rows, []any{&vid, &uid}, func() error { units[vid] = uid; return nil }); err != nil {
			return err
		}
		unitIDs := make([]uuid.UUID, len(variants))
		for i, v := range variants {
			u, ok := units[v]
			if !ok {
				f.Add(fmt.Sprintf("items[%d].variant_id", i), "Product variant not found or archived.")
			}
			unitIDs[i] = u
		}
		if err := f.Err(); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO price_list_items (id, tenant_id, price_list_id, variant_id, unit_id, price, updated_by)
			SELECT gen_random_uuid(), $1, $2, x.variant_id, x.unit_id, x.price::numeric, $6
			FROM unnest($3::uuid[], $4::uuid[], $5::text[]) AS x (variant_id, unit_id, price)
			ON CONFLICT (price_list_id, variant_id, unit_id)
			DO UPDATE SET price = EXCLUDED.price, updated_by = EXCLUDED.updated_by`,
			tc(ctx).TenantID, listID, variants, unitIDs, prices, tc(ctx).UserID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE price_lists SET version = version + 1 WHERE id = $1`, listID); err != nil {
			return err
		}
		return record(ctx, tx, "price_list.items_set", "price_list", listID, nil, map[string]any{"count": len(variants)})
	})
	return len(variants), err
}

func (s *Service) DeleteListItem(ctx context.Context, listID, itemID uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockOwner(ctx, tx, Owner{ownerTable: "price_lists", notFound: "Price list not found."}, listID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM price_list_items WHERE id = $1 AND price_list_id = $2`, itemID, listID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return apperr.NotFound("Price list item not found.")
		}
		if _, err := tx.Exec(ctx, `UPDATE price_lists SET version = version + 1 WHERE id = $1`, listID); err != nil {
			return err
		}
		return record(ctx, tx, "price_list.item_deleted", "price_list", listID, nil, map[string]any{"item_id": itemID})
	})
}
