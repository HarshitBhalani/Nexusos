package billing

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// Session is a cashier's shift at a branch.
type Session struct {
	ID             uuid.UUID  `json:"id"`
	Branch         BranchRef  `json:"branch"`
	OpenedBy       Ref        `json:"opened_by"`
	OpenedAt       time.Time  `json:"opened_at"`
	OpeningFloat   string     `json:"opening_float"`
	Status         string     `json:"status"`
	ClosedBy       *Ref       `json:"closed_by"`
	ClosedAt       *time.Time `json:"closed_at"`
	ExpectedCash   *string    `json:"expected_cash"`
	CountedCash    *string    `json:"counted_cash"`
	CashDifference *string    `json:"cash_difference"`
	ClosingNote    string     `json:"closing_note"`
	Version        int        `json:"version"`
}

// ModeTotal is money taken or paid back in one payment mode.
type ModeTotal struct {
	PaymentMode Ref    `json:"payment_mode"`
	Type        string `json:"type"`
	Amount      string `json:"amount"`
}

// SessionSummary is what happened in a session, for the close-out screen.
type SessionSummary struct {
	SalesCount       int         `json:"sales_count"`
	SalesTotal       string      `json:"sales_total"`
	DiscountTotal    string      `json:"discount_total"`
	OnAccountTotal   string      `json:"on_account_total"`
	CreditNotesCount int         `json:"credit_notes_count"`
	CreditNotesTotal string      `json:"credit_notes_total"`
	Takings          []ModeTotal `json:"takings"`
	Refunds          []ModeTotal `json:"refunds"`
	// ExpectedCash = opening float + cash taken − cash refunded.
	ExpectedCash string `json:"expected_cash"`
}

type SessionDetail struct {
	Session
	Summary SessionSummary `json:"summary"`
}

const sessionSelect = `SELECT s.id, b.id, b.name, b.code, o.id, o.name, s.opened_at, s.opening_float::text, s.status,
	c.id, c.name, s.closed_at, s.expected_cash::text, s.counted_cash::text, s.cash_difference::text, s.closing_note, s.version
	FROM pos_sessions s
	JOIN branches b ON b.id = s.branch_id
	JOIN users o ON o.id = s.opened_by
	LEFT JOIN users c ON c.id = s.closed_by`

func scanSession(row pgx.Row) (Session, error) {
	var (
		s          Session
		closerID   *uuid.UUID
		closerName *string
	)
	err := row.Scan(&s.ID, &s.Branch.ID, &s.Branch.Name, &s.Branch.Code, &s.OpenedBy.ID, &s.OpenedBy.Name, &s.OpenedAt,
		&s.OpeningFloat, &s.Status, &closerID, &closerName, &s.ClosedAt, &s.ExpectedCash, &s.CountedCash,
		&s.CashDifference, &s.ClosingNote, &s.Version)
	if err != nil {
		return s, err
	}
	if closerID != nil {
		s.ClosedBy = &Ref{ID: *closerID, Name: *closerName}
	}
	s.OpeningFloat = money.FormatDB(s.OpeningFloat)
	s.ExpectedCash, s.CountedCash, s.CashDifference = fmtDBPtr(s.ExpectedCash), fmtDBPtr(s.CountedCash), fmtDBPtr(s.CashDifference)
	return s, nil
}

func errSessionNotFound() error { return apperr.NotFound("Session not found.") }

func errSessionRequired() error {
	return apperr.Conflict("POS_SESSION_REQUIRED", "Open a till session at this branch before selling.")
}

// openSessionID returns the caller's open session at the branch, locked
// FOR SHARE so it can't close while a sale or refund is being recorded.
func openSessionID(ctx context.Context, tx pgx.Tx, branchID uuid.UUID) (*uuid.UUID, error) {
	t := rowops.Tenancy(ctx)
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM pos_sessions WHERE branch_id = $1 AND opened_by = $2 AND status = 'open'
		FOR SHARE`, branchID, t.UserID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &id, err
}

type OpenSessionInput struct {
	BranchID     uuid.UUID `json:"branch_id"`
	OpeningFloat string    `json:"opening_float"`
}

// OpenSession starts the caller's shift at a branch. Each cashier has at most
// one open session per branch.
func (s *Service) OpenSession(ctx context.Context, in OpenSessionInput) (SessionDetail, error) {
	f := httpx.FieldErrors{}
	if in.BranchID == uuid.Nil {
		f.Add("branch_id", "Choose a branch.")
	}
	float, err := money.Parse(in.OpeningFloat, cashSpec)
	if err != nil {
		f.Add("opening_float", err.Error())
	}
	if err := f.Err(); err != nil {
		return SessionDetail{}, err
	}
	if !allowedIn(ctx, permissions.PosSell, in.BranchID) {
		return SessionDetail{}, errBranchDenied()
	}
	var out SessionDetail
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		b, err := loadBranch(ctx, tx, in.BranchID, "branch_id")
		if err != nil {
			return err
		}
		if !b.Active {
			return rowops.FieldErr("branch_id", "This branch is inactive or archived.")
		}
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO pos_sessions (id, tenant_id, branch_id, opened_by, opening_float)
			VALUES ($1, $2, $3, $4, $5)`, id, t.TenantID, in.BranchID, t.UserID, float); err != nil {
			var pg *pgconn.PgError
			if errors.As(err, &pg) && pg.Code == "23505" {
				return apperr.Conflict("POS_SESSION_ALREADY_OPEN", "You already have an open session at this branch.")
			}
			return err
		}
		if out, err = loadSession(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "pos.session_opened", "pos_session", id, nil, out.Session)
	})
	return out, err
}

