package inventory

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// PostInput is the body of post and dispatch.
type PostInput struct {
	// AllowNegative confirms posting after a NEGATIVE_STOCK_WARNING.
	AllowNegative bool `json:"allow_negative"`
}

// DecisionInput is the body of a request rejection.
type DecisionInput struct {
	Reason string `json:"reason"`
}

// transition runs fn on the locked document after the common checks, then
// returns the reloaded document. key must be held in the branch picked by
// branchOf.
func (s *Service) transition(ctx context.Context, id uuid.UUID, key string, branchOf func(Document) uuid.UUID,
	fn func(tx pgx.Tx, d Document) error) (Document, error) {
	var out Document
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		d, err := loadDocument(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canView(ctx, d) {
			return errDocNotFound()
		}
		if !allowedIn(ctx, key, branchOf(d)) {
			return errBranchDenied()
		}
		if err := fn(tx, d); err != nil {
			return err
		}
		out, err = loadDocument(ctx, tx, id, false)
		return err
	})
	return out, err
}

func ownBranch(d Document) uuid.UUID { return d.Branch.ID }

func otherBranch(d Document) uuid.UUID {
	if d.ToBranch == nil {
		return uuid.Nil
	}
	return d.ToBranch.ID
}

func needLines(d Document) error {
	if len(d.Lines) == 0 {
		return apperr.Validation("NO_LINES", "Add at least one item first.")
	}
	return nil
}

func activeBranches(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) error {
	for _, id := range ids {
		b, err := loadBranch(ctx, tx, id, "branch_id")
		if err != nil {
			return err
		}
		if b.Archived {
			return apperr.Conflict("BRANCH_ARCHIVED", fmt.Sprintf("Branch %s is archived.", b.Name))
		}
	}
	return nil
}

func lineQty(l DocLine) (decimal.Decimal, error) { return decimal.NewFromString(l.Qty) }

// allocate gives the document its number in the series of its business entity.
func allocate(ctx context.Context, tx pgx.Tx, d Document) (string, error) {
	var entityID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT business_entity_id FROM stock_documents WHERE id = $1`, d.ID).Scan(&entityID); err != nil {
		return "", err
	}
	date, err := time.Parse(dateLayout, d.DocumentDate)
	if err != nil {
		return "", err
	}
	if err := rowops.CheckOpenPeriod(ctx, tx, date); err != nil {
		return "", err
	}
	return numbering.Next(ctx, tx, tc(ctx).TenantID, entityID, numbering.StockDocument, date)
}

// movementsOf turns a single-branch document's lines into movements.
func movementsOf(d Document) ([]Movement, error) {
	out := make([]Movement, 0, len(d.Lines))
	for _, l := range d.Lines {
		q, err := lineQty(l)
		if err != nil {
			return nil, err
		}
		m := Movement{BranchID: d.Branch.ID, VariantID: l.Variant.ID, Qty: q}
		switch d.Type {
		case DocOpening:
			m.Type = MoveOpening
		case DocAdjustment:
			m.Type = MoveAdjustment
		case DocDamage:
			m.Type = MoveDamage
		case DocProduction:
			m.Type = MoveProductionIn
			if l.Direction == "out" {
				m.Type = MoveProductionOut
			}
		default:
			return nil, fmt.Errorf("inventory: %s has no single-branch movements", d.Type)
		}
		if l.Direction == "out" {
			m.Qty = q.Neg()
		}
		out = append(out, m)
	}
	return out, nil
}

// checkReadyToPost applies the per-type rules that drafts may still break.
func checkReadyToPost(ctx context.Context, tx pgx.Tx, d Document) error {
	if err := needLines(d); err != nil {
		return err
	}
	if (d.Type == DocAdjustment || d.Type == DocDamage) && strings.TrimSpace(d.Reason) == "" {
		return rowops.FieldErr("reason", "Give a reason before posting.")
	}
	if d.Type == DocProduction {
		produced := false
		for _, l := range d.Lines {
			produced = produced || l.Direction == "in"
		}
		if !produced {
			return apperr.Validation("NO_OUTPUT", "Add at least one produced item (direction in).")
		}
	}
	if d.Type == DocOpening {
		ids := make([]uuid.UUID, 0, len(d.Lines))
		for _, l := range d.Lines {
			ids = append(ids, l.Variant.ID)
		}
		rows, err := tx.Query(ctx, `SELECT DISTINCT v.sku FROM stock_movements m JOIN product_variants v ON v.id = m.variant_id
			WHERE m.branch_id = $1 AND m.variant_id = ANY($2) ORDER BY v.sku`, d.Branch.ID, ids)
		if err != nil {
			return err
		}
		skus, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		if len(skus) > 0 {
			return apperr.Conflict("OPENING_STOCK_EXISTS",
				"Some items already have stock history in this branch. Use an adjustment for them instead.").
				WithDetails(map[string]any{"skus": skus})
		}
	}
	return nil
}

// Post posts an opening stock, adjustment, damage or production document.
func (s *Service) Post(ctx context.Context, id uuid.UUID, in PostInput) (Document, error) {
	return s.transition(ctx, id, permissions.StockDocPost, ownBranch, func(tx pgx.Tx, d Document) error {
		if d.Type == DocTransfer || d.Type == DocRequest {
			return apperr.Conflict("INVALID_ACTION", "Transfers are sent with dispatch and requests with submit.")
		}
		if d.Status != "draft" {
			return errStatus(d, "posted")
		}
		if err := activeBranches(ctx, tx, d.Branch.ID); err != nil {
			return err
		}
		if err := checkReadyToPost(ctx, tx, d); err != nil {
			return err
		}
		number, err := allocate(ctx, tx, d)
		if err != nil {
			return err
		}
		moves, err := movementsOf(d)
		if err != nil {
			return err
		}
		if err := Post(ctx, tx, Source{Type: sourceDoc, ID: d.ID}, moves, PostOptions{AllowNegative: in.AllowNegative}); err != nil {
			return err
		}
		return s.finish(ctx, tx, d, "posted", number, "stock_document.posted")
	})
}

// finish moves the document out of draft and audits it.
func (s *Service) finish(ctx context.Context, tx pgx.Tx, d Document, status, number, action string) error {
	if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = $2, number = $3, posted_by = $4, posted_at = now(),
		version = version + 1 WHERE id = $1`, d.ID, status, number, tc(ctx).UserID); err != nil {
		return err
	}
	return rowops.Record(ctx, tx, action, "stock_document", d.ID, nil, auditView(d, status, number))
}

