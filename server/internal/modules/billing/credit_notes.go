package billing

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/inventory"
	"github.com/nexusos/nexusos/server/internal/modules/receivables"
	"github.com/nexusos/nexusos/server/internal/numbering"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

const maxRefunds = 10

// CreditNoteInput takes goods back against an invoice (R3: a sale is
// corrected with a credit note, never cancelled).
type CreditNoteInput struct {
	Reason  string         `json:"reason"`
	Lines   []ReturnLineIn `json:"lines"`
	Refunds []RefundIn     `json:"refunds"`
	// RefundRestTo refunds everything due back (after settling the invoice)
	// to one payment mode, so the till needn't work out the amount. Not with refunds.
	RefundRestTo    *uuid.UUID `json:"refund_rest_to"`
	RefundReference string     `json:"refund_reference"`
}

type ReturnLineIn struct {
	// Position of the invoice line being returned.
	Position int    `json:"position"`
	Qty      string `json:"qty"`
	// Restock puts the goods back on the shelf (default); false writes them off.
	Restock *bool `json:"restock"`
}

type RefundIn struct {
	PaymentModeID uuid.UUID `json:"payment_mode_id"`
	Amount        string    `json:"amount"`
	Reference     string    `json:"reference"`
}

type CreditNoteLine struct {
	Position        int       `json:"position"`
	InvoicePosition int       `json:"invoice_position"`
	VariantID       uuid.UUID `json:"variant_id"`
	SKU             string    `json:"sku"`
	Name            string    `json:"name"`
	Qty             string    `json:"qty"`
	Restock         bool      `json:"restock"`
	TaxableValue    string    `json:"taxable_value"`
	CGST            string    `json:"cgst"`
	SGST            string    `json:"sgst"`
	IGST            string    `json:"igst"`
	Cess            string    `json:"cess"`
	TaxTotal        string    `json:"tax_total"`
	LineTotal       string    `json:"line_total"`
}

type Refund struct {
	PaymentMode Ref    `json:"payment_mode"`
	Amount      string `json:"amount"`
	Reference   string `json:"reference"`
}

type CreditNote struct {
	ID               uuid.UUID        `json:"id"`
	Number           string           `json:"number"`
	Invoice          Ref              `json:"invoice"` // name = invoice number
	Branch           BranchRef        `json:"branch"`
	Customer         *Ref             `json:"customer"`
	PosSessionID     *uuid.UUID       `json:"pos_session_id"`
	CreditDate       string           `json:"credit_date"`
	Reason           string           `json:"reason"`
	Subtotal         string           `json:"subtotal"`
	CGSTTotal        string           `json:"cgst_total"`
	SGSTTotal        string           `json:"sgst_total"`
	IGSTTotal        string           `json:"igst_total"`
	CessTotal        string           `json:"cess_total"`
	TaxTotal         string           `json:"tax_total"`
	RoundOff         string           `json:"round_off"`
	GrandTotal       string           `json:"grand_total"`
	AppliedToInvoice string           `json:"applied_to_invoice"`
	Refunded         string           `json:"refunded"`
	KeptOnAccount    string           `json:"kept_on_account"`
	CreatedBy        Ref              `json:"created_by"`
	CreatedAt        time.Time        `json:"created_at"`
	Lines            []CreditNoteLine `json:"lines,omitempty"`
	Refunds          []Refund         `json:"refunds,omitempty"`
}

const creditNoteSelect = `SELECT n.id, n.number, i.id, i.number, b.id, b.name, b.code, c.id, c.name, n.pos_session_id,
	n.credit_date, n.reason, n.subtotal::text, n.cgst_total::text, n.sgst_total::text, n.igst_total::text,
	n.cess_total::text, n.tax_total::text, n.round_off::text, n.grand_total::text, n.applied_to_invoice::text,
	n.refunded::text, n.kept_on_account::text, u.id, u.name, n.created_at
	FROM credit_notes n
	JOIN invoices i ON i.id = n.invoice_id
	JOIN branches b ON b.id = n.branch_id
	JOIN users u ON u.id = n.created_by
	LEFT JOIN customers c ON c.id = n.customer_id`

