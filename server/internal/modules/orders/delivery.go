package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/access"
	"github.com/nexusos/nexusos/server/internal/modules/billing"
	"github.com/nexusos/nexusos/server/internal/modules/files"
	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

var (
	driverPhoneRe = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
	qtyFourSpec   = money.Spec{MaxScale: 4}
)

var DeliveryRunStatuses = []string{"planned", "in_progress", "completed", "cancelled"}
var DeliveryStopStatuses = []string{"pending", "out", "delivered", "failed", "returned"}

var DriverListSpec = listq.Spec{
	DefaultSort: "name",
	IDColumn:    "d.id",
	Sorts: map[string]string{
		"name":       "lower(d.name)",
		"created_at": "d.created_at",
	},
}

var DeliveryRunListSpec = listq.Spec{
	DefaultSort: "-run_date",
	IDColumn:    "r.id",
	Sorts: map[string]string{
		"run_date":   "r.run_date",
		"created_at": "r.created_at",
		"number":     "r.number",
	},
}

type Driver struct {
	ID            uuid.UUID   `json:"id"`
	MembershipID  *uuid.UUID  `json:"membership_id"`
	Name          string      `json:"name"`
	Phone         string      `json:"phone"`
	VehicleNumber string      `json:"vehicle_number"`
	Active        bool        `json:"active"`
	Branches      []BranchRef `json:"branches"`
	CreatedAt     time.Time   `json:"created_at"`
	UpdatedAt     time.Time   `json:"updated_at"`
	Version       int         `json:"version"`
}

type DriverSummary struct {
	ID            uuid.UUID  `json:"id"`
	MembershipID  *uuid.UUID `json:"membership_id"`
	Name          string     `json:"name"`
	Phone         string     `json:"phone"`
	VehicleNumber string     `json:"vehicle_number"`
}

type CreateDriverInput struct {
	MembershipID  *uuid.UUID  `json:"membership_id"`
	Name          string      `json:"name"`
	Phone         string      `json:"phone"`
	VehicleNumber string      `json:"vehicle_number"`
	BranchIDs     []uuid.UUID `json:"branch_ids"`
}

type UpdateDriverInput struct {
	Version       *int                      `json:"version"`
	MembershipID  httpx.Optional[uuid.UUID] `json:"membership_id"`
	Name          *string                   `json:"name"`
	Phone         *string                   `json:"phone"`
	VehicleNumber *string                   `json:"vehicle_number"`
	Active        *bool                     `json:"active"`
	BranchIDs     *[]uuid.UUID              `json:"branch_ids"`
}

type DriverFilter struct {
	BranchID *uuid.UUID
	Active   *bool
}

type DeliveryRunStopInput struct {
	DispatchID  uuid.UUID `json:"dispatch_id"`
	Sequence    *int      `json:"sequence"`
	CodExpected *string   `json:"cod_expected"`
	Notes       string    `json:"notes"`
}

type CreateDeliveryRunInput struct {
	BranchID uuid.UUID              `json:"branch_id"`
	DriverID uuid.UUID              `json:"driver_id"`
	RunDate  *string                `json:"run_date"`
	Notes    string                 `json:"notes"`
	Stops    []DeliveryRunStopInput `json:"stops"`
}

type AddRunStopsInput struct {
	Version *int                   `json:"version"`
	Stops   []DeliveryRunStopInput `json:"stops"`
}

type DeliveryRunFilter struct {
	BranchID *uuid.UUID
	DriverID *uuid.UUID
	Statuses []string
	From     *time.Time
	To       *time.Time
}

type DeliveryReturnInput struct {
	VariantID uuid.UUID `json:"variant_id"`
	Qty       string    `json:"qty"`
	Reason    string    `json:"reason"`
}

type StopOutInput struct {
	Version *int   `json:"version"`
	Notes   string `json:"notes"`
}

type StopDeliverInput struct {
	Version            *int                  `json:"version"`
	ProofFileID        *uuid.UUID            `json:"proof_file_id"`
	SignatureFileID    *uuid.UUID            `json:"signature_file_id"`
	CodCollected       *string               `json:"cod_collected"`
	CodPaymentModeID   *uuid.UUID            `json:"cod_payment_mode_id"`
	Notes              string                `json:"notes"`
	Returns            []DeliveryReturnInput `json:"returns"`
	AllowNegativeStock bool                  `json:"allow_negative_stock"`
}

type StopFailInput struct {
	Version            *int                  `json:"version"`
	Reason             string                `json:"reason"`
	Notes              string                `json:"notes"`
	Returns            []DeliveryReturnInput `json:"returns"`
	AllowNegativeStock bool                  `json:"allow_negative_stock"`
}

type DeliveryReturn struct {
	ID        uuid.UUID `json:"id"`
	VariantID uuid.UUID `json:"variant_id"`
	SKU       string    `json:"sku"`
	Name      string    `json:"name"`
	Qty       string    `json:"qty"`
	Reason    string    `json:"reason"`
	CreatedAt time.Time `json:"created_at"`
}

type DeliveryStop struct {
	ID              uuid.UUID        `json:"id"`
	RunID           uuid.UUID        `json:"run_id"`
	Sequence        int              `json:"sequence"`
	Status          string           `json:"status"`
	DispatchID      uuid.UUID        `json:"dispatch_id"`
	DispatchNumber  string           `json:"dispatch_number"`
	DispatchVersion int              `json:"dispatch_version"`
	SupplyStatus    string           `json:"supply_status"`
	Customer        Ref              `json:"customer"`
	ShipTo          *Address         `json:"ship_to"`
	OrderNumbers    []string         `json:"order_numbers"`
	ProofFileID     *uuid.UUID       `json:"proof_file_id"`
	SignatureFileID *uuid.UUID       `json:"signature_file_id"`
	CodExpected     string           `json:"cod_expected"`
	CodCollected    string           `json:"cod_collected"`
	CodPaymentMode  *Ref             `json:"cod_payment_mode"`
	CodPaymentID    *uuid.UUID       `json:"cod_payment_id"`
	InvoiceID       *uuid.UUID       `json:"invoice_id"`
	InvoiceNumber   *string          `json:"invoice_number"`
	InvoiceTotal    *string          `json:"invoice_total"`
	InvoiceBalance  *string          `json:"invoice_balance"`
	Notes           string           `json:"notes"`
	FailureReason   string           `json:"failure_reason"`
	OutAt           *time.Time       `json:"out_at"`
	DeliveredAt     *time.Time       `json:"delivered_at"`
	UpdatedAt       time.Time        `json:"updated_at"`
	Version         int              `json:"version"`
	Lines           []DispatchLine   `json:"lines,omitempty"`
	Returns         []DeliveryReturn `json:"returns,omitempty"`
}

type DeliveryRun struct {
	ID               uuid.UUID      `json:"id"`
	Number           string         `json:"number"`
	Branch           BranchRef      `json:"branch"`
	BusinessEntityID uuid.UUID      `json:"business_entity_id"`
	Driver           DriverSummary  `json:"driver"`
	RunDate          string         `json:"run_date"`
	Status           string         `json:"status"`
	Notes            string         `json:"notes"`
	StopCount        int            `json:"stop_count"`
	DeliveredCount   int            `json:"delivered_count"`
	FailedCount      int            `json:"failed_count"`
	CreatedBy        Ref            `json:"created_by"`
	StartedAt        *time.Time     `json:"started_at"`
	CompletedAt      *time.Time     `json:"completed_at"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	Version          int            `json:"version"`
	Stops            []DeliveryStop `json:"stops,omitempty"`
}

type SheetItemTotal struct {
	VariantID    uuid.UUID `json:"variant_id"`
	SKU          string    `json:"sku"`
	Name         string    `json:"name"`
	Unit         UnitRef   `json:"unit"`
	TotalQty     string    `json:"total_qty"`
	DeliveredQty string    `json:"delivered_qty"`
	ReturnedQty  string    `json:"returned_qty"`
	DamagedQty   string    `json:"damaged_qty"`
}

type SheetSummary struct {
	TotalStops        int              `json:"total_stops"`
	PendingStops      int              `json:"pending_stops"`
	OutStops          int              `json:"out_stops"`
	DeliveredStops    int              `json:"delivered_stops"`
	FailedStops       int              `json:"failed_stops"`
	TotalCodExpected  string           `json:"total_cod_expected"`
	TotalCodCollected string           `json:"total_cod_collected"`
	ItemTotals        []SheetItemTotal `json:"item_totals"`
}

type DailySheet struct {
	Run     DeliveryRun  `json:"run"`
	Summary SheetSummary `json:"summary"`
}

type MyDeliveryStop struct {
	RunID     uuid.UUID    `json:"run_id"`
	RunNumber string       `json:"run_number"`
	RunDate   string       `json:"run_date"`
	RunStatus string       `json:"run_status"`
	Branch    BranchRef    `json:"branch"`
	Stop      DeliveryStop `json:"stop"`
}

type MyDeliveryFilter struct {
	Statuses []string
	From     *time.Time
	To       *time.Time
}

func errDriverNotFound() error { return apperr.NotFound("Driver not found.") }
func errRunNotFound() error    { return apperr.NotFound("Delivery run not found.") }
func errStopNotFound() error   { return apperr.NotFound("Delivery stop not found.") }

// ── Drivers ───────────────────────────────────────────────────────────────────

func (s *Service) Drivers(ctx context.Context, p listq.Params, f DriverFilter) ([]Driver, listq.Meta, error) {
	a, ok := access.From(ctx)
	if !ok {
		return nil, listq.Meta{}, errBranchDenied()
	}
	var w listq.Where
	if !a.Perms.Has(permissions.DriverManage) && !a.Perms.Has(permissions.DeliveryManage) {
		return nil, listq.Meta{}, errBranchDenied()
	}
	if !a.Perms.AllBranches() {
		allowed := branchFilter(ctx)
		if len(allowed) == 0 {
			return []Driver{}, p.Meta(0), nil
		}
		w.Add("EXISTS (SELECT 1 FROM driver_branches db WHERE db.driver_id = d.id AND db.branch_id = ANY(?))", allowed)
	}
	if f.BranchID != nil {
		if !a.Perms.CanAccessBranch(f.BranchID.String()) {
			return nil, listq.Meta{}, errBranchDenied()
		}
		w.Add("EXISTS (SELECT 1 FROM driver_branches db WHERE db.driver_id = d.id AND db.branch_id = ?)", *f.BranchID)
	}
	if f.Active != nil {
		w.Add("d.active = ?", *f.Active)
	}
	if p.Q != "" {
		pat := listq.LikePattern(p.Q)
		w.Add("(d.name ILIKE ? OR d.phone ILIKE ? OR d.vehicle_number ILIKE ?)", pat, pat, pat)
	}

	var (
		out   []Driver
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		whereSQL, args := w.SQL(), w.Args()
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM drivers d `+whereSQL, args...).Scan(&total); err != nil {
			return err
		}
		orderBy := p.OrderBy()
		args = append(args, p.Limit(), p.Offset())
		query := fmt.Sprintf(`SELECT d.id, d.membership_id, d.name, d.phone, d.vehicle_number, d.active,
			d.created_at, d.updated_at, d.version
			FROM drivers d %s ORDER BY %s LIMIT $%d OFFSET $%d`,
			whereSQL, orderBy, len(args)-1, len(args))
		rows, err := tx.Query(ctx, query, args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Driver, error) {
			var dr Driver
			err := r.Scan(&dr.ID, &dr.MembershipID, &dr.Name, &dr.Phone, &dr.VehicleNumber, &dr.Active,
				&dr.CreatedAt, &dr.UpdatedAt, &dr.Version)
			return dr, err
		})
		if err != nil {
			return err
		}
		return loadDriverBranchesBatch(ctx, tx, out)
	})
	if out == nil {
		out = []Driver{}
	}
	return out, p.Meta(total), err
}

