package orders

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
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// SendQuotationInput sends a draft quotation to the customer and allocates its
// QT number. ExpectedTotal, when sent, guards against price drift since save.
type SendQuotationInput struct {
	ExpectedTotal *string `json:"expected_total"`
	Version       *int    `json:"version"`
}

// ConvertQuotationInput converts an approved, non-expired quotation into a
// draft bulk order keeping the quoted price snapshots (R4).
type ConvertQuotationInput struct {
	OrderTypeID     uuid.UUID  `json:"order_type_id"`
	ShipToAddressID *uuid.UUID `json:"ship_to_address_id"`
	RequiredByAt    *time.Time `json:"required_by_at"`
	Notes           *string    `json:"notes"`
	Version         *int       `json:"version"`
}

func lockQuotationForChange(ctx context.Context, tx pgx.Tx, id uuid.UUID, perm string, version *int) (Quotation, error) {
	if version == nil {
		return Quotation{}, rowops.FieldErr("version", "Send the version you saw.")
	}
	q, err := loadQuotation(ctx, tx, id, true)
	if err != nil {
		return q, err
	}
	if !canViewQuotation(ctx, q) {
		return q, errQuotationNotFound()
	}
	if !allowedIn(ctx, perm, q.Branch.ID) {
		return q, errForbidden("You can't do this to quotations in this branch.")
	}
	if q.Version != *version {
		return q, rowops.ErrVersion()
	}
	return q, nil
}

// finaliseDraftQuotation validates a draft quotation, re-prices non-manual
// lines at today's date, allocates its QT number, and saves the frozen prices.
func (s *Service) finaliseDraftQuotation(ctx context.Context, tx pgx.Tx, before Quotation, expected *decimal.Decimal) (string, error) {
	if err := checkBranch(ctx, tx, before.Branch.ID); err != nil {
		return "", err
	}
	if before.Customer == nil && strings.TrimSpace(before.CustomerName) == "" {
		return "", rowops.FieldErr("customer_name", "Enter who the quotation is for.")
	}
	st := existingQuotationState(before)
	vf := httpx.FieldErrors{}
	parsed := validateBody(&st, false, vf)
	if err := vf.Err(); err != nil {
		return "", err
	}
	priced, err := s.priceCartLines(ctx, tx, st.branchID, st.customerID, nil, parsed, quotationSnapshots(before.Lines), false, nil)
	if err != nil {
		return "", err
	}
	if expected != nil && !expected.Equal(priced.Total) {
		return "", apperr.Conflict("PRICE_CHANGED", "Prices have changed since you last saw this quotation. Check the new total.").
			WithDetails(map[string]any{"expected_total": money.Format(*expected), "grand_total": money.Format(priced.Total)})
	}
	vu, err := time.Parse(dateLayout, before.ValidUntil)
	if err != nil {
		return "", err
	}
	if vu.Before(priced.BranchToday) {
		return "", rowops.FieldErr("valid_until", "Choose today or a future date before sending.")
	}
	if err := writeQuotation(ctx, tx, before.ID, false, st, parsed, priced, vu, &before); err != nil {
		return "", err
	}
	t := rowops.Tenancy(ctx)
	return numbering.Next(ctx, tx, t.TenantID, priced.BusinessEntityID, numbering.Quotation, priced.BranchToday)
}

