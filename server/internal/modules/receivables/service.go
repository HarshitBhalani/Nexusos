package receivables

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/respond"
)

const (
	dateLayout = time.DateOnly
	// maxStatementEntries bounds one statement; ask for a shorter period beyond it.
	maxStatementEntries = 2000
)

type Service struct {
	tx *database.TxManager
}

func NewService(tx *database.TxManager) *Service { return &Service{tx: tx} }

type Ref struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type GroupCredit struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	CreditLimit     *string   `json:"credit_limit"`
	CreditDays      *int      `json:"credit_days"`
	Outstanding     string    `json:"outstanding"`
	AvailableCredit *string   `json:"available_credit"`
}

type InvoiceSummary struct {
	Count     int    `json:"count"`
	AmountDue string `json:"amount_due"`
}

// AccountSummary is a customer's balance and credit position.
type AccountSummary struct {
	Customer       Ref    `json:"customer"`
	OpeningBalance string `json:"opening_balance"`
	// Outstanding = opening balance + ledger; negative means an advance held.
	Outstanding     string         `json:"outstanding"`
	CreditLimit     *string        `json:"credit_limit"`
	CreditDays      *int           `json:"credit_days"`
	AvailableCredit *string        `json:"available_credit"`
	Group           *GroupCredit   `json:"group"`
	OpenInvoices    InvoiceSummary `json:"open_invoices"`
	OverdueInvoices InvoiceSummary `json:"overdue_invoices"`
}

func available(limit *decimal.Decimal, outstanding decimal.Decimal) *string {
	if limit == nil {
		return nil
	}
	a := limit.Sub(outstanding)
	if a.IsNegative() {
		a = decimal.Zero
	}
	s := money.Format(a)
	return &s
}

func fmtPtr(d *decimal.Decimal) *string {
	if d == nil {
		return nil
	}
	s := money.Format(*d)
	return &s
}

// Account returns the customer's balance, credit and open invoices. It reads
// without locking; the figures are as of the transaction.
func (s *Service) Account(ctx context.Context, customerID uuid.UUID) (AccountSummary, error) {
	var out AccountSummary
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		a, opening, err := readAccount(ctx, tx, customerID)
		if err != nil {
			return err
		}
		out = AccountSummary{
			Customer: Ref{ID: a.CustomerID, Name: a.Name}, OpeningBalance: money.Format(opening),
			Outstanding: money.Format(a.Outstanding), CreditLimit: fmtPtr(a.CreditLimit), CreditDays: a.CreditDays,
			AvailableCredit: available(a.CreditLimit, a.Outstanding),
		}
		if a.GroupID != nil {
			out.Group = &GroupCredit{ID: *a.GroupID, Name: a.GroupName, CreditLimit: fmtPtr(a.GroupCreditLimit),
				CreditDays: a.GroupCreditDays, Outstanding: money.Format(a.GroupOutstanding),
				AvailableCredit: available(a.GroupCreditLimit, a.GroupOutstanding)}
		}
		var openDue, overdueDue string
		err = tx.QueryRow(ctx, `
			SELECT count(*), COALESCE(SUM(i.grand_total - i.amount_paid - i.amount_credited), 0)::text,
			       count(*) FILTER (WHERE i.due_date < (now() AT TIME ZONE b.timezone)::date),
			       COALESCE(SUM(i.grand_total - i.amount_paid - i.amount_credited) FILTER (WHERE i.due_date < (now() AT TIME ZONE b.timezone)::date), 0)::text
			FROM invoices i JOIN branches b ON b.id = i.branch_id
			WHERE i.customer_id = $1 AND i.status = 'finalised' AND i.payment_status <> 'paid'`, customerID).
			Scan(&out.OpenInvoices.Count, &openDue, &out.OverdueInvoices.Count, &overdueDue)
		out.OpenInvoices.AmountDue, out.OverdueInvoices.AmountDue = money.FormatDB(openDue), money.FormatDB(overdueDue)
		return err
	})
	return out, err
}