func (s *Service) CreateDriver(ctx context.Context, in CreateDriverInput) (Driver, error) {
	f := httpx.FieldErrors{}
	name := strings.TrimSpace(in.Name)
	phone := strings.TrimSpace(in.Phone)
	vehicle := strings.TrimSpace(in.VehicleNumber)
	if name == "" || len([]rune(name)) > 120 {
		f.Add("name", "Enter a driver name up to 120 characters.")
	}
	if !driverPhoneRe.MatchString(phone) {
		f.Add("phone", "Enter a valid phone number (7-15 digits, optional +).")
	}
	if len([]rune(vehicle)) > 30 {
		f.Add("vehicle_number", "Use at most 30 characters.")
	}
	branches := dedupeUUIDs(in.BranchIDs)
	if len(branches) == 0 {
		f.Add("branch_ids", "Assign at least one branch.")
	}
	if in.MembershipID != nil && *in.MembershipID == uuid.Nil {
		f.Add("membership_id", "Invalid membership.")
	}
	if err := f.Err(); err != nil {
		return Driver{}, err
	}
	for _, b := range branches {
		if !allowedIn(ctx, permissions.DriverManage, b) {
			return Driver{}, errBranchDenied()
		}
	}

	var out Driver
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := verifyActiveDriverBranches(ctx, tx, branches); err != nil {
			return err
		}
		if in.MembershipID != nil {
			if err := verifyDriverMembership(ctx, tx, *in.MembershipID); err != nil {
				return err
			}
		}
		t := rowops.Tenancy(ctx)
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO drivers (id, tenant_id, membership_id, name, phone, vehicle_number)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			id, t.TenantID, in.MembershipID, name, phone, vehicle); err != nil {
			if database.IsUniqueViolation(err, "drivers_membership_uq") {
				return apperr.Conflict("DUPLICATE_DRIVER", "This staff member already has a driver profile.")
			}
			return err
		}
		for _, bid := range branches {
			if _, err := tx.Exec(ctx, `INSERT INTO driver_branches (tenant_id, driver_id, branch_id) VALUES ($1, $2, $3)`,
				t.TenantID, id, bid); err != nil {
				return err
			}
		}
		var err error
		if out, err = loadDriver(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "driver.created", "driver", id, nil, map[string]any{
			"name": name, "phone": phone, "membership_id": in.MembershipID, "branch_ids": branches,
		})
	})
	return out, err
}

func (s *Service) UpdateDriver(ctx context.Context, id uuid.UUID, in UpdateDriverInput) (Driver, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" || len([]rune(n)) > 120 {
			f.Add("name", "Enter a driver name up to 120 characters.")
		}
	}
	if in.Phone != nil && !driverPhoneRe.MatchString(strings.TrimSpace(*in.Phone)) {
		f.Add("phone", "Enter a valid phone number (7-15 digits, optional +).")
	}
	if in.VehicleNumber != nil && len([]rune(strings.TrimSpace(*in.VehicleNumber))) > 30 {
		f.Add("vehicle_number", "Use at most 30 characters.")
	}
	var newBranches []uuid.UUID
	if in.BranchIDs != nil {
		newBranches = dedupeUUIDs(*in.BranchIDs)
		if len(newBranches) == 0 {
			f.Add("branch_ids", "Assign at least one branch.")
		}
	}
	var nextMembership *uuid.UUID
	if in.MembershipID.Set && in.MembershipID.Value != uuid.Nil {
		v := in.MembershipID.Value
		nextMembership = &v
	}
	if err := f.Err(); err != nil {
		return Driver{}, err
	}

	var out Driver
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		cur, err := loadDriver(ctx, tx, id)
		if err != nil {
			return err
		}
		hasExisting := false
		for _, b := range cur.Branches {
			if allowedIn(ctx, permissions.DriverManage, b.ID) {
				hasExisting = true
				break
			}
		}
		if !hasExisting {
			return errDriverNotFound()
		}
		if in.BranchIDs != nil {
			for _, b := range newBranches {
				if !allowedIn(ctx, permissions.DriverManage, b) {
					return errBranchDenied()
				}
			}
			if err := verifyActiveDriverBranches(ctx, tx, newBranches); err != nil {
				return err
			}
		}

		name := cur.Name
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		phone := cur.Phone
		if in.Phone != nil {
			phone = strings.TrimSpace(*in.Phone)
		}
		vehicle := cur.VehicleNumber
		if in.VehicleNumber != nil {
			vehicle = strings.TrimSpace(*in.VehicleNumber)
		}
		active := cur.Active
		if in.Active != nil {
			active = *in.Active
		}
		membershipID := cur.MembershipID
		if in.MembershipID.Set {
			membershipID = nextMembership
			if membershipID != nil {
				if err := verifyDriverMembership(ctx, tx, *membershipID); err != nil {
					return err
				}
			}
		}

		tag, err := tx.Exec(ctx, `UPDATE drivers SET membership_id = $2, name = $3, phone = $4,
				vehicle_number = $5, active = $6, version = version + 1
			WHERE id = $1 AND version = $7`,
			id, membershipID, name, phone, vehicle, active, *in.Version)
		if err != nil {
			if database.IsUniqueViolation(err, "drivers_membership_uq") {
				return apperr.Conflict("DUPLICATE_DRIVER", "This staff member already has a driver profile.")
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return rowops.ErrVersion()
		}
		if in.BranchIDs != nil {
			t := rowops.Tenancy(ctx)
			if _, err := tx.Exec(ctx, `DELETE FROM driver_branches WHERE driver_id = $1`, id); err != nil {
				return err
			}
			for _, bid := range newBranches {
				if _, err := tx.Exec(ctx, `INSERT INTO driver_branches (tenant_id, driver_id, branch_id) VALUES ($1, $2, $3)`,
					t.TenantID, id, bid); err != nil {
					return err
				}
			}
		}
		if out, err = loadDriver(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "driver.updated", "driver", id,
			map[string]any{"name": cur.Name, "phone": cur.Phone, "active": cur.Active, "membership_id": cur.MembershipID},
			map[string]any{"name": out.Name, "phone": out.Phone, "active": out.Active, "membership_id": out.MembershipID})
	})
	return out, err
}

