package inventory

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// StockLevel is one variant's stock in one branch. available = on_hand − reserved.
type StockLevel struct {
	Branch       BranchRef  `json:"branch"`
	Variant      VariantRef `json:"variant"`
	OnHand       string     `json:"on_hand"`
	Reserved     string     `json:"reserved"`
	Available    string     `json:"available"`
	ReorderLevel *string    `json:"reorder_level"`
	LowStock     bool       `json:"low_stock"`
	UpdatedAt    *time.Time `json:"updated_at"`
}

var StockListSpec = listq.Spec{
	Sorts: map[string]string{
		"product": "p.name", "sku": "v.sku", "on_hand": "COALESCE(sb.on_hand, 0)",
		"available": "COALESCE(sb.on_hand, 0) - COALESCE(sb.reserved, 0)",
	},
	DefaultSort: "product",
	IDColumn:    "v.id",
}

type StockFilter struct {
	BranchID   uuid.UUID
	CategoryID *uuid.UUID
	LowStock   bool
	// InStock limits the list to variants with stock on hand (≠ 0).
	InStock bool
}

const lowStockCond = `sb.reorder_level IS NOT NULL AND sb.on_hand - sb.reserved <= sb.reorder_level`

const levelColumns = `b.id, b.name, b.code, v.id, v.sku, v.name, p.id, p.name, u.code, u.decimals_allowed,
	COALESCE(sb.on_hand, 0)::text, COALESCE(sb.reserved, 0)::text, (COALESCE(sb.on_hand, 0) - COALESCE(sb.reserved, 0))::text,
	sb.reorder_level::text, COALESCE(` + lowStockCond + `, false), sb.updated_at`

func scanLevel(r pgx.Row) (StockLevel, error) {
	var (
		l                       StockLevel
		onHand, reserved, avail string
		reorder                 *string
	)
	err := r.Scan(&l.Branch.ID, &l.Branch.Name, &l.Branch.Code, &l.Variant.ID, &l.Variant.SKU, &l.Variant.Name,
		&l.Variant.ProductID, &l.Variant.ProductName, &l.Variant.Unit.Code, &l.Variant.Unit.DecimalsAllowed,
		&onHand, &reserved, &avail, &reorder, &l.LowStock, &l.UpdatedAt)
	l.OnHand, l.Reserved, l.Available = money.FormatDB(onHand), money.FormatDB(reserved), money.FormatDB(avail)
	if reorder != nil {
		v := money.FormatDB(*reorder)
		l.ReorderLevel = &v
	}
	return l, err
}