func auditView(d Document, status, number string) map[string]any {
	lines := make([]map[string]any, 0, len(d.Lines))
	for _, l := range d.Lines {
		lines = append(lines, map[string]any{"sku": l.Variant.SKU, "qty": l.Qty, "direction": l.Direction})
	}
	v := map[string]any{"type": d.Type, "number": number, "status": status, "branch_id": d.Branch.ID,
		"document_date": d.DocumentDate, "reason": d.Reason, "lines": lines}
	if d.ToBranch != nil {
		v["to_branch_id"] = d.ToBranch.ID
	}
	return v
}

// Dispatch sends a transfer: stock leaves the source branch and is in transit.
func (s *Service) Dispatch(ctx context.Context, id uuid.UUID, in PostInput) (Document, error) {
	return s.transition(ctx, id, permissions.StockDocPost, ownBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocTransfer {
			return apperr.Conflict("INVALID_ACTION", "Only transfers are dispatched.")
		}
		if d.Status != "draft" {
			return errStatus(d, "dispatched")
		}
		if err := needLines(d); err != nil {
			return err
		}
		if err := activeBranches(ctx, tx, d.Branch.ID, otherBranch(d)); err != nil {
			return err
		}
		number, err := allocate(ctx, tx, d)
		if err != nil {
			return err
		}
		moves := make([]Movement, 0, len(d.Lines))
		for _, l := range d.Lines {
			q, err := lineQty(l)
			if err != nil {
				return err
			}
			moves = append(moves, Movement{BranchID: d.Branch.ID, VariantID: l.Variant.ID, Qty: q.Neg(), Type: MoveTransferOut})
		}
		if err := Post(ctx, tx, Source{Type: sourceDoc, ID: d.ID}, moves, PostOptions{AllowNegative: in.AllowNegative}); err != nil {
			return err
		}
		return s.finish(ctx, tx, d, "in_transit", number, "stock_document.dispatched")
	})
}

