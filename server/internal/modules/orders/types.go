package orders

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// Stock deduction points (C2) a type can use.
var DeductionPoints = []string{"dispatch", "delivery", "handover"}

// OrderType says when an order's stock leaves (C2) and the latest point its
// invoice is issued (R9). The issuance point follows from the deduction
// point: goods that move are invoiced at removal (dispatch), goods collected
// at handover. Issuing earlier (at confirmation) arrives with early invoicing.
type OrderType struct {
	ID                   uuid.UUID `json:"id"`
	Key                  string    `json:"key"`
	Name                 string    `json:"name"`
	IsSystem             bool      `json:"is_system"`
	StockDeductionPoint  string    `json:"stock_deduction_point"`
	InvoiceIssuancePoint string    `json:"invoice_issuance_point"`
	RequiresDelivery     bool      `json:"requires_delivery"`
	RequiresCustomer     bool      `json:"requires_customer"`
	Active               bool      `json:"active"`
	Position             int       `json:"position"`
	UpdatedAt            time.Time `json:"updated_at"`
	Version              int       `json:"version"`
}

// OrderTypeInput creates a custom type; on update only name, active,
// position and requires_customer may change (version required).
type OrderTypeInput struct {
	Key                  *string `json:"key"`
	Name                 *string `json:"name"`
	StockDeductionPoint  *string `json:"stock_deduction_point"`
	InvoiceIssuancePoint *string `json:"invoice_issuance_point"`
	RequiresCustomer     *bool   `json:"requires_customer"`
	Active               *bool   `json:"active"`
	Position             *int    `json:"position"`
	Version              *int    `json:"version"`
}

const typeColumns = `id, key, name, is_system, stock_deduction_point, invoice_issuance_point, requires_delivery,
	requires_customer, active, position, updated_at, version`

func scanType(row pgx.Row) (OrderType, error) {
	var t OrderType
	err := row.Scan(&t.ID, &t.Key, &t.Name, &t.IsSystem, &t.StockDeductionPoint, &t.InvoiceIssuancePoint,
		&t.RequiresDelivery, &t.RequiresCustomer, &t.Active, &t.Position, &t.UpdatedAt, &t.Version)
	return t, err
}

var typeKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{1,29}$`)

// legalIssuance is the latest invoice point for a deduction point (R9).
func legalIssuance(deduction string) string {
	if deduction == "handover" {
		return "handover"
	}
	return "dispatch"
}

func (s *Service) OrderTypes(ctx context.Context, includeInactive bool) ([]OrderType, error) {
	out := []OrderType{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+typeColumns+` FROM order_types WHERE active OR $1
			ORDER BY position, lower(name), id`, includeInactive)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrderType, error) { return scanType(r) })
		return err
	})
	return out, err
}

func validateType(in OrderTypeInput, create bool, f httpx.FieldErrors) {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len([]rune(n)) > 60 {
			f.Add("name", "Enter a name of up to 60 characters.")
		}
	} else if create {
		f.Add("name", "Enter a name.")
	}
	if in.Position != nil && (*in.Position < 0 || *in.Position > 999) {
		f.Add("position", "Use 0–999.")
	}
	if create {
		switch {
		case in.Key == nil:
			f.Add("key", "Enter a short key such as van_sale.")
		case !typeKeyPattern.MatchString(*in.Key):
			f.Add("key", "Use 2–30 lowercase letters, digits or underscores, starting with a letter.")
		}
		switch {
		case in.StockDeductionPoint == nil:
			f.Add("stock_deduction_point", "Choose when stock leaves: dispatch, delivery or handover.")
		case !slices.Contains(DeductionPoints, *in.StockDeductionPoint):
			f.Add("stock_deduction_point", "Use dispatch, delivery or handover.")
		}
		if in.InvoiceIssuancePoint != nil && in.StockDeductionPoint != nil && slices.Contains(DeductionPoints, *in.StockDeductionPoint) {
			legal := legalIssuance(*in.StockDeductionPoint)
			if *in.InvoiceIssuancePoint != "order_confirm" && *in.InvoiceIssuancePoint != legal {
				f.Add("invoice_issuance_point", "Use order_confirm or "+legal+" (invoices can't be issued later than the legal point).")
			}
		}
		return
	}
	if in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	if in.Key != nil {
		f.Add("key", "The key can't be changed.")
	}
	if in.StockDeductionPoint != nil {
		f.Add("stock_deduction_point", "The stock deduction point can't be changed; add a new type instead.")
	}
	if in.InvoiceIssuancePoint != nil {
		f.Add("invoice_issuance_point", "The invoice issuance point can't be changed; add a new type instead.")
	}
}

func typeConflict(err error) error {
	switch {
	case database.IsUniqueViolation(err, "order_types_tenant_id_key_key"):
		return apperr.Conflict("DUPLICATE_ORDER_TYPE", "Another order type already uses this key.")
	case database.IsUniqueViolation(err, "order_types_name_uq"):
		return apperr.Conflict("DUPLICATE_ORDER_TYPE", "Another order type already has this name.")
	}
	return err
}

func (s *Service) CreateOrderType(ctx context.Context, in OrderTypeInput) (OrderType, error) {
	f := httpx.FieldErrors{}
	validateType(in, true, f)
	if err := f.Err(); err != nil {
		return OrderType{}, err
	}
	var out OrderType
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		point := *in.StockDeductionPoint
		issuance := legalIssuance(point)
		if in.InvoiceIssuancePoint != nil {
			issuance = *in.InvoiceIssuancePoint
		}
		requiresCustomer := true
		if in.RequiresCustomer != nil {
			requiresCustomer = *in.RequiresCustomer
		}
		active, position := true, 0
		if in.Active != nil {
			active = *in.Active
		}
		if in.Position != nil {
			position = *in.Position
		}
		var err error
		out, err = scanType(tx.QueryRow(ctx, `INSERT INTO order_types (id, tenant_id, key, name, stock_deduction_point,
				invoice_issuance_point, requires_delivery, requires_customer, active, position)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING `+typeColumns,
			uuid.Must(uuid.NewV7()), t.TenantID, *in.Key, strings.TrimSpace(*in.Name), point, issuance,
			point != "handover", requiresCustomer, active, position))
		if err != nil {
			return typeConflict(err)
		}
		return rowops.Record(ctx, tx, "order_type.created", "order_type", out.ID, nil, out)
	})
	return out, err
}

func (s *Service) UpdateOrderType(ctx context.Context, id uuid.UUID, in OrderTypeInput) (OrderType, error) {
	f := httpx.FieldErrors{}
	validateType(in, false, f)
	if err := f.Err(); err != nil {
		return OrderType{}, err
	}
	var out OrderType
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := scanType(tx.QueryRow(ctx, `SELECT `+typeColumns+` FROM order_types WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Order type not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return rowops.ErrVersion()
		}
		name, active, position, requiresCustomer := before.Name, before.Active, before.Position, before.RequiresCustomer
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Active != nil {
			active = *in.Active
		}
		if in.Position != nil {
			position = *in.Position
		}
		if in.RequiresCustomer != nil {
			requiresCustomer = *in.RequiresCustomer
		}
		out, err = scanType(tx.QueryRow(ctx, `UPDATE order_types SET name = $2, active = $3, position = $4,
				requires_customer = $5, version = version + 1
			WHERE id = $1 RETURNING `+typeColumns, id, name, active, position, requiresCustomer))
		if err != nil {
			return typeConflict(err)
		}
		return rowops.Record(ctx, tx, "order_type.updated", "order_type", id, before, out)
	})
	return out, err
}
