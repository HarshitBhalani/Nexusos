package customers

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// Group is a set of outlets billed through one parent account (A6). Its
// credit terms apply to the group as a whole, in addition to each outlet's.
type Group struct {
	ID             uuid.UUID    `json:"id"`
	Name           string       `json:"name"`
	ParentCustomer *CustomerRef `json:"parent_customer"`
	CreditLimit    *string      `json:"credit_limit"`
	CreditDays     *int         `json:"credit_days"`
	MemberCount    int          `json:"member_count"` // live customers
	ArchivedAt     *time.Time   `json:"archived_at"`
	Version        int          `json:"version"`
}

type GroupInput struct {
	Name        string  `json:"name"`
	CreditLimit *string `json:"credit_limit"`
	CreditDays  *int    `json:"credit_days"`
}

type GroupPatch struct {
	Name             httpx.Optional[string]    `json:"name"`
	ParentCustomerID httpx.Optional[uuid.UUID] `json:"parent_customer_id"`
	CreditLimit      httpx.Optional[string]    `json:"credit_limit"`
	CreditDays       httpx.Optional[int]       `json:"credit_days"`
	Version          *int                      `json:"version"`
}

const groupSelect = `SELECT g.id, g.name, g.credit_limit::text, g.credit_days, g.archived_at, g.version,
	pc.id, pc.code, pc.name,
	(SELECT count(*) FROM customers m WHERE m.group_id = g.id AND m.archived_at IS NULL)
	FROM customer_groups g LEFT JOIN customers pc ON pc.id = g.parent_customer_id`

func scanGroup(row pgx.Row) (Group, error) {
	var (
		g            Group
		limit        *string
		days         *int16
		pid          *uuid.UUID
		pcode, pname *string
	)
	if err := row.Scan(&g.ID, &g.Name, &limit, &days, &g.ArchivedAt, &g.Version, &pid, &pcode, &pname, &g.MemberCount); err != nil {
		return g, err
	}
	g.CreditLimit = fmtMoney(limit)
	if days != nil {
		d := int(*days)
		g.CreditDays = &d
	}
	if pid != nil {
		g.ParentCustomer = &CustomerRef{ID: *pid, Code: *pcode, Name: *pname}
	}
	return g, nil
}

func (s *Service) Groups(ctx context.Context, includeArchived bool) ([]Group, error) {
	out := []Group{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, groupSelect+` WHERE $1 OR g.archived_at IS NULL ORDER BY lower(g.name), g.id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Group, error) { return scanGroup(r) })
		return err
	})
	return out, err
}

func loadGroup(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Group, error) {
	g, err := scanGroup(tx.QueryRow(ctx, groupSelect+` WHERE g.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return g, apperr.NotFound("Customer group not found.")
	}
	return g, err
}

func (s *Service) Group(ctx context.Context, id uuid.UUID) (Group, error) {
	var g Group
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		g, err = loadGroup(ctx, tx, id)
		return err
	})
	return g, err
}

type groupFields struct {
	name     string
	parentID *uuid.UUID
	limit    *decimal.Decimal
	days     *int
}

func (g *groupFields) validate(f httpx.FieldErrors) {
	g.name = trimmed(g.name)
	if n := runes(g.name); n < 1 || n > 80 {
		f.Add("name", "Use 1–80 characters.")
	}
	if g.days != nil && (*g.days < 0 || *g.days > 365) {
		f.Add("credit_days", "Use 0–365 days.")
	}
}

func groupWriteErr(err error) error {
	if database.IsUniqueViolation(err, "customer_groups_name_uq") {
		return apperr.Conflict("DUPLICATE_NAME", "A customer group with this name already exists.")
	}
	return err
}

func (s *Service) CreateGroup(ctx context.Context, in GroupInput) (Group, error) {
	f := httpx.FieldErrors{}
	gf := groupFields{name: in.Name, days: in.CreditDays}
	gf.limit = parseMoneyPtr(in.CreditLimit, money.Price, "credit_limit", f)
	gf.validate(f)
	if err := f.Err(); err != nil {
		return Group{}, err
	}
	var g Group
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO customer_groups (id, tenant_id, name, credit_limit, credit_days)
			VALUES ($1, $2, $3, $4::numeric, $5)`, id, tc(ctx).TenantID, gf.name, dbMoney(gf.limit), gf.days); err != nil {
			return groupWriteErr(err)
		}
		var err error
		if g, err = loadGroup(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "customer_group.created", "customer_group", id, nil, g)
	})
	return g, err
}

func (s *Service) UpdateGroup(ctx context.Context, id uuid.UUID, in GroupPatch) (Group, error) {
	if in.Version == nil {
		return Group{}, fieldErr("version", "Send the version you loaded.")
	}
	var g Group
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "customer_groups", id, *in.Version, "Customer group not found."); err != nil {
			return err
		}
		before, err := loadGroup(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.ArchivedAt != nil {
			return apperr.Conflict("ARCHIVED", "Restore the group first.")
		}
		f := httpx.FieldErrors{}
		gf := groupFields{name: before.Name, days: before.CreditDays}
		if before.ParentCustomer != nil {
			gf.parentID = &before.ParentCustomer.ID
		}
		if before.CreditLimit != nil {
			d := decimal.RequireFromString(*before.CreditLimit)
			gf.limit = &d
		}
		if in.Name.Set {
			if in.Name.Null {
				f.Add("name", "Enter a name.")
			}
			gf.name = in.Name.Value
		}
		if in.ParentCustomerID.Set {
			gf.parentID = in.ParentCustomerID.Ptr()
		}
		if in.CreditLimit.Set {
			gf.limit = parseMoneyPtr(in.CreditLimit.Ptr(), money.Price, "credit_limit", f)
		}
		if in.CreditDays.Set {
			gf.days = in.CreditDays.Ptr()
		}
		gf.validate(f)
		if err := f.Err(); err != nil {
			return err
		}
		if gf.parentID != nil {
			var ok bool
			err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM customers WHERE id = $1 AND group_id = $2 AND archived_at IS NULL)`,
				*gf.parentID, id).Scan(&ok)
			if err != nil {
				return err
			}
			if !ok {
				return fieldErr("parent_customer_id", "The billing account must be an active customer in this group.")
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE customer_groups SET name = $2, parent_customer_id = $3, credit_limit = $4::numeric,
			credit_days = $5, version = version + 1 WHERE id = $1`, id, gf.name, gf.parentID, dbMoney(gf.limit), gf.days); err != nil {
			return groupWriteErr(err)
		}
		if g, err = loadGroup(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "customer_group.updated", "customer_group", id, before, g)
	})
	return g, err
}

func (s *Service) ArchiveGroup(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if archive {
			var members int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM customers WHERE group_id = $1 AND archived_at IS NULL`, id).Scan(&members); err != nil {
				return err
			}
			if members > 0 {
				return apperr.Conflict("IN_USE", "Move or archive the group's customers first.").
					WithDetails(map[string]any{"member_count": members})
			}
		}
		if err := setArchived(ctx, tx, "customer_groups", id, archive, "Customer group not found."); err != nil {
			return groupWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "customer_group.archived", false: "customer_group.restored"}[archive],
			"customer_group", id, nil, nil)
	})
}