func verifyActiveDriverBranches(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	rows, err := tx.Query(ctx, `SELECT id, status FROM branches WHERE id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	found := make(map[uuid.UUID]string, len(ids))
	for rows.Next() {
		var id uuid.UUID
		var st string
		if err := rows.Scan(&id, &st); err != nil {
			rows.Close()
			return err
		}
		found[id] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		st, ok := found[id]
		if !ok {
			return rowops.FieldErr("branch_ids", "Branch does not exist in this tenant.")
		}
		if st != "active" {
			return rowops.FieldErr("branch_ids", "Every assigned branch must be active.")
		}
	}
	return nil
}

func verifyDriverMembership(ctx context.Context, tx pgx.Tx, membershipID uuid.UUID) error {
	var st string
	err := tx.QueryRow(ctx, `SELECT status FROM memberships WHERE id = $1`, membershipID).Scan(&st)
	if errors.Is(err, pgx.ErrNoRows) {
		return rowops.FieldErr("membership_id", "Staff membership not found.")
	}
	if err != nil {
		return err
	}
	if st != "active" {
		return rowops.FieldErr("membership_id", "Staff membership is not active.")
	}
	return nil
}

func loadDriver(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Driver, error) {
	var dr Driver
	err := tx.QueryRow(ctx, `SELECT d.id, d.membership_id, d.name, d.phone, d.vehicle_number, d.active,
		d.created_at, d.updated_at, d.version FROM drivers d WHERE d.id = $1`, id).
		Scan(&dr.ID, &dr.MembershipID, &dr.Name, &dr.Phone, &dr.VehicleNumber, &dr.Active,
			&dr.CreatedAt, &dr.UpdatedAt, &dr.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return dr, errDriverNotFound()
	}
	if err != nil {
		return dr, err
	}
	one := []Driver{dr}
	if err := loadDriverBranchesBatch(ctx, tx, one); err != nil {
		return dr, err
	}
	return one[0], nil
}

func loadDriverBranchesBatch(ctx context.Context, tx pgx.Tx, list []Driver) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(list))
	byID := make(map[uuid.UUID]int, len(list))
	for i := range list {
		list[i].Branches = []BranchRef{}
		ids[i] = list[i].ID
		byID[list[i].ID] = i
	}
	rows, err := tx.Query(ctx, `SELECT db.driver_id, b.id, b.name, b.code
		FROM driver_branches db JOIN branches b ON b.id = db.branch_id
		WHERE db.driver_id = ANY($1) ORDER BY lower(b.name)`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var did uuid.UUID
		var b BranchRef
		if err := rows.Scan(&did, &b.ID, &b.Name, &b.Code); err != nil {
			return err
		}
		if idx, ok := byID[did]; ok {
			list[idx].Branches = append(list[idx].Branches, b)
		}
	}
	return rows.Err()
}

// ── Delivery Runs & Stops ─────────────────────────────────────────────────────

func (s *Service) DeliveryRuns(ctx context.Context, p listq.Params, f DeliveryRunFilter) ([]DeliveryRun, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		if len(ids) == 0 {
			return []DeliveryRun{}, p.Meta(0), nil
		}
		w.Add("r.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		if !allowedIn(ctx, permissions.DeliveryManage, *f.BranchID) {
			return nil, listq.Meta{}, errBranchDenied()
		}
		w.Add("r.branch_id = ?", *f.BranchID)
	}
	if f.DriverID != nil {
		w.Add("r.driver_id = ?", *f.DriverID)
	}
	if len(f.Statuses) > 0 {
		w.Add("r.status = ANY(?)", f.Statuses)
	}
	if f.From != nil {
		w.Add("r.run_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("r.run_date <= ?", *f.To)
	}
	if p.Q != "" {
		pat := listq.LikePattern(p.Q)
		w.Add("(r.number ILIKE ? OR dr.name ILIKE ? OR dr.vehicle_number ILIKE ?)", pat, pat, pat)
	}

	var (
		out   []DeliveryRun
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		whereSQL, args := w.SQL(), w.Args()
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM delivery_runs r JOIN drivers dr ON dr.id = r.driver_id `+whereSQL, args...).Scan(&total); err != nil {
			return err
		}
		orderBy := p.OrderBy()
		args = append(args, p.Limit(), p.Offset())
		rows, err := tx.Query(ctx, fmt.Sprintf(runSelect+` %s ORDER BY %s LIMIT $%d OFFSET $%d`, whereSQL, orderBy, len(args)-1, len(args)), args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (DeliveryRun, error) {
			return scanRun(r)
		})
		return err
	})
	if out == nil {
		out = []DeliveryRun{}
	}
	return out, p.Meta(total), err
}

func (s *Service) DeliveryRun(ctx context.Context, id uuid.UUID) (DeliveryRun, error) {
	var out DeliveryRun
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		r, err := loadRun(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.DeliveryManage, r.Branch.ID) {
			return errRunNotFound()
		}
		out = r
		return nil
	})
	return out, err
}

func (s *Service) CreateDeliveryRun(ctx context.Context, in CreateDeliveryRunInput) (DeliveryRun, error) {
	f := httpx.FieldErrors{}
	if in.BranchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	if in.DriverID == uuid.Nil {
		f.Add("driver_id", "Choose a driver.")
	}
	if len([]rune(strings.TrimSpace(in.Notes))) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	var parsedDate *time.Time
	if in.RunDate != nil && strings.TrimSpace(*in.RunDate) != "" {
		d, err := time.Parse(dateLayout, strings.TrimSpace(*in.RunDate))
		if err != nil {
			f.Add("run_date", "Use YYYY-MM-DD.")
		} else {
			parsedDate = &d
		}
	}
	if len(in.Stops) > 200 {
		f.Add("stops", "A run can hold at most 200 stops in one request.")
	}
	cleanStops := validateStopInputs(in.Stops, f)
	if err := f.Err(); err != nil {
		return DeliveryRun{}, err
	}
	if !allowedIn(ctx, permissions.DeliveryManage, in.BranchID) {
		return DeliveryRun{}, errBranchDenied()
	}

	var out DeliveryRun
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		entityID, today, err := branchEntityToday(ctx, tx, in.BranchID)
		if err != nil {
			return err
		}
		runDate := today
		if parsedDate != nil {
			runDate = *parsedDate
		}
		if err := verifyDriverForRun(ctx, tx, in.DriverID, in.BranchID); err != nil {
			return err
		}
		t := rowops.Tenancy(ctx)
		number, err := numbering.Next(ctx, tx, t.TenantID, entityID, numbering.DeliveryRun, runDate)
		if err != nil {
			return err
		}
		runID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO delivery_runs (id, tenant_id, number, business_entity_id,
				branch_id, driver_id, run_date, notes, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			runID, t.TenantID, number, entityID, in.BranchID, in.DriverID, runDate, strings.TrimSpace(in.Notes), t.UserID); err != nil {
			return err
		}
		if len(cleanStops) > 0 {
			if err := attachStopsTx(ctx, tx, runID, in.BranchID, 0, cleanStops); err != nil {
				return err
			}
		}
		if out, err = loadRun(ctx, tx, runID, true); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "delivery_run.created", "delivery_run", runID, nil, map[string]any{
			"number": number, "branch_id": in.BranchID, "driver_id": in.DriverID, "stop_count": len(cleanStops),
		})
	})
	return out, err
}