func scanCreditNote(row pgx.Row) (CreditNote, error) {
	var (
		n        CreditNote
		invNo    *string
		custID   *uuid.UUID
		custName *string
		on       time.Time
	)
	err := row.Scan(&n.ID, &n.Number, &n.Invoice.ID, &invNo, &n.Branch.ID, &n.Branch.Name, &n.Branch.Code, &custID, &custName,
		&n.PosSessionID, &on, &n.Reason, &n.Subtotal, &n.CGSTTotal, &n.SGSTTotal, &n.IGSTTotal, &n.CessTotal, &n.TaxTotal,
		&n.RoundOff, &n.GrandTotal, &n.AppliedToInvoice, &n.Refunded, &n.KeptOnAccount, &n.CreatedBy.ID, &n.CreatedBy.Name,
		&n.CreatedAt)
	if err != nil {
		return n, err
	}
	if invNo != nil {
		n.Invoice.Name = *invNo
	}
	if custID != nil {
		n.Customer = &Ref{ID: *custID, Name: *custName}
	}
	n.CreditDate = on.Format(dateLayout)
	for _, p := range []*string{&n.Subtotal, &n.CGSTTotal, &n.SGSTTotal, &n.IGSTTotal, &n.CessTotal, &n.TaxTotal, &n.RoundOff,
		&n.GrandTotal, &n.AppliedToInvoice, &n.Refunded, &n.KeptOnAccount} {
		*p = money.FormatDB(*p)
	}
	return n, nil
}

func errCreditNoteNotFound() error { return apperr.NotFound("Credit note not found.") }

