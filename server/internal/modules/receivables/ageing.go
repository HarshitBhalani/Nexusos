package receivables

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

type AgeingBuckets struct {
	Current    string `json:"current"`
	Days1To30  string `json:"days_1_30"`
	Days31To60 string `json:"days_31_60"`
	Days61To90 string `json:"days_61_90"`
	Days90Plus string `json:"days_90_plus"`
	TotalDue   string `json:"total_due"`
}

type CustomerAgeingRow struct {
	Customer     Ref  `json:"customer"`
	Group        *Ref `json:"group,omitempty"`
	InvoiceCount int  `json:"invoice_count"`
	AgeingBuckets
	OpeningBalance      string `json:"opening_balance"`
	UnallocatedPayments string `json:"unallocated_payments"`
	Outstanding         string `json:"outstanding"`
}

type AgeingReport struct {
	AsOf      string              `json:"as_of"`
	Totals    AgeingBuckets       `json:"totals"`
	Customers []CustomerAgeingRow `json:"customers"`
}

type AgeingInvoice struct {
	ID          uuid.UUID `json:"id"`
	Number      string    `json:"number"`
	Branch      Ref       `json:"branch"`
	InvoiceDate string    `json:"invoice_date"`
	DueDate     *string   `json:"due_date"`
	DaysPastDue int       `json:"days_past_due"`
	Bucket      string    `json:"bucket"`
	GrandTotal  string    `json:"grand_total"`
	AmountDue   string    `json:"amount_due"`
}

type CustomerAgeing struct {
	AsOf     string            `json:"as_of"`
	Summary  CustomerAgeingRow `json:"summary"`
	Invoices []AgeingInvoice   `json:"invoices"`
}

var AgeingListSpec = listq.Spec{
	Sorts: map[string]string{
		"name":         "customer_name",
		"outstanding":  "outstanding_num",
		"total_due":    "total_due_num",
		"overdue":      "overdue_num",
		"days_90_plus": "days_90_plus_num",
	},
	DefaultSort: "-outstanding",
	IDColumn:    "customer_id",
}

type AgeingFilter struct {
	AsOf        *time.Time
	BranchID    *uuid.UUID
	GroupID     *uuid.UUID
	OnlyOverdue bool
}

func formatBuckets(b *AgeingBuckets) {
	b.Current = money.FormatDB(b.Current)
	b.Days1To30 = money.FormatDB(b.Days1To30)
	b.Days31To60 = money.FormatDB(b.Days31To60)
	b.Days61To90 = money.FormatDB(b.Days61To90)
	b.Days90Plus = money.FormatDB(b.Days90Plus)
	b.TotalDue = money.FormatDB(b.TotalDue)
}