// Receive books a transfer in at the destination branch.
func (s *Service) Receive(ctx context.Context, id uuid.UUID) (Document, error) {
	return s.transition(ctx, id, permissions.StockReceive, otherBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocTransfer {
			return apperr.Conflict("INVALID_ACTION", "Only transfers are received.")
		}
		if d.Status != "in_transit" {
			return errStatus(d, "received")
		}
		if err := activeBranches(ctx, tx, otherBranch(d)); err != nil {
			return err
		}
		moves := make([]Movement, 0, len(d.Lines))
		for _, l := range d.Lines {
			q, err := lineQty(l)
			if err != nil {
				return err
			}
			moves = append(moves, Movement{BranchID: otherBranch(d), VariantID: l.Variant.ID, Qty: q, Type: MoveTransferIn})
		}
		if err := Post(ctx, tx, Source{Type: sourceDoc, ID: d.ID}, moves, PostOptions{}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = 'received', received_by = $2, received_at = now(),
			version = version + 1 WHERE id = $1`, d.ID, tc(ctx).UserID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "stock_document.received", "stock_document", d.ID, nil,
			auditView(d, "received", derefNumber(d)))
	})
}

func derefNumber(d Document) string {
	if d.Number == nil {
		return ""
	}
	return *d.Number
}

// Submit sends a stock request to the supplying branch.
func (s *Service) Submit(ctx context.Context, id uuid.UUID) (Document, error) {
	return s.transition(ctx, id, permissions.StockDocManage, ownBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocRequest {
			return apperr.Conflict("INVALID_ACTION", "Only stock requests are submitted.")
		}
		if d.Status != "draft" {
			return errStatus(d, "submitted")
		}
		if err := needLines(d); err != nil {
			return err
		}
		if err := activeBranches(ctx, tx, d.Branch.ID, otherBranch(d)); err != nil {
			return err
		}
		number, err := allocate(ctx, tx, d)
		if err != nil {
			return err
		}
		return s.finish(ctx, tx, d, "submitted", number, "stock_document.submitted")
	})
}

// Cancel withdraws a submitted request (by the requesting branch).
func (s *Service) Cancel(ctx context.Context, id uuid.UUID) (Document, error) {
	return s.transition(ctx, id, permissions.StockDocManage, ownBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocRequest {
			return apperr.Conflict("INVALID_ACTION", "Only stock requests are cancelled. Delete a draft instead.")
		}
		if d.Status != "submitted" {
			return errStatus(d, "cancelled")
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = 'cancelled', version = version + 1 WHERE id = $1`,
			d.ID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "stock_document.cancelled", "stock_document", d.ID, nil,
			auditView(d, "cancelled", derefNumber(d)))
	})
}

// Reject declines a submitted request (by the supplying branch).
func (s *Service) Reject(ctx context.Context, id uuid.UUID, in DecisionInput) (Document, error) {
	return s.transition(ctx, id, permissions.StockDocPost, otherBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocRequest {
			return apperr.Conflict("INVALID_ACTION", "Only stock requests are rejected.")
		}
		if d.Status != "submitted" {
			return errStatus(d, "rejected")
		}
		reason := strings.TrimSpace(in.Reason)
		if n := len([]rune(reason)); n < 1 || n > 500 {
			return rowops.FieldErr("reason", "Say why (up to 500 characters).")
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = 'rejected', decision_note = $2, decided_by = $3,
			decided_at = now(), version = version + 1 WHERE id = $1`, d.ID, reason, tc(ctx).UserID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "stock_document.rejected", "stock_document", d.ID, nil,
			map[string]any{"number": derefNumber(d), "reason": reason})
	})
}

// Fulfil answers a submitted request by drafting a transfer from the
// supplying branch with the requested lines. The supplier can edit the
// draft (send less, for example) before dispatching it.
func (s *Service) Fulfil(ctx context.Context, id uuid.UUID) (Document, error) {
	var transferID uuid.UUID
	_, err := s.transition(ctx, id, permissions.StockDocPost, otherBranch, func(tx pgx.Tx, d Document) error {
		if d.Type != DocRequest {
			return apperr.Conflict("INVALID_ACTION", "Only stock requests are fulfilled.")
		}
		if d.Status != "submitted" {
			return errStatus(d, "fulfilled")
		}
		supplier, err := loadBranch(ctx, tx, otherBranch(d), "to_branch_id")
		if err != nil {
			return err
		}
		if supplier.Archived {
			return apperr.Conflict("BRANCH_ARCHIVED", fmt.Sprintf("Branch %s is archived.", supplier.Name))
		}
		today, err := branchToday(ctx, tx, supplier.ID)
		if err != nil {
			return err
		}
		t := tc(ctx)
		transferID = uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO stock_documents (id, tenant_id, type, business_entity_id, branch_id,
			to_branch_id, document_date, notes, request_id, created_by)
			VALUES ($1, $2, 'transfer', $3, $4, $5, $6, $7, $8, $9)`,
			transferID, t.TenantID, supplier.EntityID, supplier.ID, d.Branch.ID, today,
			fmt.Sprintf("For stock request %s.", derefNumber(d)), d.ID, t.UserID); err != nil {
			return err
		}
		lines := make([]cleanLine, 0, len(d.Lines))
		for _, l := range d.Lines {
			q, err := lineQty(l)
			if err != nil {
				return err
			}
			lines = append(lines, cleanLine{variantID: l.Variant.ID, qty: q, direction: "out", note: l.Note})
		}
		if err := saveLines(ctx, tx, transferID, lines); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = 'fulfilled', decided_by = $2, decided_at = now(),
			version = version + 1 WHERE id = $1`, d.ID, t.UserID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "stock_document.fulfilled", "stock_document", d.ID, nil,
			map[string]any{"number": derefNumber(d), "transfer_id": transferID})
	})
	if err != nil {
		return Document{}, err
	}
	return s.Document(ctx, transferID)
}