// Stock lists the stock of every active, stock-tracked variant in one branch
// (variants never stocked there show zero).
func (s *Service) Stock(ctx context.Context, p listq.Params, f StockFilter) ([]StockLevel, listq.Meta, error) {
	if !allowedIn(ctx, permissions.StockView, f.BranchID) {
		return nil, listq.Meta{}, errBranchDenied()
	}
	var w listq.Where
	w.Add("p.track_stock AND p.archived_at IS NULL AND v.archived_at IS NULL")
	if f.CategoryID != nil {
		w.Add(`p.category_id IN (WITH RECURSIVE sub AS (SELECT id, 0 AS d FROM categories WHERE id = ?
			UNION ALL SELECT c.id, sub.d + 1 FROM categories c JOIN sub ON c.parent_id = sub.id WHERE sub.d < 10) SELECT id FROM sub)`,
			*f.CategoryID)
	}
	if f.LowStock {
		w.Add(lowStockCond)
	}
	if f.InStock {
		w.Add("COALESCE(sb.on_hand, 0) <> 0")
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(p.name ILIKE ? OR v.sku ILIKE ? OR v.barcode = ? OR v.name ILIKE ?)", like, like, p.Q, like)
	}
	branch := w.Arg(f.BranchID)
	from := `FROM product_variants v
		JOIN products p ON p.id = v.product_id
		JOIN units u ON u.id = p.unit_id
		JOIN branches b ON b.id = ` + branch + `
		LEFT JOIN stock_balances sb ON sb.branch_id = b.id AND sb.variant_id = v.id `
	out := []StockLevel{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := loadBranch(ctx, tx, f.BranchID, "branch_id"); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) `+from+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT `+levelColumns+` `+from+w.SQL()+` ORDER BY `+p.OrderBy()+
			` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StockLevel, error) { return scanLevel(r) })
		return err
	})
	return out, p.Meta(total), err
}

// VariantStock is one variant's stock in every branch the caller can see.
func (s *Service) VariantStock(ctx context.Context, variantID uuid.UUID) ([]StockLevel, error) {
	out := []StockLevel{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM product_variants WHERE id = $1)`, variantID).
			Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return apperr.NotFound("Item not found.")
		}
		rows, err := tx.Query(ctx, `SELECT `+levelColumns+` FROM branches b
			JOIN product_variants v ON v.id = $1
			JOIN products p ON p.id = v.product_id
			JOIN units u ON u.id = p.unit_id
			LEFT JOIN stock_balances sb ON sb.branch_id = b.id AND sb.variant_id = v.id
			WHERE b.archived_at IS NULL OR sb.on_hand <> 0
			ORDER BY b.is_default DESC, b.name`, variantID)
		if err != nil {
			return err
		}
		all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (StockLevel, error) { return scanLevel(r) })
		for _, l := range all {
			if allowedIn(ctx, permissions.StockView, l.Branch.ID) {
				out = append(out, l)
			}
		}
		return err
	})
	return out, err
}

// MovementEntry is one line of the stock ledger.
type MovementEntry struct {
	ID           uuid.UUID  `json:"id"`
	OccurredAt   time.Time  `json:"occurred_at"`
	Branch       BranchRef  `json:"branch"`
	Variant      VariantRef `json:"variant"`
	Type         string     `json:"type"`
	Qty          string     `json:"qty"`
	BalanceAfter string     `json:"balance_after"`
	Source       struct {
		Type   string    `json:"type"`
		ID     uuid.UUID `json:"id"`
		Number *string   `json:"number"`
	} `json:"source"`
	PostedBy *Ref `json:"posted_by"`
}

var MovementListSpec = listq.Spec{
	Sorts:       map[string]string{"occurred_at": "m.occurred_at"},
	DefaultSort: "-occurred_at",
	IDColumn:    "m.id",
}

type MovementFilter struct {
	BranchID  uuid.UUID
	VariantID *uuid.UUID
	Types     []string
	From, To  *time.Time // business dates in the branch time zone, inclusive
}

// MovementTypes lists the movement types.
var MovementTypes = []string{MoveOpening, MoveSale, MoveSaleReturn, "dispatch", "delivery", "handover", MoveAdjustment,
	MoveTransferOut, MoveTransferIn, MoveDamage, MoveProductionIn, MoveProductionOut}