func (s *Service) AddRunStops(ctx context.Context, runID uuid.UUID, in AddRunStopsInput) (DeliveryRun, error) {
	f := httpx.FieldErrors{}
	if len(in.Stops) == 0 {
		f.Add("stops", "Add at least one dispatch stop.")
	} else if len(in.Stops) > 200 {
		f.Add("stops", "Add at most 200 stops in one request.")
	}
	cleanStops := validateStopInputs(in.Stops, f)
	if err := f.Err(); err != nil {
		return DeliveryRun{}, err
	}

	var out DeliveryRun
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM delivery_runs WHERE id = $1 FOR UPDATE`, runID); err != nil {
			return err
		}
		run, err := loadRun(ctx, tx, runID, false)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.DeliveryManage, run.Branch.ID) {
			return errRunNotFound()
		}
		if in.Version != nil && run.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if run.Status == "completed" || run.Status == "cancelled" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This delivery run is %s, so stops can't be added.", run.Status))
		}
		var maxSeq int
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(sequence), 0) FROM delivery_stops WHERE run_id = $1`, runID).Scan(&maxSeq); err != nil {
			return err
		}
		if err := attachStopsTx(ctx, tx, runID, run.Branch.ID, maxSeq, cleanStops); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE delivery_runs SET version = version + 1 WHERE id = $1`, runID); err != nil {
			return err
		}
		if out, err = loadRun(ctx, tx, runID, true); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "delivery_run.stops_added", "delivery_run", runID, nil, map[string]any{
			"added": len(cleanStops),
		})
	})
	return out, err
}

func (s *Service) DailySheet(ctx context.Context, runID uuid.UUID) (DailySheet, error) {
	var out DailySheet
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		run, err := loadRun(ctx, tx, runID, true)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.DeliveryManage, run.Branch.ID) {
			return errRunNotFound()
		}
		out.Run = run
		out.Summary = buildSheetSummary(run)
		return nil
	})
	return out, err
}

// MyDeliveries lists ONLY the stops belonging to runs assigned to the authenticated
// caller's membership_id (strictly scoped by driver ownership, doc 12 §6E).
func (s *Service) MyDeliveries(ctx context.Context, p listq.Params, f MyDeliveryFilter) ([]MyDeliveryStop, listq.Meta, error) {
	a, ok := access.From(ctx)
	if !ok || a.MembershipID == uuid.Nil {
		return nil, listq.Meta{}, errForbidden("Membership not found.")
	}
	var w listq.Where
	w.Add("dr.membership_id = ?", a.MembershipID)
	if ids := branchFilter(ctx); ids != nil {
		if len(ids) == 0 {
			return []MyDeliveryStop{}, p.Meta(0), nil
		}
		w.Add("r.branch_id = ANY(?)", ids)
	}
	if len(f.Statuses) > 0 {
		w.Add("s.status = ANY(?)", f.Statuses)
	}
	if f.From != nil {
		w.Add("r.run_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("r.run_date <= ?", *f.To)
	}
	if q := strings.TrimSpace(p.Q); q != "" {
		pat := listq.LikePattern(q)
		w.Add("(d.number ILIKE ? OR c.name ILIKE ? OR r.number ILIKE ?)", pat, pat, pat)
	}

	var (
		out   []MyDeliveryStop
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		whereSQL, args := w.SQL(), w.Args()
		fromJoin := ` FROM delivery_stops s
			JOIN delivery_runs r ON r.id = s.run_id
			JOIN drivers dr ON dr.id = r.driver_id
			JOIN branches b ON b.id = r.branch_id
			JOIN dispatches d ON d.id = s.dispatch_id
			JOIN customers c ON c.id = d.customer_id `
		if err := tx.QueryRow(ctx, `SELECT count(*)`+fromJoin+whereSQL, args...).Scan(&total); err != nil {
			return err
		}
		args = append(args, p.Limit(), p.Offset())
		rows, err := tx.Query(ctx, `SELECT r.id, r.number, r.run_date, r.status, b.id, b.name, b.code, s.id`+
			fromJoin+whereSQL+fmt.Sprintf(` ORDER BY r.run_date DESC, r.number, s.sequence LIMIT $%d OFFSET $%d`, len(args)-1, len(args)), args...)
		if err != nil {
			return err
		}
		type rowInfo struct {
			runID     uuid.UUID
			runNumber string
			runDate   time.Time
			runStatus string
			branch    BranchRef
			stopID    uuid.UUID
		}
		infos, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (rowInfo, error) {
			var x rowInfo
			err := r.Scan(&x.runID, &x.runNumber, &x.runDate, &x.runStatus, &x.branch.ID, &x.branch.Name, &x.branch.Code, &x.stopID)
			return x, err
		})
		if err != nil {
			return err
		}
		stopIDs := make([]uuid.UUID, len(infos))
		for i, x := range infos {
			stopIDs[i] = x.stopID
		}
		stopsMap, err := loadStopsByIDs(ctx, tx, stopIDs)
		if err != nil {
			return err
		}
		out = make([]MyDeliveryStop, 0, len(infos))
		for _, x := range infos {
			st, ok := stopsMap[x.stopID]
			if !ok {
				continue
			}
			out = append(out, MyDeliveryStop{
				RunID:     x.runID,
				RunNumber: x.runNumber,
				RunDate:   x.runDate.Format(dateLayout),
				RunStatus: x.runStatus,
				Branch:    x.branch,
				Stop:      st,
			})
		}
		return nil
	})
	if out == nil {
		out = []MyDeliveryStop{}
	}
	return out, p.Meta(total), err
}

// ── Stop Execution: out, delivered, failed ────────────────────────────────────

func (s *Service) StartStop(ctx context.Context, stopID uuid.UUID, in StopOutInput) (DeliveryStop, error) {
	if in.Version == nil {
		return DeliveryStop{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	if len([]rune(strings.TrimSpace(in.Notes))) > 500 {
		return DeliveryStop{}, rowops.FieldErr("notes", "Use at most 500 characters.")
	}

	var out DeliveryStop
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		st, run, err := lockAndAuthorizeStop(ctx, tx, stopID)
		if err != nil {
			return err
		}
		if st.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if st.Status != "pending" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This stop is %s, so it can't be marked out for delivery.", st.Status))
		}
		if run.Status == "cancelled" || run.Status == "completed" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Delivery run %s is %s.", run.Number, run.Status))
		}
		notes := st.Notes
		if n := strings.TrimSpace(in.Notes); n != "" {
			notes = n
		}
		if _, err := tx.Exec(ctx, `UPDATE delivery_stops SET status = 'out', out_at = COALESCE(out_at, now()),
				notes = $2, version = version + 1 WHERE id = $1`, stopID, notes); err != nil {
			return err
		}
		if err := syncRunStatusTx(ctx, tx, run.ID); err != nil {
			return err
		}
		if out, err = loadSingleStop(ctx, tx, stopID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "delivery_stop.out", "delivery_stop", stopID,
			map[string]any{"status": "pending"}, map[string]any{"status": "out", "run_id": run.ID})
	})
	return out, err
}

func (s *Service) DeliverStop(ctx context.Context, stopID uuid.UUID, in StopDeliverInput) (DeliveryStop, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	if len([]rune(strings.TrimSpace(in.Notes))) > 500 {
		f.Add("notes", "Use at most 500 characters.")
	}
	var codCollected decimal.Decimal
	if in.CodCollected != nil && strings.TrimSpace(*in.CodCollected) != "" {
		q, err := money.Parse(*in.CodCollected, cashSpec)
		if err != nil {
			f.Add("cod_collected", err.Error())
		} else if q.IsNegative() {
			f.Add("cod_collected", "COD collected cannot be negative.")
		} else {
			codCollected = q
		}
	}
	if codCollected.IsPositive() && (in.CodPaymentModeID == nil || *in.CodPaymentModeID == uuid.Nil) {
		f.Add("cod_payment_mode_id", "Choose a payment mode for COD collected.")
	}
	cleanReturns := parseDeliveryReturns(in.Returns, f)
	if err := f.Err(); err != nil {
		return DeliveryStop{}, err
	}

	var out DeliveryStop
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		st, run, err := lockAndAuthorizeStop(ctx, tx, stopID)
		if err != nil {
			return err
		}
		if st.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if st.Status != "pending" && st.Status != "out" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This stop is %s, so it can't be marked delivered.", st.Status))
		}
		if run.Status == "cancelled" || run.Status == "completed" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Delivery run %s is %s.", run.Number, run.Status))
		}
		if in.ProofFileID != nil {
			if _, err := files.ReadyFile(ctx, tx, *in.ProofFileID, files.KindDeliveryProof, "proof_file_id"); err != nil {
				return err
			}
		}
		if in.SignatureFileID != nil {
			if _, err := files.ReadyFile(ctx, tx, *in.SignatureFileID, files.KindDeliverySignature, "signature_file_id"); err != nil {
				return err
			}
		}

		d, typesMap, err := loadDispatchWithOrderTypes(ctx, tx, st.DispatchID)
		if err != nil {
			return err
		}
		if d.SupplyStatus != "in_transit" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Dispatch %s is %s.", d.Number, d.SupplyStatus))
		}

		retMap, err := recordStopReturns(ctx, tx, stopID, d, cleanReturns)
		if err != nil {
			return err
		}
		priorDamaged, err := priorFailedDamagedByVariant(ctx, tx, d.ID)
		if err != nil {
			return err
		}
		if err := applyDeliveryStockTx(ctx, tx, d, typesMap, retMap, priorDamaged, false, in.AllowNegativeStock); err != nil {
			return err
		}
		// Credit what the customer didn't keep before COD is allocated, so
		// the cash settles the reduced invoice.
		creditNotes, err := s.creditDeliveryReturnsTx(ctx, tx, d, retMap, priorDamaged,
			fmt.Sprintf("Not accepted on delivery of %s (run %s)", d.Number, run.Number))
		if err != nil {
			return err
		}
		creditNoteIDs := make([]uuid.UUID, len(creditNotes))
		for i, cn := range creditNotes {
			creditNoteIDs[i] = cn.ID
		}

		var codPaymentID *uuid.UUID
		if codCollected.IsPositive() {
			pIn := billing.ReceiptInput{
				CustomerID:    d.Customer.ID,
				BranchID:      d.Branch.ID,
				PaymentModeID: *in.CodPaymentModeID,
				Amount:        money.Format(codCollected),
				Reference:     d.Number,
				Notes:         "COD collected on delivery run " + run.Number,
			}
			if d.InvoiceID != nil {
				pIn.Allocations = []billing.AllocationInput{{
					InvoiceID: *d.InvoiceID,
					Amount:    pIn.Amount,
				}}
			}
			pay, err := s.billing.RecordDeliveryCODTx(ctx, tx, pIn)
			if err != nil {
				return err
			}
			codPaymentID = &pay.ID
		}

		notes := st.Notes
		if n := strings.TrimSpace(in.Notes); n != "" {
			notes = n
		}
		if _, err := tx.Exec(ctx, `UPDATE delivery_stops SET status = 'delivered',
				proof_file_id = COALESCE($2, proof_file_id),
				signature_file_id = COALESCE($3, signature_file_id),
				cod_collected = $4, cod_payment_mode_id = $5, cod_payment_id = $6,
				notes = $7, out_at = COALESCE(out_at, now()), delivered_at = now(), version = version + 1
			WHERE id = $1`,
			stopID, in.ProofFileID, in.SignatureFileID, codCollected, in.CodPaymentModeID, codPaymentID, notes); err != nil {
			return err
		}

		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE dispatches SET supply_status = 'supplied', delivered_by = $2,
				delivered_at = now(), version = version + 1 WHERE id = $1`, d.ID, t.UserID); err != nil {
			return err
		}

		note := fmt.Sprintf("Delivered %s on run %s.", d.Number, run.Number)
		if err := syncDispatchOrders(ctx, tx, d, note); err != nil {
			return err
		}
		if err := syncRunStatusTx(ctx, tx, run.ID); err != nil {
			return err
		}
		if out, err = loadSingleStop(ctx, tx, stopID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "delivery_stop.delivered", "delivery_stop", stopID,
			map[string]any{"status": st.Status},
			map[string]any{
				"status": "delivered", "dispatch_id": d.ID, "cod_collected": out.CodCollected,
				"cod_payment_id": codPaymentID, "proof_file_id": out.ProofFileID, "returns": len(cleanReturns),
				"credit_note_ids": creditNoteIDs,
			})
	})
	return out, err
}

