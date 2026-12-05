// Package pricing manages price groups, price lists and customer-specific
// prices, and resolves the price of a variant for a sale (R4).
package pricing

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

type Service struct{ tx *database.TxManager }

func NewService(tx *database.TxManager) *Service { return &Service{tx: tx} }

var (
	tc           = rowops.Tenancy
	fieldErr     = rowops.FieldErr
	record       = rowops.Record
	checkVersion = rowops.CheckVersion
	setArchived  = rowops.SetArchived
)

const dateLayout = "2006-01-02"

func runes(s string) int { return utf8.RuneCountInString(s) }

// tenantToday is today's date in the tenant's timezone.
func tenantToday(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var d time.Time
	err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM tenants WHERE id = app_current_tenant()`).Scan(&d)
	return d, err
}

func parseDate(s, field string, f httpx.FieldErrors) *time.Time {
	d, err := time.Parse(dateLayout, strings.TrimSpace(s))
	if err != nil {
		f.Add(field, "Use a date like 2026-04-01.")
		return nil
	}
	return &d
}

func fmtDate(d *time.Time) *string {
	if d == nil {
		return nil
	}
	s := d.Format(dateLayout)
	return &s
}

type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// ───────────────────────────── Price groups ─────────────────────────────

// PriceGroup is a named set of prices that customers are assigned to.
type PriceGroup struct {
	ID            uuid.UUID  `json:"id"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	CustomerCount int        `json:"customer_count"` // live customers assigned
	PriceCount    int        `json:"price_count"`
	ArchivedAt    *time.Time `json:"archived_at"`
	Version       int        `json:"version"`
}

type PriceGroupInput struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
}

type PriceGroupPatch struct {
	Name        httpx.Optional[string] `json:"name"`
	Description httpx.Optional[string] `json:"description"`
	Version     *int                   `json:"version"`
}

const priceGroupSelect = `SELECT g.id, g.name, g.description, g.archived_at, g.version,
	(SELECT count(*) FROM customers c WHERE c.price_group_id = g.id AND c.archived_at IS NULL),
	(SELECT count(*) FROM price_group_items i WHERE i.price_group_id = g.id)
	FROM price_groups g`

func scanPriceGroup(row pgx.Row) (PriceGroup, error) {
	var g PriceGroup
	err := row.Scan(&g.ID, &g.Name, &g.Description, &g.ArchivedAt, &g.Version, &g.CustomerCount, &g.PriceCount)
	return g, err
}

func (s *Service) PriceGroups(ctx context.Context, includeArchived bool) ([]PriceGroup, error) {
	out := []PriceGroup{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, priceGroupSelect+` WHERE $1 OR g.archived_at IS NULL ORDER BY lower(g.name), g.id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PriceGroup, error) { return scanPriceGroup(r) })
		return err
	})
	return out, err
}

func loadPriceGroup(ctx context.Context, tx pgx.Tx, id uuid.UUID) (PriceGroup, error) {
	g, err := scanPriceGroup(tx.QueryRow(ctx, priceGroupSelect+` WHERE g.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return g, apperr.NotFound("Price group not found.")
	}
	return g, err
}

func (s *Service) PriceGroup(ctx context.Context, id uuid.UUID) (PriceGroup, error) {
	var g PriceGroup
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		g, err = loadPriceGroup(ctx, tx, id)
		return err
	})
	return g, err
}

func validateGroup(name, desc *string, f httpx.FieldErrors) {
	*name, *desc = strings.TrimSpace(*name), strings.TrimSpace(*desc)
	if n := runes(*name); n < 1 || n > 80 {
		f.Add("name", "Use 1–80 characters.")
	}
	if runes(*desc) > 500 {
		f.Add("description", "Use at most 500 characters.")
	}
}

func priceGroupWriteErr(err error) error {
	if database.IsUniqueViolation(err, "price_groups_name_uq") {
		return apperr.Conflict("DUPLICATE_NAME", "A price group with this name already exists.")
	}
	return err
}

func (s *Service) CreatePriceGroup(ctx context.Context, in PriceGroupInput) (PriceGroup, error) {
	name, desc := in.Name, ""
	if in.Description != nil {
		desc = *in.Description
	}
	f := httpx.FieldErrors{}
	validateGroup(&name, &desc, f)
	if err := f.Err(); err != nil {
		return PriceGroup{}, err
	}
	var g PriceGroup
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO price_groups (id, tenant_id, name, description) VALUES ($1, $2, $3, $4)`,
			id, tc(ctx).TenantID, name, desc); err != nil {
			return priceGroupWriteErr(err)
		}
		var err error
		if g, err = loadPriceGroup(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "price_group.created", "price_group", id, nil, g)
	})
	return g, err
}

func (s *Service) UpdatePriceGroup(ctx context.Context, id uuid.UUID, in PriceGroupPatch) (PriceGroup, error) {
	if in.Version == nil {
		return PriceGroup{}, fieldErr("version", "Send the version you loaded.")
	}
	var g PriceGroup
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "price_groups", id, *in.Version, "Price group not found."); err != nil {
			return err
		}
		before, err := loadPriceGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		name, desc := before.Name, before.Description
		f := httpx.FieldErrors{}
		if in.Name.Set {
			if in.Name.Null {
				f.Add("name", "Enter a name.")
			}
			name = in.Name.Value
		}
		if in.Description.Set {
			desc = in.Description.Value
		}
		validateGroup(&name, &desc, f)
		if err := f.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE price_groups SET name = $2, description = $3, version = version + 1 WHERE id = $1`,
			id, name, desc); err != nil {
			return priceGroupWriteErr(err)
		}
		if g, err = loadPriceGroup(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "price_group.updated", "price_group", id, before, g)
	})
	return g, err
}

func (s *Service) ArchivePriceGroup(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if archive {
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM customers WHERE price_group_id = $1 AND archived_at IS NULL`, id).Scan(&n); err != nil {
				return err
			}
			if n > 0 {
				return apperr.Conflict("IN_USE", "Move the group's customers to another price group first.").
					WithDetails(map[string]any{"customer_count": n})
			}
		}
		if err := setArchived(ctx, tx, "price_groups", id, archive, "Price group not found."); err != nil {
			return priceGroupWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "price_group.archived", false: "price_group.restored"}[archive],
			"price_group", id, nil, nil)
	})
}
