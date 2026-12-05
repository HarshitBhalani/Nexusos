// Package catalog manages categories, brands, units, tax classes, products
// and variants (doc 05 §3).
package catalog

import (
	"context"
	"errors"
	"fmt"
	"regexp"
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

type Service struct {
	tx    *database.TxManager
	links Linker
}

func NewService(tx *database.TxManager) *Service { return &Service{tx: tx} }

var (
	tc           = rowops.Tenancy
	errVersion   = rowops.ErrVersion
	fieldErr     = rowops.FieldErr
	record       = rowops.Record
	checkVersion = rowops.CheckVersion
	setArchived  = rowops.SetArchived
)

func runes(s string) int { return utf8.RuneCountInString(s) }

// ───────────────────────────── Categories ─────────────────────────────

type Category struct {
	ID         uuid.UUID  `json:"id"`
	ParentID   *uuid.UUID `json:"parent_id"`
	Name       string     `json:"name"`
	SortOrder  int        `json:"sort_order"`
	ArchivedAt *time.Time `json:"archived_at"`
	Version    int        `json:"version"`
}

type CategoryInput struct {
	Name      string     `json:"name"`
	ParentID  *uuid.UUID `json:"parent_id"`
	SortOrder *int       `json:"sort_order"`
	Version   *int       `json:"version"`
}

const maxCategoryDepth = 5

func (in *CategoryInput) validate(update bool) error {
	f := httpx.FieldErrors{}
	in.Name = strings.TrimSpace(in.Name)
	if n := runes(in.Name); n < 1 || n > 80 {
		f.Add("name", "Enter a name (up to 80 characters).")
	}
	if in.SortOrder != nil && (*in.SortOrder < -100000 || *in.SortOrder > 100000) {
		f.Add("sort_order", "Use a number between -100000 and 100000.")
	}
	if update && in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	return f.Err()
}

func categoryWriteErr(err error) error {
	if database.IsUniqueViolation(err, "categories_sibling_name_uq") {
		return apperr.Conflict("DUPLICATE_NAME", "A category with this name already exists at this level.")
	}
	return err
}

const categoryCols = `id, parent_id, name, sort_order, archived_at, version`

func scanCategory(row pgx.Row) (Category, error) {
	var c Category
	err := row.Scan(&c.ID, &c.ParentID, &c.Name, &c.SortOrder, &c.ArchivedAt, &c.Version)
	return c, err
}

func (s *Service) Categories(ctx context.Context, includeArchived bool) ([]Category, error) {
	out := []Category{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+categoryCols+` FROM categories
			WHERE $1 OR archived_at IS NULL ORDER BY sort_order, lower(name), id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Category, error) { return scanCategory(r) })
		return err
	})
	return out, err
}

// checkParent verifies the parent exists, is live, isn't the category itself
// or one of its descendants, and the tree stays within maxCategoryDepth.
func checkParent(ctx context.Context, tx pgx.Tx, id uuid.UUID, parent *uuid.UUID) error {
	if parent == nil {
		return nil
	}
	if *parent == id {
		return fieldErr("parent_id", "A category can't be its own parent.")
	}
	// Walk up from the parent: detects cycles and measures depth.
	var ancestors []uuid.UUID
	err := func() error {
		rows, err := tx.Query(ctx, `
			WITH RECURSIVE up AS (
			  SELECT id, parent_id, archived_at, 1 AS depth FROM categories WHERE id = $1
			  UNION ALL
			  SELECT c.id, c.parent_id, c.archived_at, up.depth + 1 FROM categories c JOIN up ON c.id = up.parent_id
			  WHERE up.depth < 20)
			SELECT id FROM up`, *parent)
		if err != nil {
			return err
		}
		ancestors, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}()
	if err != nil {
		return err
	}
	if len(ancestors) == 0 {
		return fieldErr("parent_id", "Parent category not found.")
	}
	var archived bool
	if err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM categories WHERE id = $1`, *parent).Scan(&archived); err != nil {
		return err
	}
	if archived {
		return fieldErr("parent_id", "The parent category is archived.")
	}
	for _, a := range ancestors {
		if a == id {
			return fieldErr("parent_id", "A category can't be moved under its own subcategory.")
		}
	}
	// Depth of the deepest descendant below id (0 for a new or leaf category).
	var below int
	if err := tx.QueryRow(ctx, `
		WITH RECURSIVE down AS (
		  SELECT id, 0 AS depth FROM categories WHERE id = $1
		  UNION ALL
		  SELECT c.id, down.depth + 1 FROM categories c JOIN down ON c.parent_id = down.id WHERE down.depth < 20)
		SELECT COALESCE(max(depth), 0) FROM down`, id).Scan(&below); err != nil {
		return err
	}
	if len(ancestors)+1+below > maxCategoryDepth {
		return fieldErr("parent_id", fmt.Sprintf("Categories can be nested at most %d levels deep.", maxCategoryDepth))
	}
	return nil
}

func (s *Service) CreateCategory(ctx context.Context, in CategoryInput) (Category, error) {
	if err := in.validate(false); err != nil {
		return Category{}, err
	}
	var c Category
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		id := uuid.Must(uuid.NewV7())
		if err := checkParent(ctx, tx, id, in.ParentID); err != nil {
			return err
		}
		sort := 0
		if in.SortOrder != nil {
			sort = *in.SortOrder
		}
		var err error
		c, err = scanCategory(tx.QueryRow(ctx, `INSERT INTO categories (id, tenant_id, parent_id, name, sort_order)
			VALUES ($1, $2, $3, $4, $5) RETURNING `+categoryCols, id, tc(ctx).TenantID, in.ParentID, in.Name, sort))
		if err != nil {
			return categoryWriteErr(err)
		}
		return record(ctx, tx, "category.created", "category", c.ID, nil, c)
	})
	return c, err
}

