package orders

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const (
	TransferRequested = "requested"
	TransferAccepted  = "accepted"
	TransferRejected  = "rejected"
	TransferCancelled = "cancelled"
)

var (
	TransferStatuses   = []string{TransferRequested, TransferAccepted, TransferRejected, TransferCancelled}
	TransferDirections = []string{"incoming", "outgoing"}
)

type OrderTransfer struct {
	ID           uuid.UUID  `json:"id"`
	OrderID      uuid.UUID  `json:"order_id"`
	OrderNumber  *string    `json:"order_number"`
	OrderStatus  string     `json:"order_status"`
	FromBranch   BranchRef  `json:"from_branch"`
	ToBranch     BranchRef  `json:"to_branch"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason"`
	DecisionNote string     `json:"decision_note"`
	RequestedBy  Ref        `json:"requested_by"`
	RequestedAt  time.Time  `json:"requested_at"`
	DecidedBy    *Ref       `json:"decided_by"`
	DecidedAt    *time.Time `json:"decided_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	Version      int        `json:"version"`
}

type TransferRequestInput struct {
	ToBranchID uuid.UUID `json:"to_branch_id"`
	Reason     string    `json:"reason"`
	Version    *int      `json:"version"`
}

func errTransferNotFound() error { return apperr.NotFound("Order transfer not found.") }

func errTransferStatus(tr OrderTransfer, action string) error {
	return apperr.Conflict("INVALID_TRANSITION", fmt.Sprintf("This transfer is %s, so it can't be %s.",
		tr.Status, action))
}

func canViewTransfer(ctx context.Context, tr OrderTransfer) bool {
	return allowedIn(ctx, permissions.OrderView, tr.FromBranch.ID) ||
		allowedIn(ctx, permissions.OrderView, tr.ToBranch.ID)
}

const transferSelect = `SELECT t.id, t.order_id, o.number, o.status,
	fb.id, fb.name, fb.code, tb.id, tb.name, tb.code,
	t.status, t.reason, t.decision_note,
	ru.id, ru.name, t.requested_at, du.id, du.name, t.decided_at,
	t.updated_at, t.version
	FROM order_transfers t
	JOIN orders o ON o.id = t.order_id
	JOIN branches fb ON fb.id = t.from_branch_id
	JOIN branches tb ON tb.id = t.to_branch_id
	JOIN users ru ON ru.id = t.requested_by
	LEFT JOIN users du ON du.id = t.decided_by`

func scanTransfer(row pgx.Row) (OrderTransfer, error) {
	var (
		tr    OrderTransfer
		dID   *uuid.UUID
		dName *string
	)
	err := row.Scan(&tr.ID, &tr.OrderID, &tr.OrderNumber, &tr.OrderStatus,
		&tr.FromBranch.ID, &tr.FromBranch.Name, &tr.FromBranch.Code,
		&tr.ToBranch.ID, &tr.ToBranch.Name, &tr.ToBranch.Code,
		&tr.Status, &tr.Reason, &tr.DecisionNote,
		&tr.RequestedBy.ID, &tr.RequestedBy.Name, &tr.RequestedAt, &dID, &dName, &tr.DecidedAt,
		&tr.UpdatedAt, &tr.Version)
	if err != nil {
		return tr, err
	}
	tr.DecidedBy = optRef(dID, dName)
	return tr, nil
}

func loadTransfer(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (OrderTransfer, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM order_transfers WHERE id = $1 FOR UPDATE`, id); err != nil {
			return OrderTransfer{}, err
		}
	}
	tr, err := scanTransfer(tx.QueryRow(ctx, transferSelect+` WHERE t.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return tr, errTransferNotFound()
	}
	return tr, err
}

func writeTransferOutbox(ctx context.Context, tx pgx.Tx, eventType string, transferID uuid.UUID, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO outbox_events (id, tenant_id, event_type, aggregate_type, aggregate_id, payload)
		VALUES ($1, $2, $3, 'order_transfer', $4, $5)`,
		uuid.Must(uuid.NewV7()), rowops.Tenancy(ctx).TenantID, eventType, transferID, b)
	return err
}