func (s *Service) FailStop(ctx context.Context, stopID uuid.UUID, in StopFailInput) (DeliveryStop, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		f.Add("reason", "Enter a failure reason up to 500 characters.")
	}
	if len([]rune(strings.TrimSpace(in.Notes))) > 500 {
		f.Add("notes", "Use at most 500 characters.")
	}
	cleanReturns := parseDeliveryReturns(in.Returns, f)
	if err := f.Err(); err != nil {
		return DeliveryStop{}, err
	}

	var out DeliveryStop
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		st, run, err := lockAndAuthorizeStop(ctx, tx, stopID)
		if err != nil {
			return err
		}
		if st.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if st.Status != "pending" && st.Status != "out" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This stop is %s, so it can't be marked failed.", st.Status))
		}
		if run.Status == "cancelled" || run.Status == "completed" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Delivery run %s is %s.", run.Number, run.Status))
		}

		d, typesMap, err := loadDispatchWithOrderTypes(ctx, tx, st.DispatchID)
		if err != nil {
			return err
		}
		// Only a dispatch still on the road can fail; a dispatch already
		// delivered (e.g. via POST /dispatches/{id}/deliver) must not be undone.
		if d.SupplyStatus != "in_transit" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Dispatch %s is %s.", d.Number, d.SupplyStatus))
		}
		priorDamaged, err := priorFailedDamagedByVariant(ctx, tx, d.ID)
		if err != nil {
			return err
		}

		// For COD (deducted at dispatch) without explicit returns, a failed
		// delivery brings all remaining dispatch quantities back to the shelf.
		if len(cleanReturns) == 0 && dispatchNeedsCODReturn(d, typesMap) {
			cleanReturns = defaultFailedCODReturns(d, priorDamaged)
		}

		retMap, err := recordStopReturns(ctx, tx, stopID, d, cleanReturns)
		if err != nil {
			return err
		}
		if err := applyDeliveryStockTx(ctx, tx, d, typesMap, retMap, priorDamaged, true, in.AllowNegativeStock); err != nil {
			return err
		}

		notes := st.Notes
		if n := strings.TrimSpace(in.Notes); n != "" {
			notes = n
		}
		if _, err := tx.Exec(ctx, `UPDATE delivery_stops SET status = 'failed', failure_reason = $2,
				notes = $3, version = version + 1 WHERE id = $1`, stopID, reason, notes); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE dispatches SET supply_status = 'delivery_failed', version = version + 1 WHERE id = $1`, d.ID); err != nil {
			return err
		}
		if err := syncDispatchOrders(ctx, tx, d, reason); err != nil {
			return err
		}
		if err := syncRunStatusTx(ctx, tx, run.ID); err != nil {
			return err
		}
		if out, err = loadSingleStop(ctx, tx, stopID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "delivery_stop.failed", "delivery_stop", stopID,
			map[string]any{"status": st.Status},
			map[string]any{"status": "failed", "dispatch_id": d.ID, "reason": reason, "returns": len(cleanReturns)})
	})
	return out, err
}

// ── Internal helpers ──────────────────────────────────────────────────────────

type cleanStopInput struct {
	dispatchID  uuid.UUID
	sequence    *int
	codExpected *decimal.Decimal
	notes       string
}

func validateStopInputs(in []DeliveryRunStopInput, f httpx.FieldErrors) []cleanStopInput {
	out := make([]cleanStopInput, len(in))
	seenDisp := make(map[uuid.UUID]bool, len(in))
	seenSeq := make(map[int]bool, len(in))
	for i, s := range in {
		p := fmt.Sprintf("stops.%d.", i)
		if s.DispatchID == uuid.Nil {
			f.Add(p+"dispatch_id", "Choose a dispatch.")
		} else if seenDisp[s.DispatchID] {
			f.Add(p+"dispatch_id", "Duplicate dispatch in this request.")
		} else {
			seenDisp[s.DispatchID] = true
		}
		if s.Sequence != nil {
			if *s.Sequence < 1 {
				f.Add(p+"sequence", "Sequence must be 1 or more.")
			} else if seenSeq[*s.Sequence] {
				f.Add(p+"sequence", "Duplicate stop sequence.")
			} else {
				seenSeq[*s.Sequence] = true
			}
		}
		var cod *decimal.Decimal
		if s.CodExpected != nil && strings.TrimSpace(*s.CodExpected) != "" {
			q, err := money.Parse(*s.CodExpected, cashSpec)
			if err != nil {
				f.Add(p+"cod_expected", err.Error())
			} else if q.IsNegative() {
				f.Add(p+"cod_expected", "COD expected cannot be negative.")
			} else {
				cod = &q
			}
		}
		if len([]rune(strings.TrimSpace(s.Notes))) > 500 {
			f.Add(p+"notes", "Use at most 500 characters.")
		}
		out[i] = cleanStopInput{
			dispatchID:  s.DispatchID,
			sequence:    s.Sequence,
			codExpected: cod,
			notes:       strings.TrimSpace(s.Notes),
		}
	}
	return out
}

type cleanReturn struct {
	variantID uuid.UUID
	qty       decimal.Decimal
	reason    string
}

func parseDeliveryReturns(in []DeliveryReturnInput, f httpx.FieldErrors) []cleanReturn {
	out := make([]cleanReturn, 0, len(in))
	for i, r := range in {
		p := fmt.Sprintf("returns.%d.", i)
		if r.VariantID == uuid.Nil {
			f.Add(p+"variant_id", "Choose a variant.")
		}
		q, err := money.Parse(r.Qty, qtyFourSpec)
		if err != nil {
			f.Add(p+"qty", err.Error())
		} else if !q.IsPositive() {
			f.Add(p+"qty", "Quantity must be above zero.")
		}
		if r.Reason != "returned" && r.Reason != "damaged" {
			f.Add(p+"reason", "Choose returned or damaged.")
		}
		out = append(out, cleanReturn{variantID: r.VariantID, qty: q, reason: r.Reason})
	}
	return out
}

func verifyDriverForRun(ctx context.Context, tx pgx.Tx, driverID, branchID uuid.UUID) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT active FROM drivers WHERE id = $1`, driverID).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return rowops.FieldErr("driver_id", "Driver not found.")
	}
	if err != nil {
		return err
	}
	if !active {
		return rowops.FieldErr("driver_id", "Choose an active driver.")
	}
	var assigned bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM driver_branches WHERE driver_id = $1 AND branch_id = $2)`,
		driverID, branchID).Scan(&assigned); err != nil {
		return err
	}
	if !assigned {
		return rowops.FieldErr("driver_id", "This driver isn't assigned to the selected branch.")
	}
	return nil
}

func attachStopsTx(ctx context.Context, tx pgx.Tx, runID, branchID uuid.UUID, startSeq int, stops []cleanStopInput) error {
	t := rowops.Tenancy(ctx)
	nextSeq := startSeq + 1
	for _, cs := range stops {
		d, typesMap, err := loadDispatchWithOrderTypes(ctx, tx, cs.dispatchID)
		if err != nil {
			return err
		}
		if d.Branch.ID != branchID {
			return rowops.FieldErr("stops", fmt.Sprintf("Dispatch %s belongs to another branch.", d.Number))
		}
		if d.SupplyStatus != "in_transit" && d.SupplyStatus != "delivery_failed" {
			return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("Dispatch %s is %s and can't be scheduled on a delivery run.", d.Number, d.SupplyStatus))
		}
		seq := nextSeq
		if cs.sequence != nil {
			seq = *cs.sequence
			if seq >= nextSeq {
				nextSeq = seq + 1
			}
		} else {
			nextSeq++
		}

		// If re-scheduling a failed dispatch, return it to in_transit and
		// re-deduct any good COD units that were returned to shelf when the
		// previous attempt failed.
		if d.SupplyStatus == "delivery_failed" {
			if err := reactivateFailedDispatchTx(ctx, tx, d, typesMap); err != nil {
				return err
			}
		}

		codExpected := decimal.Zero
		if cs.codExpected != nil {
			codExpected = *cs.codExpected
		} else {
			var err error
			codExpected, err = defaultStopCodExpected(ctx, tx, d, typesMap)
			if err != nil {
				return err
			}
		}

		stopID := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO delivery_stops (id, tenant_id, run_id, dispatch_id, sequence, cod_expected, notes)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			stopID, t.TenantID, runID, d.ID, seq, codExpected, cs.notes); err != nil {
			if database.IsUniqueViolation(err, "delivery_stops_active_dispatch_uq") {
				return apperr.Conflict("DISPATCH_ALREADY_ASSIGNED", fmt.Sprintf("Dispatch %s is already assigned to another delivery run.", d.Number))
			}
			if database.IsUniqueViolation(err, "delivery_stops_seq_uq") {
				return rowops.FieldErr("stops", fmt.Sprintf("Stop sequence %d is already used on this run.", seq))
			}
			return err
		}
	}
	return nil
}

func defaultStopCodExpected(ctx context.Context, tx pgx.Tx, d Dispatch, typesMap map[uuid.UUID]OrderType) (decimal.Decimal, error) {
	if d.InvoiceID == nil {
		return decimal.Zero, nil
	}
	isCOD := false
	for _, ot := range typesMap {
		if ot.Key == "cod" {
			isCOD = true
			break
		}
	}
	if !isCOD {
		return decimal.Zero, nil
	}
	var balText string
	err := tx.QueryRow(ctx, `SELECT GREATEST(grand_total - amount_paid - amount_credited, 0)::text FROM invoices WHERE id = $1`, *d.InvoiceID).Scan(&balText)
	if err != nil {
		return decimal.Zero, err
	}
	return decimal.RequireFromString(balText), nil
}

func reactivateFailedDispatchTx(ctx context.Context, tx pgx.Tx, d Dispatch, typesMap map[uuid.UUID]OrderType) error {
	if dispatchNeedsCODReturn(d, typesMap) {
		var lastFailedStop uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM delivery_stops WHERE dispatch_id = $1 AND status = 'failed'
			ORDER BY updated_at DESC, id DESC LIMIT 1`, d.ID).Scan(&lastFailedStop)
		if err == nil {
			rows, err := tx.Query(ctx, `SELECT variant_id, SUM(qty)::text FROM delivery_returns
				WHERE stop_id = $1 AND reason = 'returned' GROUP BY variant_id`, lastFailedStop)
			if err != nil {
				return err
			}
			var moves []inventory.Movement
			for rows.Next() {
				var vid uuid.UUID
				var qTxt string
				if err := rows.Scan(&vid, &qTxt); err != nil {
					rows.Close()
					return err
				}
				q := decimal.RequireFromString(qTxt)
				if q.IsPositive() {
					moves = append(moves, inventory.Movement{
						BranchID: d.Branch.ID, VariantID: vid, Qty: q.Neg(), Type: inventory.MoveDispatch,
					})
				}
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
			if len(moves) > 0 {
				if err := inventory.Post(ctx, tx, inventory.Source{Type: "dispatch", ID: d.ID}, moves, inventory.PostOptions{}); err != nil {
					return err
				}
			}
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE dispatches SET supply_status = 'in_transit', version = version + 1 WHERE id = $1`, d.ID); err != nil {
		return err
	}
	return syncDispatchOrders(ctx, tx, d, fmt.Sprintf("Re-scheduled dispatch %s for delivery.", d.Number))
}

func loadDispatchWithOrderTypes(ctx context.Context, tx pgx.Tx, dispatchID uuid.UUID) (Dispatch, map[uuid.UUID]OrderType, error) {
	d, err := loadDispatch(ctx, tx, dispatchID, true)
	if err != nil {
		return Dispatch{}, nil, err
	}
	orderIDs := []uuid.UUID{}
	for _, dl := range d.Lines {
		if !slices.Contains(orderIDs, dl.OrderID) {
			orderIDs = append(orderIDs, dl.OrderID)
		}
	}
	slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	typesMap := make(map[uuid.UUID]OrderType, len(orderIDs))
	for _, oid := range orderIDs {
		o, err := loadOrder(ctx, tx, oid, true)
		if err != nil {
			return Dispatch{}, nil, err
		}
		ot, err := loadType(ctx, tx, o.Type.ID)
		if err != nil {
			return Dispatch{}, nil, err
		}
		typesMap[oid] = ot
	}
	return d, typesMap, nil
}

func lockAndAuthorizeStop(ctx context.Context, tx pgx.Tx, stopID uuid.UUID) (DeliveryStop, DeliveryRun, error) {
	var runID uuid.UUID
	err := tx.QueryRow(ctx, `SELECT run_id FROM delivery_stops WHERE id = $1 FOR UPDATE`, stopID).Scan(&runID)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliveryStop{}, DeliveryRun{}, errStopNotFound()
	}
	if err != nil {
		return DeliveryStop{}, DeliveryRun{}, err
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM delivery_runs WHERE id = $1 FOR UPDATE`, runID); err != nil {
		return DeliveryStop{}, DeliveryRun{}, err
	}
	run, err := loadRun(ctx, tx, runID, false)
	if err != nil {
		return DeliveryStop{}, DeliveryRun{}, err
	}
	a, _ := access.From(ctx)
	canManage := allowedIn(ctx, permissions.DeliveryManage, run.Branch.ID)
	if !canManage {
		if !allowedIn(ctx, permissions.DeliveryExecute, run.Branch.ID) {
			return DeliveryStop{}, DeliveryRun{}, errStopNotFound()
		}
		if run.Driver.MembershipID == nil || *run.Driver.MembershipID != a.MembershipID {
			return DeliveryStop{}, DeliveryRun{}, errForbidden("You can only update delivery stops assigned to you.")
		}
	}
	st, err := loadSingleStop(ctx, tx, stopID)
	if err != nil {
		return DeliveryStop{}, DeliveryRun{}, err
	}
	return st, run, nil
}