func loadSession(ctx context.Context, tx pgx.Tx, id uuid.UUID) (SessionDetail, error) {
	var d SessionDetail
	sess, err := scanSession(tx.QueryRow(ctx, sessionSelect+` WHERE s.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errSessionNotFound()
	}
	if err != nil {
		return d, err
	}
	d.Session = sess
	d.Summary, err = summarise(ctx, tx, sess)
	return d, err
}

func summarise(ctx context.Context, tx pgx.Tx, sess Session) (SessionSummary, error) {
	var (
		sm                                  SessionSummary
		sales, discount, onAccount, cnTotal string
	)
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(SUM(grand_total), 0)::text, COALESCE(SUM(discount_total), 0)::text,
			COALESCE(SUM(grand_total - amount_paid - amount_credited) FILTER (WHERE customer_id IS NOT NULL), 0)::text
		FROM invoices WHERE pos_session_id = $1`, sess.ID).Scan(&sm.SalesCount, &sales, &discount, &onAccount); err != nil {
		return sm, err
	}
	if err := tx.QueryRow(ctx, `SELECT count(*), COALESCE(SUM(grand_total), 0)::text FROM credit_notes WHERE pos_session_id = $1`,
		sess.ID).Scan(&sm.CreditNotesCount, &cnTotal); err != nil {
		return sm, err
	}
	sm.SalesTotal, sm.DiscountTotal, sm.OnAccountTotal, sm.CreditNotesTotal =
		money.FormatDB(sales), money.FormatDB(discount), money.FormatDB(onAccount), money.FormatDB(cnTotal)

	byMode := func(sql string) ([]ModeTotal, decimal.Decimal, error) {
		rows, err := tx.Query(ctx, sql, sess.ID)
		if err != nil {
			return nil, decimal.Zero, err
		}
		out := []ModeTotal{}
		cash := decimal.Zero
		var (
			m   ModeTotal
			amt string
		)
		_, err = pgx.ForEachRow(rows, []any{&m.PaymentMode.ID, &m.PaymentMode.Name, &m.Type, &amt}, func() error {
			d := decimal.RequireFromString(amt)
			if m.Type == "cash" {
				cash = cash.Add(d)
			}
			out = append(out, ModeTotal{PaymentMode: m.PaymentMode, Type: m.Type, Amount: money.Format(d)})
			return nil
		})
		return out, cash, err
	}
	takings, cashIn, err := byMode(`SELECT m.id, m.name, m.type, SUM(p.amount)::text FROM payments p
		JOIN payment_modes m ON m.id = p.payment_mode_id WHERE p.pos_session_id = $1
		GROUP BY m.id, m.name, m.type, m.position ORDER BY m.position, m.name`)
	if err != nil {
		return sm, err
	}
	refunds, cashOut, err := byMode(`SELECT m.id, m.name, m.type, SUM(r.amount)::text FROM refunds r
		JOIN payment_modes m ON m.id = r.payment_mode_id WHERE r.pos_session_id = $1
		GROUP BY m.id, m.name, m.type, m.position ORDER BY m.position, m.name`)
	if err != nil {
		return sm, err
	}
	sm.Takings, sm.Refunds = takings, refunds
	sm.ExpectedCash = money.Format(decimal.RequireFromString(sess.OpeningFloat).Add(cashIn).Sub(cashOut))
	return sm, nil
}

// canSeeSession: your own sessions, or any in a branch where you hold pos.session.manage.
func canSeeSession(ctx context.Context, sess Session) bool {
	t := rowops.Tenancy(ctx)
	return (sess.OpenedBy.ID == t.UserID && allowedIn(ctx, permissions.PosSell, sess.Branch.ID)) ||
		allowedIn(ctx, permissions.PosSessionManage, sess.Branch.ID)
}

func (s *Service) SessionOf(ctx context.Context, id uuid.UUID) (SessionDetail, error) {
	var d SessionDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		d, err = loadSession(ctx, tx, id)
		if err == nil && !canSeeSession(ctx, d.Session) {
			err = errSessionNotFound()
		}
		return err
	})
	return d, err
}