func loadCreditNote(ctx context.Context, tx pgx.Tx, id uuid.UUID) (CreditNote, error) {
	n, err := scanCreditNote(tx.QueryRow(ctx, creditNoteSelect+` WHERE n.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return n, errCreditNoteNotFound()
	}
	if err != nil {
		return n, err
	}
	rows, err := tx.Query(ctx, `SELECT l.position, it.position, l.variant_id, it.sku, it.name, l.qty::text, l.restock,
			l.taxable_value::text, l.cgst::text, l.sgst::text, l.igst::text, l.cess::text, l.tax_total::text, l.line_total::text
		FROM credit_note_items l JOIN invoice_items it ON it.id = l.invoice_item_id
		WHERE l.credit_note_id = $1 ORDER BY l.position`, id)
	if err != nil {
		return n, err
	}
	n.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CreditNoteLine, error) {
		var l CreditNoteLine
		err := r.Scan(&l.Position, &l.InvoicePosition, &l.VariantID, &l.SKU, &l.Name, &l.Qty, &l.Restock, &l.TaxableValue,
			&l.CGST, &l.SGST, &l.IGST, &l.Cess, &l.TaxTotal, &l.LineTotal)
		for _, p := range []*string{&l.Qty, &l.TaxableValue, &l.CGST, &l.SGST, &l.IGST, &l.Cess, &l.TaxTotal, &l.LineTotal} {
			*p = money.FormatDB(*p)
		}
		return l, err
	})
	if err != nil {
		return n, err
	}
	rows, err = tx.Query(ctx, `SELECT m.id, m.name, r.amount::text, r.reference FROM refunds r
		JOIN payment_modes m ON m.id = r.payment_mode_id WHERE r.credit_note_id = $1 ORDER BY r.created_at, r.id`, id)
	if err != nil {
		return n, err
	}
	n.Refunds, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Refund, error) {
		var f Refund
		err := r.Scan(&f.PaymentMode.ID, &f.PaymentMode.Name, &f.Amount, &f.Reference)
		f.Amount = money.FormatDB(f.Amount)
		return f, err
	})
	if n.Refunds == nil {
		n.Refunds = []Refund{}
	}
	return n, err
}

type cleanReturn struct {
	position int
	qty      decimal.Decimal
	restock  bool
}

// itemState is an invoice line with what has already been credited on it.
type itemState struct {
	id                              uuid.UUID
	variantID                       uuid.UUID
	decimals                        int32
	qty, returned                   decimal.Decimal
	taxable, cgst, sgst, igst, cess decimal.Decimal
	// Already credited by earlier credit notes.
	cTaxable, cCGST, cSGST, cIGST, cCess decimal.Decimal
}

// share is the part of an amount that qty of total qty carries. The last
// return of a line takes exactly what is left, so credits add up to the line.
func share(amount, credited, qty, lineQty, returnedAfter decimal.Decimal) decimal.Decimal {
	if returnedAfter.Equal(lineQty) {
		return amount.Sub(credited)
	}
	return amount.Mul(qty).Div(lineQty).Round(2)
}

// IssueCreditNote takes goods back against a finalised invoice in one
// transaction: the credit note (numbered from the credit_note series) is
// applied to what is still due on the invoice, the rest is refunded or, for
// a customer, kept on account; restocked goods return to the branch.
// Tax is reversed in proportion to the original lines (exactly, once a line
// is fully returned). Refunds in cash need the caller's open till session.
func (s *Service) IssueCreditNote(ctx context.Context, invoiceID uuid.UUID, in CreditNoteInput) (CreditNote, error) {
	f := httpx.FieldErrors{}
	reason := strings.TrimSpace(in.Reason)
	if reason == "" || len([]rune(reason)) > 500 {
		f.Add("reason", "Give a reason of up to 500 characters.")
	}
	if len(in.Lines) == 0 || len(in.Lines) > maxSaleLines {
		f.Add("lines", fmt.Sprintf("Return 1–%d lines.", maxSaleLines))
	}
	returns := make([]cleanReturn, 0, len(in.Lines))
	seen := []int{}
	for i, l := range in.Lines {
		if slices.Contains(seen, l.Position) {
			f.Add(fmt.Sprintf("lines[%d].position", i), "This line is listed twice.")
		}
		seen = append(seen, l.Position)
		q, err := money.Parse(l.Qty, money.Price)
		switch {
		case err != nil:
			f.Add(fmt.Sprintf("lines[%d].qty", i), err.Error())
		case !q.IsPositive():
			f.Add(fmt.Sprintf("lines[%d].qty", i), "Enter a quantity above zero.")
		}
		restock := l.Restock == nil || *l.Restock
		returns = append(returns, cleanReturn{position: l.Position, qty: q, restock: restock})
	}
	if len(in.Refunds) > maxRefunds {
		f.Add("refunds", fmt.Sprintf("Use at most %d refunds.", maxRefunds))
	}
	refunds := make([]cleanPayment, len(in.Refunds))
	for i, r := range in.Refunds {
		if r.PaymentModeID == uuid.Nil {
			f.Add(fmt.Sprintf("refunds[%d].payment_mode_id", i), "Choose a payment mode.")
		}
		amt, err := money.Parse(r.Amount, cashSpec)
		switch {
		case err != nil:
			f.Add(fmt.Sprintf("refunds[%d].amount", i), err.Error())
		case !amt.IsPositive():
			f.Add(fmt.Sprintf("refunds[%d].amount", i), "Enter an amount above zero.")
		}
		ref := strings.TrimSpace(r.Reference)
		if len([]rune(ref)) > 100 {
			f.Add(fmt.Sprintf("refunds[%d].reference", i), "Use at most 100 characters.")
		}
		refunds[i] = cleanPayment{modeID: r.PaymentModeID, amount: amt, reference: ref}
	}
	restRef := strings.TrimSpace(in.RefundReference)
	if in.RefundRestTo != nil {
		switch {
		case len(in.Refunds) > 0:
			f.Add("refund_rest_to", "Use either refunds or refund_rest_to, not both.")
		case *in.RefundRestTo == uuid.Nil:
			f.Add("refund_rest_to", "Choose a payment mode.")
		}
		if len([]rune(restRef)) > 100 {
			f.Add("refund_reference", "Use at most 100 characters.")
		}
	}
	if err := f.Err(); err != nil {
		return CreditNote{}, err
	}

	return creditNoteInTx(ctx, s, creditNoteSpec{invoiceID: invoiceID, reason: reason, returns: returns,
		refunds: refunds, restTo: in.RefundRestTo, restRef: restRef, postStock: true, checkPerm: true})
}

// creditNoteSpec is a validated credit note request.
type creditNoteSpec struct {
	invoiceID uuid.UUID
	reason    string
	returns   []cleanReturn
	refunds   []cleanPayment
	restTo    *uuid.UUID
	restRef   string
	// postStock posts sale_return movements for restocked lines; off when
	// the caller has already moved the goods (delivery returns).
	postStock bool
	// checkPerm requires credit-note permission of the acting user; off for
	// credit notes the system issues as part of another audited action.
	checkPerm bool
}

func creditNoteInTx(ctx context.Context, s *Service, sp creditNoteSpec) (CreditNote, error) {
	var out CreditNote
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		out, err = s.issueCreditNoteTx(ctx, tx, sp)
		return err
	})
	return out, err
}

// issueCreditNoteTx issues a credit note inside tx (R3, A9, C1).
func (s *Service) issueCreditNoteTx(ctx context.Context, tx pgx.Tx, sp creditNoteSpec) (CreditNote, error) {
	var out CreditNote
	invoiceID, reason, returns, refunds, restRef := sp.invoiceID, sp.reason, sp.returns, sp.refunds, sp.restRef
	err := func() error {
		t := rowops.Tenancy(ctx)
		var (
			branchID   uuid.UUID
			customerID *uuid.UUID
			status     string
		)
		err := tx.QueryRow(ctx, `SELECT branch_id, customer_id, status FROM invoices WHERE id = $1`, invoiceID).
			Scan(&branchID, &customerID, &status)
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvoiceNotFound()
		}
		if err != nil {
			return err
		}
		if sp.checkPerm && !allowedIn(ctx, permissions.CreditNoteCreate, branchID) {
			if allowedIn(ctx, permissions.InvoiceView, branchID) {
				return apperr.New(apperr.KindAuthorization, "FORBIDDEN", "You can't take returns.")
			}
			return errInvoiceNotFound()
		}
		if status != "finalised" {
			return apperr.Conflict("INVALID_TRANSITION", "Only finalised invoices can take returns.")
		}
		branch, err := loadBranch(ctx, tx, branchID, "branch_id")
		if err != nil {
			return err
		}
		// Lock order: till session, customer account, invoice, stock, numbering.
		sessionID, err := openSessionID(ctx, tx, branchID)
		if err != nil {
			return err
		}
		if customerID != nil {
			if _, err := receivables.Lock(ctx, tx, *customerID, "customer_id"); err != nil {
				return err
			}
		}
		var (
			entityID              uuid.UUID
			number                *string
			total, paid, credited string
		)
		if err := tx.QueryRow(ctx, `SELECT business_entity_id, number, grand_total::text, amount_paid::text,
				amount_credited::text FROM invoices WHERE id = $1 FOR UPDATE`, invoiceID).
			Scan(&entityID, &number, &total, &paid, &credited); err != nil {
			return err
		}
		invTotal := decimal.RequireFromString(total)
		invPaid := decimal.RequireFromString(paid)
		invCredited := decimal.RequireFromString(credited)

		// Invoice lines with what was credited on them before.
		items := map[int]*itemState{}
		allPositions := []int{}
		rows, err := tx.Query(ctx, `SELECT it.position, it.id, it.variant_id, u.decimals_allowed, it.qty::text, it.returned_qty::text,
				it.taxable_value::text, it.cgst::text, it.sgst::text, it.igst::text, it.cess::text,
				COALESCE(SUM(c.taxable_value), 0)::text, COALESCE(SUM(c.cgst), 0)::text, COALESCE(SUM(c.sgst), 0)::text,
				COALESCE(SUM(c.igst), 0)::text, COALESCE(SUM(c.cess), 0)::text
			FROM invoice_items it
			JOIN units u ON u.id = it.unit_id
			LEFT JOIN credit_note_items c ON c.invoice_item_id = it.id
			WHERE it.invoice_id = $1
			GROUP BY it.id, u.decimals_allowed
			ORDER BY it.position`, invoiceID)
		if err != nil {
			return err
		}
		var (
			pos int
			st  itemState
			v   [13]string
		)
		if _, err := pgx.ForEachRow(rows, []any{&pos, &st.id, &st.variantID, &st.decimals, &v[0], &v[1], &v[2], &v[3], &v[4],
			&v[5], &v[6], &v[7], &v[8], &v[9], &v[10], &v[11]}, func() error {
			d := func(i int) decimal.Decimal { return decimal.RequireFromString(v[i]) }
			item := st
			item.qty, item.returned = d(0), d(1)
			item.taxable, item.cgst, item.sgst, item.igst, item.cess = d(2), d(3), d(4), d(5), d(6)
			item.cTaxable, item.cCGST, item.cSGST, item.cIGST, item.cCess = d(7), d(8), d(9), d(10), d(11)
			items[pos] = &item
			allPositions = append(allPositions, pos)
			return nil
		}); err != nil {
			return err
		}
		bad := httpx.FieldErrors{}
		for i, r := range returns {
			it, ok := items[r.position]
			switch {
			case !ok:
				bad.Add(fmt.Sprintf("lines[%d].position", i), "No such line on this invoice.")
			case !r.qty.Equal(r.qty.Truncate(it.decimals)):
				bad.Add(fmt.Sprintf("lines[%d].qty", i), "Use the item's unit (whole units or its decimals).")
			case r.qty.GreaterThan(it.qty.Sub(it.returned)):
				bad.Add(fmt.Sprintf("lines[%d].qty", i), fmt.Sprintf("Only %s can still be returned.", money.Format(it.qty.Sub(it.returned))))
			}
		}
		if err := bad.Err(); err != nil {
			return err
		}

		// Amounts per returned line.
		type cnLine struct {
			ret                             cleanReturn
			item                            *itemState
			taxable, cgst, sgst, igst, cess decimal.Decimal
		}
		lines := make([]cnLine, len(returns))
		sub, cg, sg, ig, ce := decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
		for i, r := range returns {
			it := items[r.position]
			after := it.returned.Add(r.qty)
			l := cnLine{ret: r, item: it,
				taxable: share(it.taxable, it.cTaxable, r.qty, it.qty, after),
				cgst:    share(it.cgst, it.cCGST, r.qty, it.qty, after),
				sgst:    share(it.sgst, it.cSGST, r.qty, it.qty, after),
				igst:    share(it.igst, it.cIGST, r.qty, it.qty, after),
				cess:    share(it.cess, it.cCess, r.qty, it.qty, after)}
			lines[i] = l
			sub, cg, sg, ig, ce = sub.Add(l.taxable), cg.Add(l.cgst), sg.Add(l.sgst), ig.Add(l.igst), ce.Add(l.cess)
		}
		tax := cg.Add(sg).Add(ig).Add(ce)
		exact := sub.Add(tax)

		// Earlier credit notes bound this one: together they never exceed the
		// invoice, and the one that returns everything left matches it exactly.
		var priorStr string
		if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(grand_total), 0)::text FROM credit_notes WHERE invoice_id = $1`,
			invoiceID).Scan(&priorStr); err != nil {
			return err
		}
		remaining := invTotal.Sub(decimal.RequireFromString(priorStr))
		fullyReturned := true
		for _, p := range allPositions {
			it := items[p]
			returnedNow := it.returned
			for _, r := range returns {
				if r.position == p {
					returnedNow = returnedNow.Add(r.qty)
				}
			}
			if !returnedNow.Equal(it.qty) {
				fullyReturned = false
			}
		}
		settings, err := loadSettings(ctx, tx)
		if err != nil {
			return err
		}
		grand := exact.Add(roundOff(exact, settings.RoundOffStep))
		if fullyReturned || grand.GreaterThan(remaining) {
			grand = remaining
		}
		if grand.IsNegative() {
			grand = decimal.Zero
		}
		round := grand.Sub(exact)

		due := invTotal.Sub(invPaid).Sub(invCredited)
		applied := decimal.Min(grand, due)
		if applied.IsNegative() {
			applied = decimal.Zero
		}
		rest := grand.Sub(applied)
		if sp.restTo != nil && rest.IsPositive() {
			refunds = []cleanPayment{{modeID: *sp.restTo, amount: rest, reference: restRef}}
		}
		refunded := decimal.Zero
		for _, r := range refunds {
			refunded = refunded.Add(r.amount)
		}
		if refunded.GreaterThan(rest) {
			return apperr.Validation("REFUND_EXCEEDS_CREDIT", fmt.Sprintf("At most %s can be refunded.", money.Format(rest))).
				WithDetails(map[string]any{"refundable": money.Format(rest), "grand_total": money.Format(grand)})
		}
		if customerID == nil && !refunded.Equal(rest) {
			return apperr.Validation("REFUND_REQUIRED", fmt.Sprintf("Refund the walk-in customer %s.", money.Format(rest))).
				WithDetails(map[string]any{"refundable": money.Format(rest), "grand_total": money.Format(grand)})
		}
		kept := rest.Sub(refunded)
		var modes map[uuid.UUID]PaymentMode
		if len(refunds) > 0 {
			if modes, err = loadModes(ctx, tx, refunds); err != nil {
				return remapFields(err, "payments", "refunds")
			}
			for _, r := range refunds {
				if modes[r.modeID].Type == "cash" && sessionID == nil {
					return apperr.Conflict("POS_SESSION_REQUIRED", "Open a till session at this branch to pay back cash.")
				}
			}
		}

		cnID := uuid.Must(uuid.NewV7())
		moves := []inventory.Movement{}
		for _, l := range lines {
			if l.ret.restock {
				moves = append(moves, inventory.Movement{BranchID: branchID, VariantID: l.item.variantID, Qty: l.ret.qty,
					Type: inventory.MoveSaleReturn})
			}
		}
		if !sp.postStock {
			moves = nil // the caller already moved the goods
		}
		if err := inventory.Post(ctx, tx, inventory.Source{Type: "credit_note", ID: cnID}, moves,
			inventory.PostOptions{AllowNegative: true}); err != nil {
			return err
		}
		cnNumber, err := numbering.Next(ctx, tx, t.TenantID, entityID, numbering.CreditNote, branch.Today)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO credit_notes (id, tenant_id, number, business_entity_id, branch_id, invoice_id,
				customer_id, pos_session_id, credit_date, reason, subtotal, cgst_total, sgst_total, igst_total, cess_total,
				tax_total, round_off, grand_total, applied_to_invoice, refunded, kept_on_account, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21, $22)`,
			cnID, t.TenantID, cnNumber, entityID, branchID, invoiceID, customerID, sessionID, branch.Today, reason,
			sub, cg, sg, ig, ce, tax, round, grand, applied, refunded, kept, t.UserID); err != nil {
			return err
		}
		for i, l := range lines {
			lineTax := l.cgst.Add(l.sgst).Add(l.igst).Add(l.cess)
			if _, err := tx.Exec(ctx, `INSERT INTO credit_note_items (id, tenant_id, credit_note_id, invoice_item_id, position,
					variant_id, qty, restock, taxable_value, cgst, sgst, igst, cess, tax_total, line_total)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
				uuid.Must(uuid.NewV7()), t.TenantID, cnID, l.item.id, i, l.item.variantID, l.ret.qty, l.ret.restock,
				l.taxable, l.cgst, l.sgst, l.igst, l.cess, lineTax, l.taxable.Add(lineTax)); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE invoice_items SET returned_qty = returned_qty + $2 WHERE id = $1`,
				l.item.id, l.ret.qty); err != nil {
				return err
			}
		}
		if applied.IsPositive() {
			newCredited := invCredited.Add(applied)
			if _, err := tx.Exec(ctx, `UPDATE invoices SET amount_credited = $2, payment_status = $3, version = version + 1
				WHERE id = $1`, invoiceID, newCredited, paymentStatus(invTotal, invPaid.Add(newCredited))); err != nil {
				return err
			}
		}
		entries := []receivables.Entry{}
		if customerID != nil && grand.IsPositive() {
			entries = append(entries, receivables.Entry{CustomerID: *customerID, BranchID: branchID, Date: branch.Today,
				DocType: receivables.DocCreditNote, DocID: cnID, DocNumber: cnNumber, Debit: decimal.Zero, Credit: grand})
		}
		for _, r := range refunds {
			refundID := uuid.Must(uuid.NewV7())
			if _, err := tx.Exec(ctx, `INSERT INTO refunds (id, tenant_id, credit_note_id, branch_id, pos_session_id,
					payment_mode_id, amount, reference, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, refundID, t.TenantID, cnID, branchID, sessionID, r.modeID,
				r.amount, r.reference, t.UserID); err != nil {
				return err
			}
			if customerID != nil {
				entries = append(entries, receivables.Entry{CustomerID: *customerID, BranchID: branchID, Date: branch.Today,
					DocType: receivables.DocRefund, DocID: refundID, DocNumber: cnNumber, Debit: r.amount, Credit: decimal.Zero})
			}
		}
		if err := rowops.CheckOpenPeriod(ctx, tx, branch.Today); err != nil {
			return err
		}
		if err := receivables.Post(ctx, tx, entries); err != nil {
			return err
		}
		if out, err = loadCreditNote(ctx, tx, cnID); err != nil {
			return err
		}
		return rowops.Record(ctx, tx, "billing.credit_note_issued", "credit_note", cnID, nil, map[string]any{
			"number": cnNumber, "invoice_id": invoiceID, "invoice_number": number, "reason": reason,
			"grand_total": out.GrandTotal, "refunded": out.Refunded, "lines": len(lines)})
	}()
	return out, err
}