// readAccount is Lock without the locks, for reads.
func readAccount(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) (Account, decimal.Decimal, error) {
	a := Account{CustomerID: customerID}
	var (
		opening, balance string
		limit            *string
		days             *int16
	)
	err := tx.QueryRow(ctx, `SELECT c.name, c.status, c.approval_status, c.archived_at IS NOT NULL, c.opening_balance::text,
			COALESCE(b.balance, 0)::text, c.credit_limit::text, c.credit_days, c.group_id
		FROM customers c LEFT JOIN customer_balances b ON b.customer_id = c.id WHERE c.id = $1`, customerID).
		Scan(&a.Name, &a.Status, &a.ApprovalStatus, &a.Archived, &opening, &balance, &limit, &days, &a.GroupID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, decimal.Zero, apperr.NotFound("Customer not found.")
	}
	if err != nil {
		return a, decimal.Zero, err
	}
	open := decimal.RequireFromString(opening)
	a.Outstanding = open.Add(decimal.RequireFromString(balance))
	a.CreditLimit, a.CreditDays = decPtr(limit), intPtr(days)
	if a.GroupID != nil {
		var glimit *string
		var gdays *int16
		var sum string
		if err := tx.QueryRow(ctx, `SELECT g.name, g.credit_limit::text, g.credit_days,
				(SELECT COALESCE(SUM(c.opening_balance + COALESCE(b.balance, 0)), 0)::text
				 FROM customers c LEFT JOIN customer_balances b ON b.customer_id = c.id WHERE c.group_id = g.id)
			FROM customer_groups g WHERE g.id = $1`, *a.GroupID).Scan(&a.GroupName, &glimit, &gdays, &sum); err != nil {
			return a, open, err
		}
		a.GroupCreditLimit, a.GroupCreditDays = decPtr(glimit), intPtr(gdays)
		a.GroupOutstanding = decimal.RequireFromString(sum)
	}
	return a, open, nil
}

type LedgerLine struct {
	ID        uuid.UUID `json:"id"`
	EntryDate string    `json:"entry_date"`
	DocType   string    `json:"doc_type"`
	DocID     uuid.UUID `json:"doc_id"`
	DocNumber string    `json:"doc_number"`
	Branch    Ref       `json:"branch"`
	Debit     string    `json:"debit"`
	Credit    string    `json:"credit"`
	// Balance is the running balance after this entry.
	Balance string `json:"balance"`
}

// Statement is the customer's ledger over a period with running balances.
type Statement struct {
	Customer       Ref          `json:"customer"`
	From           string       `json:"from"`
	To             string       `json:"to"`
	OpeningBalance string       `json:"opening_balance"`
	Entries        []LedgerLine `json:"entries"`
	TotalDebit     string       `json:"total_debit"`
	TotalCredit    string       `json:"total_credit"`
	ClosingBalance string       `json:"closing_balance"`
}