// CurrentSession is the caller's open session at the branch, or nil.
func (s *Service) CurrentSession(ctx context.Context, branchID uuid.UUID) (*SessionDetail, error) {
	if !allowedIn(ctx, permissions.PosSell, branchID) {
		return nil, errBranchDenied()
	}
	var out *SessionDetail
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var id uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM pos_sessions WHERE branch_id = $1 AND opened_by = $2 AND status = 'open'`,
			branchID, t.UserID).Scan(&id)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		d, err := loadSession(ctx, tx, id)
		out = &d
		return err
	})
	return out, err
}

type CloseSessionInput struct {
	CountedCash string `json:"counted_cash"`
	Note        string `json:"note"`
	Version     *int   `json:"version"`
}

// CloseSession ends a shift: the counted cash is compared with what the
// session should hold. Cashiers close their own; others need pos.session.manage.
func (s *Service) CloseSession(ctx context.Context, id uuid.UUID, in CloseSessionInput) (SessionDetail, error) {
	f := httpx.FieldErrors{}
	counted, err := money.Parse(in.CountedCash, cashSpec)
	if err != nil {
		f.Add("counted_cash", err.Error())
	}
	note := strings.TrimSpace(in.Note)
	if len([]rune(note)) > 500 {
		f.Add("note", "Use at most 500 characters.")
	}
	if in.Version == nil {
		f.Add("version", "Required.")
	}
	if err := f.Err(); err != nil {
		return SessionDetail{}, err
	}
	var out SessionDetail
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		// Waits for sales in flight (they hold the row FOR SHARE).
		var version int
		var status string
		err := tx.QueryRow(ctx, `SELECT version, status FROM pos_sessions WHERE id = $1 FOR UPDATE`, id).Scan(&version, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errSessionNotFound()
		}
		if err != nil {
			return err
		}
		before, err := loadSession(ctx, tx, id)
		if err != nil {
			return err
		}
		own := before.OpenedBy.ID == t.UserID && allowedIn(ctx, permissions.PosSell, before.Branch.ID)
		if !own && !allowedIn(ctx, permissions.PosSessionManage, before.Branch.ID) {
			if canSeeSession(ctx, before.Session) {
				return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You can't close another cashier's session.")
			}
			return errSessionNotFound()
		}
		if version != *in.Version {
			return rowops.ErrVersion()
		}
		if status != "open" {
			return apperr.Conflict("INVALID_TRANSITION", "This session is already closed.")
		}
		expected := decimal.RequireFromString(before.Summary.ExpectedCash)
		if _, err := tx.Exec(ctx, `UPDATE pos_sessions SET status = 'closed', closed_by = $2, closed_at = now(),
				expected_cash = $3, counted_cash = $4, cash_difference = $5, closing_note = $6, version = version + 1
			WHERE id = $1`, id, t.UserID, expected, counted, counted.Sub(expected), note); err != nil {
			return err
		}
		if out, err = loadSession(ctx, tx, id); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "pos.session_closed", "pos_session", id, before.Session, out)
	})
	return out, err
}

var SessionListSpec = listq.Spec{
	Sorts:       map[string]string{"opened_at": "s.opened_at", "closed_at": "s.closed_at"},
	DefaultSort: "-opened_at",
	IDColumn:    "s.id",
}

type SessionFilter struct {
	BranchID *uuid.UUID
	OpenedBy *uuid.UUID
	Statuses []string
}

// Sessions lists the caller's own sessions, plus everyone's in branches
// where they hold pos.session.manage.
func (s *Service) Sessions(ctx context.Context, p listq.Params, f SessionFilter) ([]Session, listq.Meta, error) {
	var w listq.Where
	t := rowops.Tenancy(ctx)
	if manage := managedBranches(ctx); manage != nil {
		w.Add("(s.opened_by = ? OR s.branch_id = ANY(?))", t.UserID, manage)
	}
	if f.BranchID != nil {
		w.Add("s.branch_id = ?", *f.BranchID)
	}
	if f.OpenedBy != nil {
		w.Add("s.opened_by = ?", *f.OpenedBy)
	}
	if len(f.Statuses) > 0 {
		w.Add("s.status = ANY(?)", f.Statuses)
	}
	out := []Session{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM pos_sessions s `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, sessionSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Session, error) { return scanSession(r) })
		return err
	})
	return out, p.Meta(total), err
}

// managedBranches is where the caller holds pos.session.manage: nil = every
// branch, empty = none.
func managedBranches(ctx context.Context) []uuid.UUID {
	all := branchFilter(ctx)
	if all == nil {
		// All-branch member: either manages everywhere or nowhere.
		if allowedIn(ctx, permissions.PosSessionManage, uuid.Nil) {
			return nil
		}
		return []uuid.UUID{}
	}
	out := []uuid.UUID{}
	for _, b := range all {
		if allowedIn(ctx, permissions.PosSessionManage, b) {
			out = append(out, b)
		}
	}
	return out
}