// checkTransferEligibility verifies R3: open order, supply_status=not_supplied,
// no stock deducted, and no active draft or finalised invoice.
func checkTransferEligibility(ctx context.Context, tx pgx.Tx, o Order) error {
	if !open(o.Status) {
		return errStatus(o, "transferred")
	}
	var stockPostedAt *time.Time
	if err := tx.QueryRow(ctx, `SELECT stock_posted_at FROM orders WHERE id = $1`, o.ID).Scan(&stockPostedAt); err != nil {
		return err
	}
	if stockPostedAt != nil || o.SupplyStatus != "not_supplied" || o.InvoiceStatus != "none" {
		return apperr.Conflict("TRANSFER_NOT_ELIGIBLE",
			"Orders that have been supplied, stock-posted or invoiced can't be transferred.")
	}
	for _, l := range o.Lines {
		if !isZero(l.DispatchedQty) || !isZero(l.InvoicedQty) {
			return apperr.Conflict("TRANSFER_NOT_ELIGIBLE",
				"Orders that have dispatched or invoiced quantities can't be transferred.")
		}
	}
	var linked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM dispatch_lines WHERE order_id = $1)
		OR EXISTS(SELECT 1 FROM invoice_orders WHERE order_id = $1 AND active)`, o.ID).Scan(&linked); err != nil {
		return err
	}
	if linked {
		return apperr.Conflict("TRANSFER_NOT_ELIGIBLE",
			"Orders with dispatches or active invoices can't be transferred.")
	}
	return nil
}

// RequestTransfer starts a branch transfer request for an eligible open order (R3).
func (s *Service) RequestTransfer(ctx context.Context, orderID uuid.UUID, in TransferRequestInput) (OrderTransfer, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	if in.ToBranchID == uuid.Nil {
		f.Add("to_branch_id", "Choose the destination branch.")
	}
	reason := strings.TrimSpace(in.Reason)
	if len([]rune(reason)) > 500 {
		f.Add("reason", "Use at most 500 characters.")
	}
	if err := f.Err(); err != nil {
		return OrderTransfer{}, err
	}

	var out OrderTransfer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		o, err := loadOrder(ctx, tx, orderID, true)
		if err != nil {
			return err
		}
		if !canView(ctx, o) {
			return errNotFound()
		}
		if !allowedIn(ctx, permissions.OrderTransfer, o.Branch.ID) {
			return errForbidden("You can't transfer orders out of this branch.")
		}
		if o.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if in.ToBranchID == o.Branch.ID {
			return rowops.FieldErr("to_branch_id", "Choose a different branch than the order's current branch.")
		}
		if err := checkBranch(ctx, tx, in.ToBranchID); err != nil {
			return rowops.FieldErr("to_branch_id", "Destination branch not found or inactive.")
		}
		if err := checkTransferEligibility(ctx, tx, o); err != nil {
			return err
		}
		id := uuid.Must(uuid.NewV7())
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `INSERT INTO order_transfers (id, tenant_id, order_id, from_branch_id, to_branch_id,
				reason, requested_by) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			id, t.TenantID, o.ID, o.Branch.ID, in.ToBranchID, reason, t.UserID); err != nil {
			if database.IsUniqueViolation(err, "order_transfers_pending_uq") {
				return apperr.Conflict("TRANSFER_ALREADY_PENDING", "This order already has a pending transfer request.")
			}
			return err
		}
		if out, err = loadTransfer(ctx, tx, id, false); err != nil {
			return err
		}
		payload := map[string]any{"order_id": o.ID, "order_number": o.Number, "from_branch_id": o.Branch.ID,
			"to_branch_id": in.ToBranchID, "reason": reason}
		if err := rowops.Record(ctx, tx, "order_transfer.requested", "order_transfer", id, nil, payload); err != nil {
			return err
		}
		return writeTransferOutbox(ctx, tx, "order_transfer.requested", id, payload)
	})
	return out, err
}