// ReturnCreditLine is a quantity of an invoice line the customer did not keep.
type ReturnCreditLine struct {
	InvoiceItemID uuid.UUID
	Qty           decimal.Decimal
	// Restock records that the goods are back on the shelf.
	Restock bool
}

// IssueReturnCreditNotesTx credits returned quantities inside the caller's
// transaction, one credit note per invoice, without moving stock (the caller
// has). The credit is applied to the invoice first and the rest is kept on
// the customer's account. Used when goods come back at delivery.
func (s *Service) IssueReturnCreditNotesTx(ctx context.Context, tx pgx.Tx, reason string, lines []ReturnCreditLine) ([]CreditNote, error) {
	byInvoice := map[uuid.UUID][]cleanReturn{}
	order := []uuid.UUID{}
	for _, l := range lines {
		if !l.Qty.IsPositive() {
			continue
		}
		var invID uuid.UUID
		var pos int
		if err := tx.QueryRow(ctx, `SELECT invoice_id, position FROM invoice_items WHERE id = $1`, l.InvoiceItemID).
			Scan(&invID, &pos); err != nil {
			return nil, err
		}
		if _, ok := byInvoice[invID]; !ok {
			order = append(order, invID)
		}
		byInvoice[invID] = append(byInvoice[invID], cleanReturn{position: pos, qty: l.Qty, restock: l.Restock})
	}
	out := make([]CreditNote, 0, len(order))
	for _, invID := range order {
		cn, err := s.issueCreditNoteTx(ctx, tx, creditNoteSpec{invoiceID: invID, reason: reason,
			returns: byInvoice[invID], postStock: false, checkPerm: false})
		if err != nil {
			return nil, err
		}
		out = append(out, cn)
	}
	return out, nil
}