func (s *Service) UpdateCategory(ctx context.Context, id uuid.UUID, in CategoryInput) (Category, error) {
	if err := in.validate(true); err != nil {
		return Category{}, err
	}
	var c Category
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := scanCategory(tx.QueryRow(ctx, `SELECT `+categoryCols+` FROM categories WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Category not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersion()
		}
		if err := checkParent(ctx, tx, id, in.ParentID); err != nil {
			return err
		}
		sort := before.SortOrder
		if in.SortOrder != nil {
			sort = *in.SortOrder
		}
		c, err = scanCategory(tx.QueryRow(ctx, `UPDATE categories SET parent_id = $2, name = $3, sort_order = $4,
			version = version + 1 WHERE id = $1 RETURNING `+categoryCols, id, in.ParentID, in.Name, sort))
		if err != nil {
			return categoryWriteErr(err)
		}
		return record(ctx, tx, "category.updated", "category", id, before, c)
	})
	return c, err
}

// ArchiveCategory archives a category without live subcategories. Products
// keep their category reference.
func (s *Service) ArchiveCategory(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if archive {
			var children int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM categories WHERE parent_id = $1 AND archived_at IS NULL`, id).Scan(&children); err != nil {
				return err
			}
			if children > 0 {
				return apperr.Conflict("HAS_CHILDREN", "Archive or move its subcategories first.")
			}
		} else {
			var parentArchived bool
			err := tx.QueryRow(ctx, `SELECT COALESCE(p.archived_at IS NOT NULL, false) FROM categories c
				LEFT JOIN categories p ON p.id = c.parent_id WHERE c.id = $1`, id).Scan(&parentArchived)
			if err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			if parentArchived {
				return apperr.Conflict("PARENT_ARCHIVED", "Restore the parent category first.")
			}
		}
		if err := setArchived(ctx, tx, "categories", id, archive, "Category not found."); err != nil {
			return categoryWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "category.archived", false: "category.restored"}[archive], "category", id, nil, nil)
	})
}