// SendQuotation marks a draft quotation as sent, allocating its QT number and
// locking its prices (R4).
func (s *Service) SendQuotation(ctx context.Context, id uuid.UUID, in SendQuotationInput) (Quotation, error) {
	var expected *decimal.Decimal
	if in.ExpectedTotal != nil {
		d, err := money.Parse(*in.ExpectedTotal, cashSpec)
		if err != nil {
			return Quotation{}, rowops.FieldErr("expected_total", err.Error())
		}
		expected = &d
	}
	var out Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockQuotationForChange(ctx, tx, id, permissions.QuotationManage, in.Version)
		if err != nil {
			return err
		}
		if before.Status != QStatusDraft {
			return errQuotationStatus(before, "sent")
		}
		number, err := s.finaliseDraftQuotation(ctx, tx, before, expected)
		if err != nil {
			return err
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE quotations SET status = 'sent', number = $2, sent_by = $3,
				sent_at = now() WHERE id = $1`, id, number, t.UserID); err != nil {
			return err
		}
		from := QStatusDraft
		if err := recordQuotationStatus(ctx, tx, id, &from, QStatusSent, ""); err != nil {
			return err
		}
		if out, err = loadQuotation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "quotation.sent", "quotation", id,
			map[string]any{"status": QStatusDraft, "grand_total": before.GrandTotal},
			map[string]any{"status": QStatusSent, "number": number, "grand_total": out.GrandTotal})
	})
	return out, err
}

// ApproveQuotation marks a sent (or draft) quotation as approved.
func (s *Service) ApproveQuotation(ctx context.Context, id uuid.UUID, in TransitionInput) (Quotation, error) {
	var out Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockQuotationForChange(ctx, tx, id, permissions.QuotationApprove, in.Version)
		if err != nil {
			return err
		}
		note := strings.TrimSpace(in.Reason)
		if len([]rune(note)) > 500 {
			return rowops.FieldErr("reason", "Use at most 500 characters.")
		}
		switch before.Status {
		case QStatusExpired:
			return errQuotationExpired()
		case QStatusDraft:
			number, err := s.finaliseDraftQuotation(ctx, tx, before, nil)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE quotations SET number = $2 WHERE id = $1`, id, number); err != nil {
				return err
			}
		case QStatusSent:
			today, err := branchToday(ctx, tx, before.Branch.ID)
			if err != nil {
				return err
			}
			vu, err := time.Parse(dateLayout, before.ValidUntil)
			if err != nil {
				return err
			}
			if today.After(vu) {
				return errQuotationExpired()
			}
		default:
			return errQuotationStatus(before, "approved")
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE quotations SET status = 'approved', decided_by = $2, decided_at = now(),
				decision_note = $3, version = version + 1 WHERE id = $1`, id, t.UserID, note); err != nil {
			return err
		}
		prev := before.Status
		if err := recordQuotationStatus(ctx, tx, id, &prev, QStatusApproved, note); err != nil {
			return err
		}
		if out, err = loadQuotation(ctx, tx, id, false); err != nil {
			return err
		}
		after := map[string]any{"status": QStatusApproved, "number": out.Number}
		if note != "" {
			after["reason"] = note
		}
		return rowops.Record(ctx, tx, "quotation.approved", "quotation", id, map[string]any{"status": prev}, after)
	})
	return out, err
}

// RejectQuotation marks a sent or approved quotation as rejected with a reason.
func (s *Service) RejectQuotation(ctx context.Context, id uuid.UUID, in TransitionInput) (Quotation, error) {
	var out Quotation
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := lockQuotationForChange(ctx, tx, id, permissions.QuotationApprove, in.Version)
		if err != nil {
			return err
		}
		if before.Status != QStatusSent && before.Status != QStatusApproved {
			return errQuotationStatus(before, "rejected")
		}
		reason := strings.TrimSpace(in.Reason)
		if reason == "" {
			return rowops.FieldErr("reason", "Say why the quotation is being rejected.")
		}
		if len([]rune(reason)) > 500 {
			return rowops.FieldErr("reason", "Use at most 500 characters.")
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE quotations SET status = 'rejected', decided_by = $2, decided_at = now(),
				decision_note = $3, version = version + 1 WHERE id = $1`, id, t.UserID, reason); err != nil {
			return err
		}
		prev := before.Status
		if err := recordQuotationStatus(ctx, tx, id, &prev, QStatusRejected, reason); err != nil {
			return err
		}
		if out, err = loadQuotation(ctx, tx, id, false); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "quotation.rejected", "quotation", id,
			map[string]any{"status": prev}, map[string]any{"status": QStatusRejected, "reason": reason})
	})
	return out, err
}