// remapFields renames field keys of a validation error (e.g. payments[0] → refunds[0]).
func remapFields(err error, from, to string) error {
	var ae *apperr.Error
	if !errors.As(err, &ae) || ae.Details == nil {
		return err
	}
	fields, ok := ae.Details["fields"].(map[string]any)
	if !ok {
		return err
	}
	renamed := httpx.FieldErrors{}
	for k, v := range fields {
		renamed.Add(strings.Replace(k, from, to, 1), fmt.Sprint(v))
	}
	return renamed.Err()
}

// CreditNoteOf returns one credit note with its lines and refunds.
func (s *Service) CreditNoteOf(ctx context.Context, id uuid.UUID) (CreditNote, error) {
	var n CreditNote
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		n, err = loadCreditNote(ctx, tx, id)
		if err == nil && !allowedIn(ctx, permissions.InvoiceView, n.Branch.ID) {
			err = errCreditNoteNotFound()
		}
		return err
	})
	return n, err
}

var CreditNoteListSpec = listq.Spec{
	Sorts:       map[string]string{"credit_date": "n.credit_date", "number": "n.number", "created_at": "n.created_at", "grand_total": "n.grand_total"},
	DefaultSort: "-created_at",
	IDColumn:    "n.id",
}

type CreditNoteFilter struct {
	BranchID, CustomerID, InvoiceID *uuid.UUID
	From, To                        *time.Time
}

func (s *Service) CreditNotes(ctx context.Context, p listq.Params, f CreditNoteFilter) ([]CreditNote, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("n.branch_id = ANY(?)", ids)
	}
	if f.BranchID != nil {
		w.Add("n.branch_id = ?", *f.BranchID)
	}
	if f.CustomerID != nil {
		w.Add("n.customer_id = ?", *f.CustomerID)
	}
	if f.InvoiceID != nil {
		w.Add("n.invoice_id = ?", *f.InvoiceID)
	}
	if f.From != nil {
		w.Add("n.credit_date >= ?", *f.From)
	}
	if f.To != nil {
		w.Add("n.credit_date <= ?", *f.To)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		w.Add("(n.number ILIKE ? OR n.reason ILIKE ?)", like, like)
	}
	out := []CreditNote{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM credit_notes n `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, creditNoteSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (CreditNote, error) { return scanCreditNote(r) })
		return err
	})
	return out, p.Meta(total), err
}