// ───────────────────────────── Brands ─────────────────────────────

type Brand struct {
	ID         uuid.UUID  `json:"id"`
	Name       string     `json:"name"`
	ArchivedAt *time.Time `json:"archived_at"`
	Version    int        `json:"version"`
}

type BrandInput struct {
	Name    string `json:"name"`
	Version *int   `json:"version"`
}

func brandWriteErr(err error) error {
	if database.IsUniqueViolation(err, "brands_name_uq") {
		return apperr.Conflict("DUPLICATE_NAME", "A brand with this name already exists.")
	}
	return err
}

func (in *BrandInput) validate(update bool) error {
	f := httpx.FieldErrors{}
	in.Name = strings.TrimSpace(in.Name)
	if n := runes(in.Name); n < 1 || n > 80 {
		f.Add("name", "Enter a name (up to 80 characters).")
	}
	if update && in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	return f.Err()
}

func scanBrand(row pgx.Row) (Brand, error) {
	var b Brand
	err := row.Scan(&b.ID, &b.Name, &b.ArchivedAt, &b.Version)
	return b, err
}

func (s *Service) Brands(ctx context.Context, includeArchived bool) ([]Brand, error) {
	out := []Brand{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, name, archived_at, version FROM brands
			WHERE $1 OR archived_at IS NULL ORDER BY lower(name), id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Brand, error) { return scanBrand(r) })
		return err
	})
	return out, err
}

func (s *Service) SaveBrand(ctx context.Context, id *uuid.UUID, in BrandInput) (Brand, error) {
	if err := in.validate(id != nil); err != nil {
		return Brand{}, err
	}
	var b Brand
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == nil {
			b, err = scanBrand(tx.QueryRow(ctx, `INSERT INTO brands (id, tenant_id, name) VALUES ($1, $2, $3)
				RETURNING id, name, archived_at, version`, uuid.Must(uuid.NewV7()), tc(ctx).TenantID, in.Name))
			if err != nil {
				return brandWriteErr(err)
			}
			return record(ctx, tx, "brand.created", "brand", b.ID, nil, b)
		}
		if err := checkVersion(ctx, tx, "brands", *id, *in.Version, "Brand not found."); err != nil {
			return err
		}
		b, err = scanBrand(tx.QueryRow(ctx, `UPDATE brands SET name = $2, version = version + 1 WHERE id = $1
			RETURNING id, name, archived_at, version`, *id, in.Name))
		if err != nil {
			return brandWriteErr(err)
		}
		return record(ctx, tx, "brand.updated", "brand", b.ID, nil, b)
	})
	return b, err
}

func (s *Service) ArchiveBrand(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := setArchived(ctx, tx, "brands", id, archive, "Brand not found."); err != nil {
			return brandWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "brand.archived", false: "brand.restored"}[archive], "brand", id, nil, nil)
	})
}

// ───────────────────────────── Units ─────────────────────────────

type Unit struct {
	ID              uuid.UUID  `json:"id"`
	Code            string     `json:"code"`
	Name            string     `json:"name"`
	DecimalsAllowed int        `json:"decimals_allowed"`
	ArchivedAt      *time.Time `json:"archived_at"`
	Version         int        `json:"version"`
}

type UnitInput struct {
	Code            string `json:"code"`
	Name            string `json:"name"`
	DecimalsAllowed *int   `json:"decimals_allowed"`
	Version         *int   `json:"version"`
}

var unitCodePattern = regexp.MustCompile(`^[A-Z][A-Z0-9]{0,9}$`)

func (in *UnitInput) validate(update bool) error {
	f := httpx.FieldErrors{}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	in.Name = strings.TrimSpace(in.Name)
	if !unitCodePattern.MatchString(in.Code) {
		f.Add("code", "Use 1–10 letters or digits starting with a letter, e.g. PCS or KG.")
	}
	if n := runes(in.Name); n < 1 || n > 40 {
		f.Add("name", "Enter a name (up to 40 characters).")
	}
	if in.DecimalsAllowed != nil && (*in.DecimalsAllowed < 0 || *in.DecimalsAllowed > 4) {
		f.Add("decimals_allowed", "Use 0 to 4.")
	}
	if update && in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	return f.Err()
}