func (s *Service) Movements(ctx context.Context, p listq.Params, f MovementFilter) ([]MovementEntry, listq.Meta, error) {
	if !allowedIn(ctx, permissions.StockView, f.BranchID) {
		return nil, listq.Meta{}, errBranchDenied()
	}
	var w listq.Where
	w.Add("m.branch_id = ?", f.BranchID)
	if f.VariantID != nil {
		w.Add("m.variant_id = ?", *f.VariantID)
	}
	if len(f.Types) > 0 {
		w.Add("m.movement_type = ANY(?)", f.Types)
	}
	if f.From != nil {
		w.Add("(m.occurred_at AT TIME ZONE b.timezone)::date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("(m.occurred_at AT TIME ZONE b.timezone)::date <= ?", *f.To)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(p.name ILIKE ? OR v.sku ILIKE ? OR v.barcode = ?)", like, like, p.Q)
	}
	from := `FROM stock_movements m
		JOIN branches b ON b.id = m.branch_id
		JOIN product_variants v ON v.id = m.variant_id
		JOIN products p ON p.id = v.product_id
		JOIN units u ON u.id = p.unit_id
		LEFT JOIN users pu ON pu.id = m.posted_by
		LEFT JOIN stock_documents sd ON m.source_type = 'stock_document' AND sd.id = m.source_id `
	out := []MovementEntry{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) `+from+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `SELECT m.id, m.occurred_at, b.id, b.name, b.code, v.id, v.sku, v.name, p.id, p.name,
			u.code, u.decimals_allowed, m.movement_type, m.qty::text, m.balance_after::text, m.source_type, m.source_id,
			sd.number, pu.id, pu.name `+from+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (MovementEntry, error) {
			var (
				e          MovementEntry
				qty, after string
				uid        *uuid.UUID
				uname      *string
			)
			err := r.Scan(&e.ID, &e.OccurredAt, &e.Branch.ID, &e.Branch.Name, &e.Branch.Code, &e.Variant.ID, &e.Variant.SKU,
				&e.Variant.Name, &e.Variant.ProductID, &e.Variant.ProductName, &e.Variant.Unit.Code,
				&e.Variant.Unit.DecimalsAllowed, &e.Type, &qty, &after, &e.Source.Type, &e.Source.ID, &e.Source.Number,
				&uid, &uname)
			e.Qty, e.BalanceAfter, e.PostedBy = money.FormatDB(qty), money.FormatDB(after), optRef(uid, uname)
			return e, err
		})
		return err
	})
	return out, p.Meta(total), err
}

// ReorderInput sets or clears reorder levels in one branch.
type ReorderInput struct {
	BranchID uuid.UUID `json:"branch_id"`
	Items    []struct {
		VariantID    uuid.UUID `json:"variant_id"`
		ReorderLevel *string   `json:"reorder_level"` // null clears it
	} `json:"items"`
}

// SetReorderLevels sets the low-stock thresholds of up to 500 variants.
func (s *Service) SetReorderLevels(ctx context.Context, in ReorderInput) error {
	if !allowedIn(ctx, permissions.StockReorderEdit, in.BranchID) {
		return errBranchDenied()
	}
	f := httpx.FieldErrors{}
	if len(in.Items) == 0 || len(in.Items) > maxLines {
		f.Add("items", fmt.Sprintf("Send 1 to %d items.", maxLines))
	}
	levels := make([]*decimal.Decimal, len(in.Items))
	for i, it := range in.Items {
		if it.ReorderLevel == nil {
			continue
		}
		d, err := money.Parse(*it.ReorderLevel, money.Spec{MaxScale: 4, Max: &maxQty})
		if err != nil {
			f.Add(fmt.Sprintf("items[%d].reorder_level", i), err.Error())
			continue
		}
		levels[i] = &d
	}
	if err := f.Err(); err != nil {
		return err
	}
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := loadBranch(ctx, tx, in.BranchID, "branch_id"); err != nil {
			return err
		}
		t := tc(ctx)
		changes := make([]map[string]any, 0, len(in.Items))
		for i, it := range in.Items {
			var tracked bool
			err := tx.QueryRow(ctx, `SELECT p.track_stock FROM product_variants v JOIN products p ON p.id = v.product_id
				WHERE v.id = $1`, it.VariantID).Scan(&tracked)
			if err == pgx.ErrNoRows || err == nil && !tracked {
				return rowops.FieldErr(fmt.Sprintf("items[%d].variant_id", i), "Item not found or doesn't track stock.")
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO stock_balances (tenant_id, branch_id, variant_id, reorder_level)
				VALUES ($1, $2, $3, $4) ON CONFLICT (tenant_id, branch_id, variant_id)
				DO UPDATE SET reorder_level = EXCLUDED.reorder_level`, t.TenantID, in.BranchID, it.VariantID, levels[i]); err != nil {
				return err
			}
			changes = append(changes, map[string]any{"variant_id": it.VariantID, "reorder_level": it.ReorderLevel})
		}
		return rowops.Record(ctx, tx, "inventory.reorder_levels_set", "branch", in.BranchID, nil,
			map[string]any{"items": changes})
	})
}