type variantRetQty struct {
	returned decimal.Decimal
	damaged  decimal.Decimal
}

func recordStopReturns(ctx context.Context, tx pgx.Tx, stopID uuid.UUID, d Dispatch, clean []cleanReturn) (map[uuid.UUID]variantRetQty, error) {
	dispatchedByVariant := make(map[uuid.UUID]decimal.Decimal)
	for _, dl := range d.Lines {
		dispatchedByVariant[dl.VariantID] = dispatchedByVariant[dl.VariantID].Add(decimal.RequireFromString(dl.Qty))
	}
	out := make(map[uuid.UUID]variantRetQty)
	t := rowops.Tenancy(ctx)
	for _, r := range clean {
		maxQty, ok := dispatchedByVariant[r.variantID]
		if !ok {
			return nil, rowops.FieldErr("returns", "Returned variant is not part of this dispatch.")
		}
		cur := out[r.variantID]
		if r.reason == "returned" {
			cur.returned = cur.returned.Add(r.qty)
		} else {
			cur.damaged = cur.damaged.Add(r.qty)
		}
		if cur.returned.Add(cur.damaged).GreaterThan(maxQty) {
			return nil, rowops.FieldErr("returns", "Returned and damaged quantities cannot exceed dispatched quantity.")
		}
		out[r.variantID] = cur
		if _, err := tx.Exec(ctx, `INSERT INTO delivery_returns (id, tenant_id, stop_id, variant_id, qty, reason)
			VALUES ($1, $2, $3, $4, $5, $6)`,
			uuid.Must(uuid.NewV7()), t.TenantID, stopID, r.variantID, r.qty, r.reason); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func priorFailedDamagedByVariant(ctx context.Context, tx pgx.Tx, dispatchID uuid.UUID) (map[uuid.UUID]decimal.Decimal, error) {
	rows, err := tx.Query(ctx, `SELECT dr.variant_id, COALESCE(SUM(dr.qty), 0)::text
		FROM delivery_returns dr
		JOIN delivery_stops s ON s.id = dr.stop_id
		WHERE s.dispatch_id = $1 AND s.status = 'failed' AND dr.reason = 'damaged'
		GROUP BY dr.variant_id`, dispatchID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[uuid.UUID]decimal.Decimal{}
	for rows.Next() {
		var vid uuid.UUID
		var q string
		if err := rows.Scan(&vid, &q); err != nil {
			return nil, err
		}
		out[vid] = decimal.RequireFromString(q)
	}
	return out, rows.Err()
}

func dispatchNeedsCODReturn(d Dispatch, typesMap map[uuid.UUID]OrderType) bool {
	for _, ot := range typesMap {
		if ot.StockDeductionPoint == "dispatch" {
			return true
		}
	}
	return false
}

func defaultFailedCODReturns(d Dispatch, priorDamaged map[uuid.UUID]decimal.Decimal) []cleanReturn {
	byVariant := map[uuid.UUID]decimal.Decimal{}
	order := []uuid.UUID{}
	for _, dl := range d.Lines {
		if _, seen := byVariant[dl.VariantID]; !seen {
			order = append(order, dl.VariantID)
		}
		byVariant[dl.VariantID] = byVariant[dl.VariantID].Add(decimal.RequireFromString(dl.Qty))
	}
	out := make([]cleanReturn, 0, len(order))
	for _, vid := range order {
		rem := byVariant[vid].Sub(priorDamaged[vid])
		if rem.IsPositive() {
			out = append(out, cleanReturn{variantID: vid, qty: rem, reason: "returned"})
		}
	}
	return out
}

func applyDeliveryStockTx(ctx context.Context, tx pgx.Tx, d Dispatch, typesMap map[uuid.UUID]OrderType,
	retMap map[uuid.UUID]variantRetQty, priorDamaged map[uuid.UUID]decimal.Decimal, failed bool, allowNeg bool) error {

	var (
		consume       []inventory.ConsumeLine
		moves         []inventory.Movement
		stockOrderIDs []uuid.UUID
		remRet        = make(map[uuid.UUID]variantRetQty, len(retMap))
		remPriorDmg   = make(map[uuid.UUID]decimal.Decimal, len(priorDamaged))
	)
	for k, v := range retMap {
		remRet[k] = v
	}
	for k, v := range priorDamaged {
		remPriorDmg[k] = v
	}

	for _, dl := range d.Lines {
		ot := typesMap[dl.OrderID]
		lineQty := decimal.RequireFromString(dl.Qty)
		if p := remPriorDmg[dl.VariantID]; p.IsPositive() {
			take := decimal.Min(lineQty, p)
			lineQty = lineQty.Sub(take)
			remPriorDmg[dl.VariantID] = p.Sub(take)
		}
		if !lineQty.IsPositive() {
			continue
		}
		rq := remRet[dl.VariantID]
		goodRet := decimal.Min(lineQty, rq.returned)
		rq.returned = rq.returned.Sub(goodRet)
		dmgRet := decimal.Min(lineQty.Sub(goodRet), rq.damaged)
		rq.damaged = rq.damaged.Sub(dmgRet)
		remRet[dl.VariantID] = rq

		if ot.StockDeductionPoint == "delivery" {
			if failed {
				// Only consume & deduct damaged items on a failed DC delivery;
				// undamaged items keep their reservations pending re-attempt or cancel.
				if dmgRet.IsPositive() {
					consume = append(consume, inventory.ConsumeLine{OrderItemID: dl.OrderItemID, Qty: dmgRet})
					moves = append(moves, inventory.Movement{
						BranchID: d.Branch.ID, VariantID: dl.VariantID, Qty: dmgRet.Neg(), Type: inventory.MoveDamage,
					})
					if !slices.Contains(stockOrderIDs, dl.OrderID) {
						stockOrderIDs = append(stockOrderIDs, dl.OrderID)
					}
				}
				continue
			}
			// Delivered DC: consume full remaining reservation on the order line;
			// good returns remain in on_hand, while delivered and damaged units
			// are posted out as MoveDelivery / MoveDamage.
			consume = append(consume, inventory.ConsumeLine{OrderItemID: dl.OrderItemID, Qty: lineQty})
			deliveredQty := lineQty.Sub(goodRet).Sub(dmgRet)
			if deliveredQty.IsPositive() {
				moves = append(moves, inventory.Movement{
					BranchID: d.Branch.ID, VariantID: dl.VariantID, Qty: deliveredQty.Neg(), Type: inventory.MoveDelivery,
				})
			}
			if dmgRet.IsPositive() {
				moves = append(moves, inventory.Movement{
					BranchID: d.Branch.ID, VariantID: dl.VariantID, Qty: dmgRet.Neg(), Type: inventory.MoveDamage,
				})
			}
			if !slices.Contains(stockOrderIDs, dl.OrderID) {
				stockOrderIDs = append(stockOrderIDs, dl.OrderID)
			}
			continue
		}

		// Stock was already deducted at dispatch (COD): put good returns back on shelf.
		if goodRet.IsPositive() {
			moves = append(moves, inventory.Movement{
				BranchID: d.Branch.ID, VariantID: dl.VariantID, Qty: goodRet, Type: inventory.MoveSaleReturn,
			})
		}
	}

	if len(consume) > 0 {
		if err := inventory.ConsumeOrderLines(ctx, tx, d.Branch.ID, consume); err != nil {
			return err
		}
	}
	if len(moves) > 0 {
		if err := inventory.Post(ctx, tx, inventory.Source{Type: "dispatch", ID: d.ID}, moves,
			inventory.PostOptions{AllowNegative: allowNeg}); err != nil {
			return err
		}
		if len(stockOrderIDs) > 0 && !failed {
			if _, err := tx.Exec(ctx, `UPDATE dispatches SET stock_posted_at = COALESCE(stock_posted_at, now()) WHERE id = $1`, d.ID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE orders SET stock_posted_at = COALESCE(stock_posted_at, now()) WHERE id = ANY($1)`, stockOrderIDs); err != nil {
				return err
			}
		}
	}
	return nil
}

func syncDispatchOrders(ctx context.Context, tx pgx.Tx, d Dispatch, note string) error {
	orderIDs := []uuid.UUID{}
	for _, dl := range d.Lines {
		if !slices.Contains(orderIDs, dl.OrderID) {
			orderIDs = append(orderIDs, dl.OrderID)
		}
	}
	slices.SortFunc(orderIDs, func(a, b uuid.UUID) int { return strings.Compare(a.String(), b.String()) })
	for _, oid := range orderIDs {
		if err := syncOrderDerivedStatuses(ctx, tx, oid, note); err != nil {
			return err
		}
	}
	return nil
}

func syncRunStatusTx(ctx context.Context, tx pgx.Tx, runID uuid.UUID) error {
	var total, pending, outCnt int
	if err := tx.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE status = 'pending'),
		count(*) FILTER (WHERE status = 'out')
		FROM delivery_stops WHERE run_id = $1`, runID).Scan(&total, &pending, &outCnt); err != nil {
		return err
	}
	if total == 0 {
		return nil
	}
	nextStatus := "in_progress"
	switch {
	case pending == total:
		nextStatus = "planned"
	case pending == 0 && outCnt == 0:
		nextStatus = "completed"
	}
	_, err := tx.Exec(ctx, `UPDATE delivery_runs SET
		status = CASE WHEN status = 'cancelled' THEN status ELSE $2 END,
		started_at = CASE WHEN started_at IS NULL AND $2 IN ('in_progress', 'completed') THEN now() ELSE started_at END,
		completed_at = CASE WHEN $2 = 'completed' THEN COALESCE(completed_at, now()) ELSE NULL END,
		version = version + 1
		WHERE id = $1`, runID, nextStatus)
	return err
}

// ── Loaders ───────────────────────────────────────────────────────────────────

const runSelect = `SELECT r.id, r.number, b.id, b.name, b.code, r.business_entity_id,
	dr.id, dr.membership_id, dr.name, dr.phone, dr.vehicle_number,
	r.run_date, r.status, r.notes,
	(SELECT count(*) FROM delivery_stops s WHERE s.run_id = r.id),
	(SELECT count(*) FROM delivery_stops s WHERE s.run_id = r.id AND s.status = 'delivered'),
	(SELECT count(*) FROM delivery_stops s WHERE s.run_id = r.id AND s.status = 'failed'),
	u.id, u.name, r.started_at, r.completed_at, r.created_at, r.updated_at, r.version
	FROM delivery_runs r
	JOIN branches b ON b.id = r.branch_id
	JOIN drivers dr ON dr.id = r.driver_id
	JOIN users u ON u.id = r.created_by`

func scanRun(row pgx.Row) (DeliveryRun, error) {
	var (
		r       DeliveryRun
		runDate time.Time
	)
	err := row.Scan(&r.ID, &r.Number, &r.Branch.ID, &r.Branch.Name, &r.Branch.Code, &r.BusinessEntityID,
		&r.Driver.ID, &r.Driver.MembershipID, &r.Driver.Name, &r.Driver.Phone, &r.Driver.VehicleNumber,
		&runDate, &r.Status, &r.Notes, &r.StopCount, &r.DeliveredCount, &r.FailedCount,
		&r.CreatedBy.ID, &r.CreatedBy.Name, &r.StartedAt, &r.CompletedAt, &r.CreatedAt, &r.UpdatedAt, &r.Version)
	if err != nil {
		return r, err
	}
	r.RunDate = runDate.Format(dateLayout)
	return r, nil
}

func loadRun(ctx context.Context, tx pgx.Tx, runID uuid.UUID, withStops bool) (DeliveryRun, error) {
	r, err := scanRun(tx.QueryRow(ctx, runSelect+` WHERE r.id = $1`, runID))
	if errors.Is(err, pgx.ErrNoRows) {
		return r, errRunNotFound()
	}
	if err != nil {
		return r, err
	}
	if withStops {
		rows, err := tx.Query(ctx, `SELECT id FROM delivery_stops WHERE run_id = $1 ORDER BY sequence, id`, runID)
		if err != nil {
			return r, err
		}
		stopIDs, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (uuid.UUID, error) {
			var id uuid.UUID
			return id, row.Scan(&id)
		})
		if err != nil {
			return r, err
		}
		stopsMap, err := loadStopsByIDs(ctx, tx, stopIDs)
		if err != nil {
			return r, err
		}
		r.Stops = make([]DeliveryStop, 0, len(stopIDs))
		for _, sid := range stopIDs {
			if st, ok := stopsMap[sid]; ok {
				r.Stops = append(r.Stops, st)
			}
		}
	}
	return r, nil
}

func loadSingleStop(ctx context.Context, tx pgx.Tx, stopID uuid.UUID) (DeliveryStop, error) {
	m, err := loadStopsByIDs(ctx, tx, []uuid.UUID{stopID})
	if err != nil {
		return DeliveryStop{}, err
	}
	st, ok := m[stopID]
	if !ok {
		return DeliveryStop{}, errStopNotFound()
	}
	return st, nil
}

func loadStopsByIDs(ctx context.Context, tx pgx.Tx, stopIDs []uuid.UUID) (map[uuid.UUID]DeliveryStop, error) {
	out := make(map[uuid.UUID]DeliveryStop, len(stopIDs))
	if len(stopIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT s.id, s.run_id, s.sequence, s.status,
		d.id, d.number, d.version, d.supply_status, c.id, c.name,
		s.proof_file_id, s.signature_file_id, s.cod_expected::text, s.cod_collected::text,
		pm.id, pm.name, s.cod_payment_id,
		i.id, i.number, i.grand_total::text, GREATEST(i.grand_total - i.amount_paid - i.amount_credited, 0)::text,
		s.notes, s.failure_reason, s.out_at, s.delivered_at, s.updated_at, s.version
		FROM delivery_stops s
		JOIN dispatches d ON d.id = s.dispatch_id
		JOIN customers c ON c.id = d.customer_id
		LEFT JOIN payment_modes pm ON pm.id = s.cod_payment_mode_id
		LEFT JOIN invoices i ON i.id = d.invoice_id
		WHERE s.id = ANY($1) ORDER BY s.sequence, s.id`, stopIDs)
	if err != nil {
		return nil, err
	}
	dispatchIDs := make([]uuid.UUID, 0, len(stopIDs))
	for rows.Next() {
		var (
			st             DeliveryStop
			pmID           *uuid.UUID
			pmName         *string
			codExp, codCol string
			invTot, invBal *string
		)
		if err := rows.Scan(&st.ID, &st.RunID, &st.Sequence, &st.Status,
			&st.DispatchID, &st.DispatchNumber, &st.DispatchVersion, &st.SupplyStatus, &st.Customer.ID, &st.Customer.Name,
			&st.ProofFileID, &st.SignatureFileID, &codExp, &codCol,
			&pmID, &pmName, &st.CodPaymentID,
			&st.InvoiceID, &st.InvoiceNumber, &invTot, &invBal,
			&st.Notes, &st.FailureReason, &st.OutAt, &st.DeliveredAt, &st.UpdatedAt, &st.Version); err != nil {
			rows.Close()
			return nil, err
		}
		st.CodExpected = money.FormatDB(codExp)
		st.CodCollected = money.FormatDB(codCol)
		st.CodPaymentMode = optRef(pmID, pmName)
		if invTot != nil {
			v := money.FormatDB(*invTot)
			st.InvoiceTotal = &v
		}
		if invBal != nil {
			v := money.FormatDB(*invBal)
			st.InvoiceBalance = &v
		}
		st.OrderNumbers = []string{}
		st.Lines = []DispatchLine{}
		st.Returns = []DeliveryReturn{}
		out[st.ID] = st
		dispatchIDs = append(dispatchIDs, st.DispatchID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Load dispatch lines, order numbers and ship-to addresses for all referenced dispatches.
	linesByDisp := make(map[uuid.UUID][]DispatchLine, len(dispatchIDs))
	ordersByDisp := make(map[uuid.UUID][]string, len(dispatchIDs))
	shipToByDisp := make(map[uuid.UUID]*Address, len(dispatchIDs))
	lRows, err := tx.Query(ctx, `SELECT dl.dispatch_id, dl.id, dl.order_id, o.number, o.ship_to,
		dl.order_item_id, dl.variant_id, oi.sku, oi.name,
		oi.unit_id, oi.unit_code, dl.qty::text
		FROM dispatch_lines dl
		JOIN orders o ON o.id = dl.order_id
		JOIN order_items oi ON oi.id = dl.order_item_id
		WHERE dl.dispatch_id = ANY($1)
		ORDER BY o.created_at, oi.position, dl.id`, dispatchIDs)
	if err != nil {
		return nil, err
	}
	for lRows.Next() {
		var (
			dispID uuid.UUID
			dl     DispatchLine
			ship   []byte
		)
		if err := lRows.Scan(&dispID, &dl.ID, &dl.OrderID, &dl.OrderNumber, &ship,
			&dl.OrderItemID, &dl.VariantID, &dl.SKU, &dl.Name,
			&dl.Unit.ID, &dl.Unit.Code, &dl.Qty); err != nil {
			lRows.Close()
			return nil, err
		}
		dl.Qty = money.FormatDB(dl.Qty)
		linesByDisp[dispID] = append(linesByDisp[dispID], dl)
		if dl.OrderNumber != nil && !slices.Contains(ordersByDisp[dispID], *dl.OrderNumber) {
			ordersByDisp[dispID] = append(ordersByDisp[dispID], *dl.OrderNumber)
		}
		if shipToByDisp[dispID] == nil && len(ship) > 0 && string(ship) != "null" {
			var addr Address
			if json.Unmarshal(ship, &addr) == nil {
				shipToByDisp[dispID] = &addr
			}
		}
	}
	lRows.Close()
	if err := lRows.Err(); err != nil {
		return nil, err
	}

	// Load delivery returns per stop.
	retByStop := make(map[uuid.UUID][]DeliveryReturn, len(stopIDs))
	rRows, err := tx.Query(ctx, `SELECT dr.stop_id, dr.id, dr.variant_id, pv.sku,
		CASE WHEN pv.name = '' THEN p.name ELSE p.name || ' - ' || pv.name END,
		dr.qty::text, dr.reason, dr.created_at
		FROM delivery_returns dr
		JOIN product_variants pv ON pv.id = dr.variant_id
		JOIN products p ON p.id = pv.product_id
		WHERE dr.stop_id = ANY($1)
		ORDER BY dr.created_at, dr.id`, stopIDs)
	if err != nil {
		return nil, err
	}
	for rRows.Next() {
		var (
			sid uuid.UUID
			ret DeliveryReturn
		)
		if err := rRows.Scan(&sid, &ret.ID, &ret.VariantID, &ret.SKU, &ret.Name, &ret.Qty, &ret.Reason, &ret.CreatedAt); err != nil {
			rRows.Close()
			return nil, err
		}
		ret.Qty = money.FormatDB(ret.Qty)
		retByStop[sid] = append(retByStop[sid], ret)
	}
	rRows.Close()
	if err := rRows.Err(); err != nil {
		return nil, err
	}

	for id, st := range out {
		if ls := linesByDisp[st.DispatchID]; ls != nil {
			st.Lines = ls
		}
		if os := ordersByDisp[st.DispatchID]; os != nil {
			st.OrderNumbers = os
		}
		st.ShipTo = shipToByDisp[st.DispatchID]
		if rs := retByStop[id]; rs != nil {
			st.Returns = rs
		}
		out[id] = st
	}
	return out, nil
}

func buildSheetSummary(run DeliveryRun) SheetSummary {
	var (
		sum       SheetSummary
		codExp    = decimal.Zero
		codCol    = decimal.Zero
		itemOrder []uuid.UUID
	)
	type agg struct {
		vid       uuid.UUID
		sku, name string
		unit      UnitRef
		total     decimal.Decimal
		delivered decimal.Decimal
		returned  decimal.Decimal
		damaged   decimal.Decimal
	}
	items := map[uuid.UUID]*agg{}

	sum.TotalStops = len(run.Stops)
	for _, st := range run.Stops {
		switch st.Status {
		case "pending":
			sum.PendingStops++
		case "out":
			sum.OutStops++
		case "delivered":
			sum.DeliveredStops++
		case "failed":
			sum.FailedStops++
		}
		codExp = codExp.Add(decimal.RequireFromString(st.CodExpected))
		codCol = codCol.Add(decimal.RequireFromString(st.CodCollected))
		stopRetByVar := map[uuid.UUID]decimal.Decimal{}
		for _, ret := range st.Returns {
			q := decimal.RequireFromString(ret.Qty)
			stopRetByVar[ret.VariantID] = stopRetByVar[ret.VariantID].Add(q)
			if a, ok := items[ret.VariantID]; ok {
				if ret.Reason == "returned" {
					a.returned = a.returned.Add(q)
				} else {
					a.damaged = a.damaged.Add(q)
				}
			}
		}
		stopTotalByVar := map[uuid.UUID]decimal.Decimal{}
		for _, dl := range st.Lines {
			a, ok := items[dl.VariantID]
			if !ok {
				a = &agg{vid: dl.VariantID, sku: dl.SKU, name: dl.Name, unit: dl.Unit}
				items[dl.VariantID] = a
				itemOrder = append(itemOrder, dl.VariantID)
			}
			q := decimal.RequireFromString(dl.Qty)
			a.total = a.total.Add(q)
			stopTotalByVar[dl.VariantID] = stopTotalByVar[dl.VariantID].Add(q)
			// Add returns tracked on this stop if seen after lines.
		}
		if st.Status == "delivered" {
			for vid, totQ := range stopTotalByVar {
				deliv := totQ.Sub(stopRetByVar[vid])
				if deliv.IsPositive() {
					items[vid].delivered = items[vid].delivered.Add(deliv)
				}
			}
		}
	}
	// Note: st.Returns above ran before items[] were initialized for first stop!
	// Recompute returned/damaged across stops cleanly in a single pass.
	for _, a := range items {
		a.returned = decimal.Zero
		a.damaged = decimal.Zero
	}
	for _, st := range run.Stops {
		for _, ret := range st.Returns {
			if a, ok := items[ret.VariantID]; ok {
				q := decimal.RequireFromString(ret.Qty)
				if ret.Reason == "returned" {
					a.returned = a.returned.Add(q)
				} else {
					a.damaged = a.damaged.Add(q)
				}
			}
		}
	}
	sum.TotalCodExpected = money.Format(codExp)
	sum.TotalCodCollected = money.Format(codCol)
	sum.ItemTotals = make([]SheetItemTotal, 0, len(itemOrder))
	for _, vid := range itemOrder {
		a := items[vid]
		sum.ItemTotals = append(sum.ItemTotals, SheetItemTotal{
			VariantID:    a.vid,
			SKU:          a.sku,
			Name:         a.name,
			Unit:         a.unit,
			TotalQty:     money.Format(a.total),
			DeliveredQty: money.Format(a.delivered),
			ReturnedQty:  money.Format(a.returned),
			DamagedQty:   money.Format(a.damaged),
		})
	}
	return sum
}

func dedupeUUIDs(ids []uuid.UUID) []uuid.UUID {
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id != uuid.Nil && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// creditDeliveryReturnsTx issues credit notes for everything on a delivered
// dispatch that the customer did not keep: goods refused at the door
// (restocked), goods damaged now, and goods damaged on earlier failed
// attempts. The stock side was already posted by applyDeliveryStockTx; this
// reduces the invoice and the receivable to what was actually supplied (R3).
func (s *Service) creditDeliveryReturnsTx(ctx context.Context, tx pgx.Tx, d Dispatch,
	retMap map[uuid.UUID]variantRetQty, priorDamaged map[uuid.UUID]decimal.Decimal, reason string) ([]billing.CreditNote, error) {
	remRet := make(map[uuid.UUID]variantRetQty, len(retMap))
	for k, v := range retMap {
		remRet[k] = v
	}
	remPrior := make(map[uuid.UUID]decimal.Decimal, len(priorDamaged))
	for k, v := range priorDamaged {
		remPrior[k] = v
	}

	var credit []billing.ReturnCreditLine
	for _, dl := range d.Lines {
		lineQty := decimal.RequireFromString(dl.Qty)
		prior := decimal.Min(lineQty, remPrior[dl.VariantID])
		remPrior[dl.VariantID] = remPrior[dl.VariantID].Sub(prior)
		left := lineQty.Sub(prior)
		rq := remRet[dl.VariantID]
		good := decimal.Min(left, rq.returned)
		rq.returned = rq.returned.Sub(good)
		damaged := decimal.Min(left.Sub(good), rq.damaged)
		rq.damaged = rq.damaged.Sub(damaged)
		remRet[dl.VariantID] = rq

		lost := prior.Add(damaged)
		for _, part := range []struct {
			qty     decimal.Decimal
			restock bool
		}{{good, true}, {lost, false}} {
			if !part.qty.IsPositive() {
				continue
			}
			lines, err := invoiceItemsForDispatchLine(ctx, tx, dl, part.qty)
			if err != nil {
				return nil, err
			}
			for i := range lines {
				lines[i].Restock = part.restock
			}
			credit = append(credit, lines...)
		}
	}
	if len(credit) == 0 {
		return nil, nil
	}
	return s.billing.IssueReturnCreditNotesTx(ctx, tx, reason, credit)
}

// invoiceItemsForDispatchLine finds the finalised invoice lines that billed a
// dispatch line: the dispatch invoice's own line, else (for orders invoiced
// early) the order line's invoice lines with quantity still creditable.
func invoiceItemsForDispatchLine(ctx context.Context, tx pgx.Tx, dl DispatchLine, qty decimal.Decimal) ([]billing.ReturnCreditLine, error) {
	rows, err := tx.Query(ctx, `SELECT ii.id, (ii.qty - ii.returned_qty)::text
		FROM invoice_items ii JOIN invoices i ON i.id = ii.invoice_id
		WHERE i.status = 'finalised' AND ii.qty > ii.returned_qty
		  AND (ii.dispatch_line_id = $1 OR (ii.dispatch_line_id IS NULL AND ii.order_item_id = $2))
		ORDER BY (ii.dispatch_line_id IS NULL), i.created_at DESC, ii.position`, dl.ID, dl.OrderItemID)
	if err != nil {
		return nil, err
	}
	type avail struct {
		id  uuid.UUID
		qty string
	}
	items, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (avail, error) {
		var a avail
		err := r.Scan(&a.id, &a.qty)
		return a, err
	})
	if err != nil {
		return nil, err
	}
	var out []billing.ReturnCreditLine
	left := qty
	for _, it := range items {
		if !left.IsPositive() {
			break
		}
		take := decimal.Min(left, decimal.RequireFromString(it.qty))
		out = append(out, billing.ReturnCreditLine{InvoiceItemID: it.id, Qty: take})
		left = left.Sub(take)
	}
	if left.IsPositive() {
		return nil, apperr.Conflict("RETURN_NOT_INVOICED",
			"Some returned goods aren't on a finalised invoice, so they can't be credited.")
	}
	return out, nil
}
