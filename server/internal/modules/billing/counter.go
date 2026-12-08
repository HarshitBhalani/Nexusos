package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// CounterStatuses in order: a sale moves forward only.
var CounterStatuses = []string{"preparing", "ready", "handed_over"}

// CounterTicket is a sale waiting at the counter.
type CounterTicket struct {
	InvoiceID     uuid.UUID `json:"invoice_id"`
	Number        string    `json:"number"`
	CustomerName  string    `json:"customer_name"`
	CounterStatus string    `json:"counter_status"`
	GrandTotal    string    `json:"grand_total"`
	Items         int       `json:"items"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// CounterBoard lists the branch's sales still being prepared or ready to
// collect, oldest first.
func (s *Service) CounterBoard(ctx context.Context, branchID uuid.UUID) ([]CounterTicket, error) {
	if !allowedIn(ctx, permissions.PosSell, branchID) {
		return nil, errBranchDenied()
	}
	out := []CounterTicket{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id, i.number, i.customer_name, i.counter_status, i.grand_total::text,
				(SELECT count(*) FROM invoice_items it WHERE it.invoice_id = i.id), i.created_at, i.counter_updated_at
			FROM invoices i
			WHERE i.branch_id = $1 AND i.counter_status IN ('preparing', 'ready')
			ORDER BY i.created_at, i.id`, branchID)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CounterTicket, error) {
			var c CounterTicket
			err := r.Scan(&c.InvoiceID, &c.Number, &c.CustomerName, &c.CounterStatus, &c.GrandTotal, &c.Items, &c.CreatedAt,
				&c.UpdatedAt)
			c.GrandTotal = money.FormatDB(c.GrandTotal)
			return c, err
		})
		return err
	})
	return out, err
}

// SetCounterStatus moves a sale on the counter board: preparing → ready →
// handed_over (skipping ready is allowed).
func (s *Service) SetCounterStatus(ctx context.Context, invoiceID uuid.UUID, status string) (CounterTicket, error) {
	rank := map[string]int{"preparing": 0, "ready": 1, "handed_over": 2}
	next, ok := rank[status]
	if !ok || next == 0 {
		return CounterTicket{}, rowops.FieldErr("counter_status", "Use ready or handed_over.")
	}
	var out CounterTicket
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var (
			branchID uuid.UUID
			current  *string
		)
		err := tx.QueryRow(ctx, `SELECT branch_id, counter_status FROM invoices WHERE id = $1 FOR UPDATE`, invoiceID).
			Scan(&branchID, &current)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !allowedIn(ctx, permissions.PosSell, branchID)) {
			return errInvoiceNotFound()
		}
		if err != nil {
			return err
		}
		if current == nil {
			return apperr.Conflict("INVALID_TRANSITION", "This sale isn't on the counter board.")
		}
		if rank[*current] >= next {
			return apperr.Conflict("INVALID_TRANSITION", "This sale is already "+*current+".")
		}
		if _, err := tx.Exec(ctx, `UPDATE invoices SET counter_status = $2, counter_updated_at = now() WHERE id = $1`,
			invoiceID, status); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `SELECT i.id, i.number, i.customer_name, i.counter_status, i.grand_total::text,
				(SELECT count(*) FROM invoice_items it WHERE it.invoice_id = i.id), i.created_at, i.counter_updated_at
			FROM invoices i WHERE i.id = $1`, invoiceID).Scan(&out.InvoiceID, &out.Number, &out.CustomerName,
			&out.CounterStatus, &out.GrandTotal, &out.Items, &out.CreatedAt, &out.UpdatedAt)
		out.GrandTotal = money.FormatDB(out.GrandTotal)
		return err
	})
	return out, err
}