// Ledger returns the statement between from and to (inclusive). The opening
// balance is the customer's opening balance plus every entry before from.
func (s *Service) Ledger(ctx context.Context, customerID uuid.UUID, from, to *time.Time) (Statement, error) {
	var st Statement
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var name, opening string
		err := tx.QueryRow(ctx, `SELECT name, opening_balance::text FROM customers WHERE id = $1`, customerID).Scan(&name, &opening)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Customer not found.")
		}
		if err != nil {
			return err
		}
		if to == nil {
			var today time.Time
			if err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM tenants WHERE id = app_current_tenant()`).
				Scan(&today); err != nil {
				return err
			}
			to = &today
		}
		if from == nil {
			f := to.AddDate(0, 0, -30)
			from = &f
		}
		if from.After(*to) {
			return rowFieldErr("from", "Choose a start on or before the end.")
		}
		st = Statement{Customer: Ref{ID: customerID, Name: name}, From: from.Format(dateLayout), To: to.Format(dateLayout),
			Entries: []LedgerLine{}}

		var before string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(debit - credit), 0)::text FROM ledger_entries
			WHERE customer_id = $1 AND entry_date < $2`, customerID, *from).Scan(&before); err != nil {
			return err
		}
		running := decimal.RequireFromString(opening).Add(decimal.RequireFromString(before))
		st.OpeningBalance = money.Format(running)

		rows, err := tx.Query(ctx, `SELECT e.id, e.entry_date, e.doc_type, e.doc_id, e.doc_number, b.id, b.name,
				e.debit::text, e.credit::text
			FROM ledger_entries e JOIN branches b ON b.id = e.branch_id
			WHERE e.customer_id = $1 AND e.entry_date BETWEEN $2 AND $3
			ORDER BY e.entry_date, e.created_at, e.id
			LIMIT $4`, customerID, *from, *to, maxStatementEntries+1)
		if err != nil {
			return err
		}
		debits, credits := decimal.Zero, decimal.Zero
		var (
			l      LedgerLine
			date   time.Time
			dr, cr string
		)
		if _, err := pgx.ForEachRow(rows, []any{&l.ID, &date, &l.DocType, &l.DocID, &l.DocNumber, &l.Branch.ID, &l.Branch.Name,
			&dr, &cr}, func() error {
			d, c := decimal.RequireFromString(dr), decimal.RequireFromString(cr)
			running = running.Add(d).Sub(c)
			debits, credits = debits.Add(d), credits.Add(c)
			line := l
			line.EntryDate, line.Debit, line.Credit, line.Balance = date.Format(dateLayout), money.Format(d), money.Format(c), money.Format(running)
			st.Entries = append(st.Entries, line)
			return nil
		}); err != nil {
			return err
		}
		if len(st.Entries) > maxStatementEntries {
			return apperr.Validation("RANGE_TOO_LARGE", "This period has too many entries; choose a shorter one.")
		}
		st.TotalDebit, st.TotalCredit, st.ClosingBalance = money.Format(debits), money.Format(credits), money.Format(running)
		return nil
	})
	return st, err
}

func rowFieldErr(field, msg string) error {
	f := httpx.FieldErrors{}
	f.Add(field, msg)
	return f.Err()
}

// ───────────────────────────── HTTP ─────────────────────────────

type Handler struct {
	svc     *Service
	log     *slog.Logger
	require func(key string) func(http.Handler) http.Handler
}

func NewHandler(svc *Service, log *slog.Logger, require func(key string) func(http.Handler) http.Handler) *Handler {
	return &Handler{svc: svc, log: log, require: require}
}

func (h *Handler) Routes(r chi.Router) {
	view := h.require(permissions.LedgerView)
	r.With(view).Get("/receivables/ageing", h.ageing)
	r.With(view).Get("/customers/{id}/account", h.account)
	r.With(view).Get("/customers/{id}/ledger", h.ledger)
	r.With(view).Get("/customers/{id}/ageing", h.customerAgeing)
}

func (h *Handler) account(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Customer not found."))
		return
	}
	out, err := h.svc.Account(r.Context(), id)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func (h *Handler) ledger(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		respond.Error(w, r, h.log, apperr.NotFound("Customer not found."))
		return
	}
	f := httpx.FieldErrors{}
	from, to := dateParam(r, "from", f), dateParam(r, "to", f)
	if err := f.Err(); err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	out, err := h.svc.Ledger(r.Context(), id, from, to)
	if err != nil {
		respond.Error(w, r, h.log, err)
		return
	}
	respond.JSON(w, http.StatusOK, out)
}

func dateParam(r *http.Request, name string, f httpx.FieldErrors) *time.Time {
	v := strings.TrimSpace(r.URL.Query().Get(name))
	if v == "" {
		return nil
	}
	d, err := time.Parse(dateLayout, v)
	if err != nil {
		f.Add(name, "Use a date like 2026-04-01.")
		return nil
	}
	return &d
}