func tenantToday(ctx context.Context, tx pgx.Tx) (time.Time, error) {
	var today time.Time
	err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM tenants WHERE id = app_current_tenant()`).
		Scan(&today)
	return today, err
}

// resolveAsOf defaults as_of to today. Ageing is computed from current
// balances (allocations are not kept historically), so it can project a
// future date but can't reconstruct a past one: a past as_of is refused
// rather than answered with today's figures.
func resolveAsOf(ctx context.Context, tx pgx.Tx, asOf *time.Time) (*time.Time, error) {
	today, err := tenantToday(ctx, tx)
	if err != nil {
		return nil, err
	}
	if asOf == nil {
		return &today, nil
	}
	if asOf.Before(today) {
		return nil, httpx.FieldErrors{"as_of": "Ageing uses current balances, so as_of can't be before today."}.Err()
	}
	return asOf, nil
}

func ageingCTE(branchID *uuid.UUID, asOfIdx int) (string, []any) {
	args := []any{}
	branchCondInv := ""
	branchCondPay := ""
	if branchID != nil {
		args = append(args, *branchID)
		branchCondInv = " AND i.branch_id = $2"
		branchCondPay = " AND p.branch_id = $2"
	}
	_ = asOfIdx
	cte := `WITH inv_open AS (
		SELECT i.customer_id,
		       count(*)::int AS invoice_count,
		       SUM(CASE WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) <= 0 THEN (i.grand_total - i.amount_paid - i.amount_credited) ELSE 0 END) AS curr,
		       SUM(CASE WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) BETWEEN 1 AND 30 THEN (i.grand_total - i.amount_paid - i.amount_credited) ELSE 0 END) AS d1_30,
		       SUM(CASE WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) BETWEEN 31 AND 60 THEN (i.grand_total - i.amount_paid - i.amount_credited) ELSE 0 END) AS d31_60,
		       SUM(CASE WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) BETWEEN 61 AND 90 THEN (i.grand_total - i.amount_paid - i.amount_credited) ELSE 0 END) AS d61_90,
		       SUM(CASE WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) > 90 THEN (i.grand_total - i.amount_paid - i.amount_credited) ELSE 0 END) AS d90p,
		       SUM(i.grand_total - i.amount_paid - i.amount_credited) AS total_due
		FROM invoices i
		WHERE i.status = 'finalised'
		  AND i.payment_status <> 'paid'
		  AND i.customer_id IS NOT NULL
		  AND (i.grand_total - i.amount_paid - i.amount_credited) > 0` + branchCondInv + `
		GROUP BY i.customer_id
	),
	unalloc AS (
		SELECT p.customer_id, COALESCE(SUM(p.unallocated_amount), 0) AS amt
		FROM payments p
		WHERE p.status <> 'cancelled' AND p.unallocated_amount > 0 AND p.customer_id IS NOT NULL` + branchCondPay + `
		GROUP BY p.customer_id
	),
	base AS (
		SELECT c.id AS customer_id,
		       c.name AS customer_name,
		       g.id AS group_id,
		       g.name AS group_name,
		       COALESCE(io.invoice_count, 0) AS invoice_count,
		       COALESCE(io.curr, 0) AS curr_num,
		       COALESCE(io.d1_30, 0) AS d1_30_num,
		       COALESCE(io.d31_60, 0) AS d31_60_num,
		       COALESCE(io.d61_90, 0) AS d61_90_num,
		       COALESCE(io.d90p, 0) AS days_90_plus_num,
		       COALESCE(io.d1_30, 0) + COALESCE(io.d31_60, 0) + COALESCE(io.d61_90, 0) + COALESCE(io.d90p, 0) AS overdue_num,
		       COALESCE(io.total_due, 0) AS total_due_num,
		       c.opening_balance AS opening_num,
		       COALESCE(u.amt, 0) AS unalloc_num,
		       (c.opening_balance + COALESCE(cb.balance, 0)) AS outstanding_num
		FROM customers c
		LEFT JOIN customer_groups g ON g.id = c.group_id
		LEFT JOIN customer_balances cb ON cb.customer_id = c.id
		LEFT JOIN inv_open io ON io.customer_id = c.id
		LEFT JOIN unalloc u ON u.customer_id = c.id
	)`
	return cte, args
}

// Ageing returns tenant-wide (or branch/group-filtered) AR ageing buckets per customer and overall totals.
func (s *Service) Ageing(ctx context.Context, p listq.Params, f AgeingFilter) (AgeingReport, listq.Meta, error) {
	var (
		out   AgeingReport
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		asOf, err := resolveAsOf(ctx, tx, f.AsOf)
		if err != nil {
			return err
		}
		out.AsOf = asOf.Format(dateLayout)
		out.Customers = []CustomerAgeingRow{}

		cte, baseArgs := ageingCTE(f.BranchID, 1)
		var w listq.Where
		// Re-seed $N placeholder offset so baseArgs ($1 = asOf, optional $2 = branchID) match w.Args().
		for _, a := range baseArgs {
			_ = w.Arg(a)
		}
		// Ensure $1 is asOf at index 0.
		w = listq.Where{}
		_ = w.Arg(*asOf)
		for _, a := range baseArgs {
			_ = w.Arg(a)
		}
		// Clear base args from w.conds by using a clean Where seeded with prefix placeholders:
		prefixCount := 1 + len(baseArgs)

		var cond listq.Where
		if f.BranchID != nil {
			cond.Add("(invoice_count > 0 OR unalloc_num > 0)")
		} else {
			cond.Add("(invoice_count > 0 OR unalloc_num > 0 OR outstanding_num <> 0)")
		}
		if f.GroupID != nil {
			cond.Add("group_id = ?", *f.GroupID)
		}
		if f.OnlyOverdue {
			cond.Add("overdue_num > 0")
		}
		if p.Q != "" {
			like := listq.LikePattern(p.Q)
			cond.Add("customer_name ILIKE ?", like)
		}

		// Shift cond placeholders by prefixCount since $1 is asOf (and $2 if BranchID is set).
		_ = w
		allArgs := append([]any{*asOf}, baseArgs...)
		whereSQL, shiftedArgs := shiftWhere(cond, prefixCount)
		allArgs = append(allArgs, shiftedArgs...)

		if err := tx.QueryRow(ctx, cte+`
			SELECT count(*),
			       COALESCE(SUM(curr_num), 0)::text,
			       COALESCE(SUM(d1_30_num), 0)::text,
			       COALESCE(SUM(d31_60_num), 0)::text,
			       COALESCE(SUM(d61_90_num), 0)::text,
			       COALESCE(SUM(days_90_plus_num), 0)::text,
			       COALESCE(SUM(total_due_num), 0)::text
			FROM base `+whereSQL, allArgs...).
			Scan(&total, &out.Totals.Current, &out.Totals.Days1To30, &out.Totals.Days31To60,
				&out.Totals.Days61To90, &out.Totals.Days90Plus, &out.Totals.TotalDue); err != nil {
			return err
		}
		formatBuckets(&out.Totals)

		limitIdx := len(allArgs) + 1
		offsetIdx := len(allArgs) + 2
		pageArgs := append(append([]any{}, allArgs...), p.Limit(), p.Offset())
		rows, err := tx.Query(ctx, cte+`
			SELECT customer_id, customer_name, group_id, group_name, invoice_count,
			       curr_num::text, d1_30_num::text, d31_60_num::text, d61_90_num::text, days_90_plus_num::text,
			       total_due_num::text, opening_num::text, unalloc_num::text, outstanding_num::text
			FROM base `+whereSQL+
			` ORDER BY `+p.OrderBy()+
			` LIMIT $`+itoa(limitIdx)+` OFFSET $`+itoa(offsetIdx), pageArgs...)
		if err != nil {
			return err
		}
		out.Customers, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CustomerAgeingRow, error) {
			var (
				row   CustomerAgeingRow
				gid   *uuid.UUID
				gname *string
			)
			err := r.Scan(&row.Customer.ID, &row.Customer.Name, &gid, &gname, &row.InvoiceCount,
				&row.Current, &row.Days1To30, &row.Days31To60, &row.Days61To90, &row.Days90Plus,
				&row.TotalDue, &row.OpeningBalance, &row.UnallocatedPayments, &row.Outstanding)
			if err != nil {
				return row, err
			}
			if gid != nil && gname != nil {
				row.Group = &Ref{ID: *gid, Name: *gname}
			}
			formatBuckets(&row.AgeingBuckets)
			row.OpeningBalance = money.FormatDB(row.OpeningBalance)
			row.UnallocatedPayments = money.FormatDB(row.UnallocatedPayments)
			row.Outstanding = money.FormatDB(row.Outstanding)
			return row, nil
		})
		return err
	})
	return out, p.Meta(total), err
}

// CustomerAgeingOf returns one customer's ageing bucket summary and open invoices
// ordered by days past due descending.
func (s *Service) CustomerAgeingOf(ctx context.Context, customerID uuid.UUID, asOf *time.Time, branchID *uuid.UUID) (CustomerAgeing, error) {
	var out CustomerAgeing
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		asOf, err := resolveAsOf(ctx, tx, asOf)
		if err != nil {
			return err
		}
		out.AsOf = asOf.Format(dateLayout)
		out.Invoices = []AgeingInvoice{}

		cte, baseArgs := ageingCTE(branchID, 1)
		args := append([]any{*asOf}, baseArgs...)
		custIdx := len(args) + 1
		args = append(args, customerID)

		var (
			gid   *uuid.UUID
			gname *string
		)
		err = tx.QueryRow(ctx, cte+`
			SELECT customer_id, customer_name, group_id, group_name, invoice_count,
			       curr_num::text, d1_30_num::text, d31_60_num::text, d61_90_num::text, days_90_plus_num::text,
			       total_due_num::text, opening_num::text, unalloc_num::text, outstanding_num::text
			FROM base WHERE customer_id = $`+itoa(custIdx), args...).
			Scan(&out.Summary.Customer.ID, &out.Summary.Customer.Name, &gid, &gname, &out.Summary.InvoiceCount,
				&out.Summary.Current, &out.Summary.Days1To30, &out.Summary.Days31To60, &out.Summary.Days61To90,
				&out.Summary.Days90Plus, &out.Summary.TotalDue, &out.Summary.OpeningBalance,
				&out.Summary.UnallocatedPayments, &out.Summary.Outstanding)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Customer not found.")
		}
		if err != nil {
			return err
		}
		if gid != nil && gname != nil {
			out.Summary.Group = &Ref{ID: *gid, Name: *gname}
		}
		formatBuckets(&out.Summary.AgeingBuckets)
		out.Summary.OpeningBalance = money.FormatDB(out.Summary.OpeningBalance)
		out.Summary.UnallocatedPayments = money.FormatDB(out.Summary.UnallocatedPayments)
		out.Summary.Outstanding = money.FormatDB(out.Summary.Outstanding)

		invArgs := []any{*asOf, customerID}
		branchCond := ""
		if branchID != nil {
			branchCond = " AND i.branch_id = $3"
			invArgs = append(invArgs, *branchID)
		}
		rows, err := tx.Query(ctx, `
			SELECT i.id, COALESCE(i.number, ''), b.id, b.name, i.invoice_date, i.due_date,
			       ($1::date - COALESCE(i.due_date, i.invoice_date))::int AS days_past_due,
			       CASE
			         WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) <= 0 THEN 'current'
			         WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) <= 30 THEN 'days_1_30'
			         WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) <= 60 THEN 'days_31_60'
			         WHEN ($1::date - COALESCE(i.due_date, i.invoice_date)) <= 90 THEN 'days_61_90'
			         ELSE 'days_90_plus'
			       END AS bucket,
			       i.grand_total::text,
			       (i.grand_total - i.amount_paid - i.amount_credited)::text
			FROM invoices i
			JOIN branches b ON b.id = i.branch_id
			WHERE i.customer_id = $2
			  AND i.status = 'finalised'
			  AND i.payment_status <> 'paid'
			  AND (i.grand_total - i.amount_paid - i.amount_credited) > 0`+branchCond+`
			ORDER BY days_past_due DESC, i.invoice_date ASC, i.id ASC
			LIMIT 500`, invArgs...)
		if err != nil {
			return err
		}
		out.Invoices, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (AgeingInvoice, error) {
			var (
				inv     AgeingInvoice
				invDate time.Time
				dueDate *time.Time
			)
			err := r.Scan(&inv.ID, &inv.Number, &inv.Branch.ID, &inv.Branch.Name, &invDate, &dueDate,
				&inv.DaysPastDue, &inv.Bucket, &inv.GrandTotal, &inv.AmountDue)
			inv.InvoiceDate = invDate.Format(dateLayout)
			if dueDate != nil {
				s := dueDate.Format(dateLayout)
				inv.DueDate = &s
			}
			inv.GrandTotal = money.FormatDB(inv.GrandTotal)
			inv.AmountDue = money.FormatDB(inv.AmountDue)
			return inv, err
		})
		return err
	})
	return out, err
}

func (h *Handler) ageing(w http.ResponseWriter, r *http.Request) {
	p, err := listq.Parse(r, AgeingListSpec)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	fl := listq.NewFilters(r)
	f := AgeingFilter{
		BranchID:    fl.UUID("branch_id"),
		GroupID:     fl.UUID("group_id"),
		OnlyOverdue: fl.Bool("only_overdue", false),
	}
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	bad := httpx.FieldErrors{}
	f.AsOf = dateParam(r, "as_of", bad)
	if err := bad.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	rep, meta, err := h.svc.Ageing(r.Context(), p, f)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSONWithMeta(w, http.StatusOK, rep, meta)
}

func (h *Handler) customerAgeing(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Customer not found."))
		return
	}
	fl := listq.NewFilters(r)
	branchID := fl.UUID("branch_id")
	if err := fl.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	bad := httpx.FieldErrors{}
	asOf := dateParam(r, "as_of", bad)
	if err := bad.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.CustomerAgeingOf(r.Context(), id, asOf, branchID)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// shiftWhere replaces $1..$k placeholders inside w.SQL() when prefixCount
// positional parameters precede the Where arguments.
func shiftWhere(w listq.Where, prefixCount int) (string, []any) {
	args := w.Args()
	if len(args) == 0 {
		return w.SQL(), nil
	}
	// Replace from highest index down to avoid $1 matching $10.
	sql := w.SQL()
	for idx := len(args); idx >= 1; idx-- {
		oldTok := "$" + itoa(idx)
		newTok := "$" + itoa(idx+prefixCount)
		sql = replaceAllToken(sql, oldTok, newTok)
	}
	return sql, args
}

func replaceAllToken(s, oldTok, newTok string) string {
	var b []byte
	for i := 0; i < len(s); {
		if i+len(oldTok) <= len(s) && s[i:i+len(oldTok)] == oldTok {
			// Ensure next char is not a digit.
			nextIdx := i + len(oldTok)
			if nextIdx == len(s) || s[nextIdx] < '0' || s[nextIdx] > '9' {
				b = append(b, newTok...)
				i = nextIdx
				continue
			}
		}
		b = append(b, s[i])
		i++
	}
	return string(b)
}