// AcceptTransfer moves the order and its reservations to the destination
// branch in a single transaction, locking order → transfer → stock balances (R5).
func (s *Service) AcceptTransfer(ctx context.Context, transferID uuid.UUID, in TransitionInput) (OrderTransfer, error) {
	if in.Version == nil {
		return OrderTransfer{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	note := strings.TrimSpace(in.Reason)
	if len([]rune(note)) > 500 {
		return OrderTransfer{}, rowops.FieldErr("reason", "Use at most 500 characters.")
	}
	var out OrderTransfer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		// Read order_id unlocked first so locks are always taken in order → transfer → balances order (R5).
		var orderID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT order_id FROM order_transfers WHERE id = $1`, transferID).Scan(&orderID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return errTransferNotFound()
			}
			return err
		}
		o, err := loadOrder(ctx, tx, orderID, true)
		if err != nil {
			return err
		}
		tr, err := loadTransfer(ctx, tx, transferID, true)
		if err != nil {
			return err
		}
		if !canViewTransfer(ctx, tr) {
			return errTransferNotFound()
		}
		if !allowedIn(ctx, permissions.OrderTransfer, tr.ToBranch.ID) {
			return errForbidden("You can't accept transfers into this branch.")
		}
		if tr.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if tr.Status != TransferRequested {
			return errTransferStatus(tr, "accepted")
		}
		if o.Branch.ID != tr.FromBranch.ID {
			return apperr.Conflict("INVALID_TRANSITION", "This order is no longer at the source branch.")
		}
		if err := checkBranch(ctx, tx, tr.ToBranch.ID); err != nil {
			return err
		}
		if err := checkTransferEligibility(ctx, tx, o); err != nil {
			return err
		}
		if err := inventory.MoveReservations(ctx, tx, o.ID, tr.FromBranch.ID, tr.ToBranch.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET branch_id = $2, version = version + 1 WHERE id = $1`,
			o.ID, tr.ToBranch.ID); err != nil {
			return err
		}
		msg := fmt.Sprintf("Transferred from %s to %s.", tr.FromBranch.Code, tr.ToBranch.Code)
		if err := recordStatus(ctx, tx, o.ID, &o.Status, o.Status, msg); err != nil {
			return err
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE order_transfers SET status = 'accepted', decision_note = $2,
				decided_by = $3, decided_at = now(), version = version + 1 WHERE id = $1`,
			transferID, note, t.UserID); err != nil {
			return err
		}
		if out, err = loadTransfer(ctx, tx, transferID, false); err != nil {
			return err
		}
		payload := map[string]any{"order_id": o.ID, "order_number": o.Number,
			"from_branch_id": tr.FromBranch.ID, "to_branch_id": tr.ToBranch.ID, "decision_note": note}
		if err := rowops.Record(ctx, tx, "order_transfer.accepted", "order_transfer", transferID,
			map[string]any{"status": TransferRequested, "branch_id": tr.FromBranch.ID},
			map[string]any{"status": TransferAccepted, "branch_id": tr.ToBranch.ID, "order_id": o.ID}); err != nil {
			return err
		}
		return writeTransferOutbox(ctx, tx, "order_transfer.accepted", transferID, payload)
	})
	return out, err
}

func (s *Service) decideTransfer(ctx context.Context, transferID uuid.UUID, in TransitionInput,
	to, verb string, needReason bool, branch func(OrderTransfer) uuid.UUID) (OrderTransfer, error) {
	if in.Version == nil {
		return OrderTransfer{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	reason := strings.TrimSpace(in.Reason)
	if needReason && reason == "" {
		return OrderTransfer{}, rowops.FieldErr("reason", "Say why the transfer is being "+verb+".")
	}
	if len([]rune(reason)) > 500 {
		return OrderTransfer{}, rowops.FieldErr("reason", "Use at most 500 characters.")
	}
	var out OrderTransfer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		tr, err := loadTransfer(ctx, tx, transferID, true)
		if err != nil {
			return err
		}
		if !canViewTransfer(ctx, tr) {
			return errTransferNotFound()
		}
		if !allowedIn(ctx, permissions.OrderTransfer, branch(tr)) {
			return errForbidden("You can't " + verb + " this transfer.")
		}
		if tr.Version != *in.Version {
			return rowops.ErrVersion()
		}
		if tr.Status != TransferRequested {
			return errTransferStatus(tr, verb)
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE order_transfers SET status = $2, decision_note = $3,
				decided_by = $4, decided_at = now(), version = version + 1 WHERE id = $1`,
			transferID, to, reason, t.UserID); err != nil {
			return err
		}
		if out, err = loadTransfer(ctx, tx, transferID, false); err != nil {
			return err
		}
		payload := map[string]any{"order_id": tr.OrderID, "order_number": tr.OrderNumber,
			"from_branch_id": tr.FromBranch.ID, "to_branch_id": tr.ToBranch.ID, "reason": reason}
		if err := rowops.Record(ctx, tx, "order_transfer."+to, "order_transfer", transferID,
			map[string]any{"status": TransferRequested}, map[string]any{"status": to, "reason": reason}); err != nil {
			return err
		}
		return writeTransferOutbox(ctx, tx, "order_transfer."+to, transferID, payload)
	})
	return out, err
}