// ConvertQuotation turns a still-valid approved quotation into a draft bulk
// order, carrying forward the quotation's exact price snapshots (R4).
func (s *Service) ConvertQuotation(ctx context.Context, id uuid.UUID, in ConvertQuotationInput) (Order, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you saw.")
	}
	if in.OrderTypeID == uuid.Nil {
		f.Add("order_type_id", "Choose an order type.")
	}
	if in.Notes != nil && len([]rune(strings.TrimSpace(*in.Notes))) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	if err := f.Err(); err != nil {
		return Order{}, err
	}
	var out Order
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		q, err := lockQuotationForChange(ctx, tx, id, permissions.QuotationManage, in.Version)
		if err != nil {
			return err
		}
		if !allowedIn(ctx, permissions.OrderManage, q.Branch.ID) {
			return errForbidden("You can't create orders in this branch.")
		}
		if q.Status == QStatusExpired {
			return errQuotationExpired()
		}
		if q.Status != QStatusApproved {
			return errQuotationStatus(q, "converted")
		}
		today, err := branchToday(ctx, tx, q.Branch.ID)
		if err != nil {
			return err
		}
		vu, err := time.Parse(dateLayout, q.ValidUntil)
		if err != nil {
			return err
		}
		if today.After(vu) {
			return errQuotationExpired()
		}
		if err := checkBranch(ctx, tx, q.Branch.ID); err != nil {
			return err
		}
		ot, err := loadType(ctx, tx, in.OrderTypeID)
		if err != nil {
			return err
		}
		if !ot.Active {
			return rowops.FieldErr("order_type_id", "This order type is switched off.")
		}
		st := existingQuotationState(q)
		st.typeID = in.OrderTypeID
		st.requiredBy = in.RequiredByAt
		st.quotationID = &q.ID
		if in.Notes != nil {
			st.notes = strings.TrimSpace(*in.Notes)
		}
		if in.ShipToAddressID != nil {
			st.shipTo = nil
			st.shipToID = in.ShipToAddressID
		}
		if err := resolveParty(ctx, tx, &st); err != nil {
			return err
		}
		vf := httpx.FieldErrors{}
		parsed := validateState(&st, vf)
		if err := vf.Err(); err != nil {
			return err
		}
		// R4: keep every quoted line's price snapshot verbatim.
		priced, err := s.priceCartLines(ctx, tx, st.branchID, st.customerID, nil, parsed, quotationSnapshots(q.Lines), true, nil)
		if err != nil {
			return err
		}
		orderID := uuid.Must(uuid.NewV7())
		if err := writeOrder(ctx, tx, orderID, true, st, parsed, priced, nil); err != nil {
			return err
		}
		reason := "Converted from quotation."
		if q.Number != nil {
			reason = fmt.Sprintf("Converted from quotation %s.", *q.Number)
		}
		if err := recordStatus(ctx, tx, orderID, nil, StatusDraft, reason); err != nil {
			return err
		}
		t := rowops.Tenancy(ctx)
		if _, err := tx.Exec(ctx, `UPDATE quotations SET status = 'converted', converted_order_id = $2,
				converted_by = $3, converted_at = now(), version = version + 1 WHERE id = $1`,
			id, orderID, t.UserID); err != nil {
			return err
		}
		prev := q.Status
		if err := recordQuotationStatus(ctx, tx, id, &prev, QStatusConverted, ""); err != nil {
			return err
		}
		if out, err = loadOrder(ctx, tx, orderID, false); err != nil {
			return err
		}
		if err := rowops.Record(ctx, tx, "quotation.converted", "quotation", id,
			map[string]any{"status": prev}, map[string]any{"status": QStatusConverted, "order_id": orderID}); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "order.created", "order", orderID, nil, map[string]any{
			"branch_id": st.branchID, "customer_id": st.customerID, "quotation_id": id,
			"grand_total": out.GrandTotal, "lines": len(out.Lines),
		})
	})
	return out, err
}