func unitWriteErr(err error) error {
	if database.IsUniqueViolation(err, "units_code_uq") {
		return apperr.Conflict("DUPLICATE_CODE", "A unit with this code already exists.")
	}
	return err
}

const unitCols = `id, code, name, decimals_allowed, archived_at, version`

func scanUnit(row pgx.Row) (Unit, error) {
	var u Unit
	err := row.Scan(&u.ID, &u.Code, &u.Name, &u.DecimalsAllowed, &u.ArchivedAt, &u.Version)
	return u, err
}

func (s *Service) Units(ctx context.Context, includeArchived bool) ([]Unit, error) {
	out := []Unit{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+unitCols+` FROM units WHERE $1 OR archived_at IS NULL ORDER BY code, id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Unit, error) { return scanUnit(r) })
		return err
	})
	return out, err
}

func (s *Service) SaveUnit(ctx context.Context, id *uuid.UUID, in UnitInput) (Unit, error) {
	if err := in.validate(id != nil); err != nil {
		return Unit{}, err
	}
	var u Unit
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		if id == nil {
			dec := 0
			if in.DecimalsAllowed != nil {
				dec = *in.DecimalsAllowed
			}
			u, err = scanUnit(tx.QueryRow(ctx, `INSERT INTO units (id, tenant_id, code, name, decimals_allowed)
				VALUES ($1, $2, $3, $4, $5) RETURNING `+unitCols, uuid.Must(uuid.NewV7()), tc(ctx).TenantID, in.Code, in.Name, dec))
			if err != nil {
				return unitWriteErr(err)
			}
			return record(ctx, tx, "unit.created", "unit", u.ID, nil, u)
		}
		before, err := scanUnit(tx.QueryRow(ctx, `SELECT `+unitCols+` FROM units WHERE id = $1 FOR UPDATE`, *id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Unit not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersion()
		}
		dec := before.DecimalsAllowed
		if in.DecimalsAllowed != nil && *in.DecimalsAllowed != dec {
			// Existing quantities were validated against the old precision.
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE unit_id = $1)`, *id).Scan(&used); err != nil {
				return err
			}
			if used {
				return fieldErr("decimals_allowed", "This unit is used by products, so its decimals can't change.")
			}
			dec = *in.DecimalsAllowed
		}
		u, err = scanUnit(tx.QueryRow(ctx, `UPDATE units SET code = $2, name = $3, decimals_allowed = $4, version = version + 1
			WHERE id = $1 RETURNING `+unitCols, *id, in.Code, in.Name, dec))
		if err != nil {
			return unitWriteErr(err)
		}
		return record(ctx, tx, "unit.updated", "unit", u.ID, before, u)
	})
	return u, err
}

func (s *Service) ArchiveUnit(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if archive {
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE unit_id = $1 AND archived_at IS NULL)`, id).Scan(&used); err != nil {
				return err
			}
			if used {
				return apperr.Conflict("IN_USE", "Active products use this unit. Change or archive them first.")
			}
		}
		if err := setArchived(ctx, tx, "units", id, archive, "Unit not found."); err != nil {
			return unitWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "unit.archived", false: "unit.restored"}[archive], "unit", id, nil, nil)
	})
}

// lockRow locks a row for update, or returns not found. table is a trusted constant.
func lockRow(ctx context.Context, tx pgx.Tx, table string, id uuid.UUID, notFound string) error {
	var x int
	err := tx.QueryRow(ctx, `SELECT 1 FROM `+table+` WHERE id = $1 FOR UPDATE`, id).Scan(&x)
	if errors.Is(err, pgx.ErrNoRows) {
		return apperr.NotFound(notFound)
	}
	return err
}