func (s *Service) RejectTransfer(ctx context.Context, transferID uuid.UUID, in TransitionInput) (OrderTransfer, error) {
	return s.decideTransfer(ctx, transferID, in, TransferRejected, "rejected", true,
		func(tr OrderTransfer) uuid.UUID { return tr.ToBranch.ID })
}

func (s *Service) CancelTransfer(ctx context.Context, transferID uuid.UUID, in TransitionInput) (OrderTransfer, error) {
	return s.decideTransfer(ctx, transferID, in, TransferCancelled, "cancelled", false,
		func(tr OrderTransfer) uuid.UUID { return tr.FromBranch.ID })
}

// ─────────────────────────────── Reading ───────────────────────────────

var TransferListSpec = listq.Spec{
	Sorts: map[string]string{
		"requested_at": "t.requested_at", "decided_at": "t.decided_at", "status": "t.status",
	},
	DefaultSort: "-requested_at",
	IDColumn:    "t.id",
}

type TransferFilter struct {
	Direction string
	Statuses  []string
	OrderID   *uuid.UUID
	BranchID  *uuid.UUID
}

func (s *Service) Transfers(ctx context.Context, p listq.Params, f TransferFilter) ([]OrderTransfer, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		switch f.Direction {
		case "incoming":
			w.Add("t.to_branch_id = ANY(?)", ids)
		case "outgoing":
			w.Add("t.from_branch_id = ANY(?)", ids)
		default:
			w.Add("(t.from_branch_id = ANY(?) OR t.to_branch_id = ANY(?))", ids, ids)
		}
	}
	if f.BranchID != nil {
		switch f.Direction {
		case "incoming":
			w.Add("t.to_branch_id = ?", *f.BranchID)
		case "outgoing":
			w.Add("t.from_branch_id = ?", *f.BranchID)
		default:
			w.Add("(t.from_branch_id = ? OR t.to_branch_id = ?)", *f.BranchID, *f.BranchID)
		}
	}
	if len(f.Statuses) > 0 {
		w.Add("t.status = ANY(?)", f.Statuses)
	}
	if f.OrderID != nil {
		w.Add("t.order_id = ?", *f.OrderID)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(o.number ILIKE ? OR fb.name ILIKE ? OR tb.name ILIKE ?)", like, like, like)
	}
	out := []OrderTransfer{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		const from = ` FROM order_transfers t
			JOIN orders o ON o.id = t.order_id
			JOIN branches fb ON fb.id = t.from_branch_id
			JOIN branches tb ON tb.id = t.to_branch_id `
		if err := tx.QueryRow(ctx, `SELECT count(*)`+from+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, transferSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrderTransfer, error) { return scanTransfer(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) Transfer(ctx context.Context, id uuid.UUID) (OrderTransfer, error) {
	var tr OrderTransfer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		tr, err = loadTransfer(ctx, tx, id, false)
		if err == nil && !canViewTransfer(ctx, tr) {
			err = errTransferNotFound()
		}
		return err
	})
	return tr, err
}

// OrderTransfers returns the transfer history of one order, newest first.
func (s *Service) OrderTransfers(ctx context.Context, orderID uuid.UUID) ([]OrderTransfer, error) {
	out := []OrderTransfer{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		o, err := loadOrder(ctx, tx, orderID, false)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, transferSelect+` WHERE t.order_id = $1 ORDER BY t.requested_at DESC, t.id DESC`, orderID)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (OrderTransfer, error) { return scanTransfer(r) })
		if err != nil {
			return err
		}
		allowed := canView(ctx, o)
		for _, tr := range list {
			if allowed || canViewTransfer(ctx, tr) {
				out = append(out, tr)
			}
		}
		if !allowed && len(out) == 0 {
			return errNotFound()
		}
		return nil
	})
	return out, err
}
