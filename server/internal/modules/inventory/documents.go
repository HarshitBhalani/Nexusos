package inventory

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// Stock document types.
const (
	DocOpening    = "opening"
	DocAdjustment = "adjustment"
	DocDamage     = "damage"
	DocProduction = "production"
	DocTransfer   = "transfer"
	DocRequest    = "request"
)

// DocTypes lists every stock document type.
var DocTypes = []string{DocOpening, DocAdjustment, DocDamage, DocProduction, DocTransfer, DocRequest}

// DocStatuses lists every stock document status.
var DocStatuses = []string{"draft", "posted", "in_transit", "received", "submitted", "fulfilled", "rejected", "cancelled"}

const (
	maxLines  = 500
	sourceDoc = "stock_document"
)

var maxQty = decimal.NewFromInt(1_000_000_000)

// fixedDirection is the line direction a type implies; "" means each line chooses.
var fixedDirection = map[string]string{
	DocOpening: "in", DocAdjustment: "", DocDamage: "out", DocProduction: "", DocTransfer: "out", DocRequest: "in",
}

type UnitRef struct {
	Code            string `json:"code"`
	DecimalsAllowed int    `json:"decimals_allowed"`
}

type VariantRef struct {
	ID          uuid.UUID `json:"id"`
	SKU         string    `json:"sku"`
	Name        string    `json:"name"`
	ProductID   uuid.UUID `json:"product_id"`
	ProductName string    `json:"product_name"`
	Unit        UnitRef   `json:"unit"`
}

type DocLine struct {
	ID        uuid.UUID  `json:"id"`
	Position  int        `json:"position"`
	Variant   VariantRef `json:"variant"`
	Qty       string     `json:"qty"`
	Direction string     `json:"direction"`
	Note      string     `json:"note"`
}

// DocRef links related documents (a request and the transfer that fulfils it).
type DocRef struct {
	ID     uuid.UUID `json:"id"`
	Number *string   `json:"number"`
	Status string    `json:"status"`
}

type Document struct {
	ID           uuid.UUID  `json:"id"`
	Type         string     `json:"type"`
	Number       *string    `json:"number"`
	DraftRef     string     `json:"draft_ref"`
	Branch       BranchRef  `json:"branch"`
	ToBranch     *BranchRef `json:"to_branch"`
	DocumentDate string     `json:"document_date"`
	Status       string     `json:"status"`
	Reason       string     `json:"reason"`
	Notes        string     `json:"notes"`
	DecisionNote string     `json:"decision_note"`
	Request      *DocRef    `json:"request"`
	Fulfilment   *DocRef    `json:"fulfilment"`
	LineCount    int        `json:"line_count"`
	Lines        []DocLine  `json:"lines,omitempty"`
	CreatedBy    Ref        `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	PostedBy     *Ref       `json:"posted_by"`
	PostedAt     *time.Time `json:"posted_at"`
	ReceivedBy   *Ref       `json:"received_by"`
	ReceivedAt   *time.Time `json:"received_at"`
	DecidedBy    *Ref       `json:"decided_by"`
	DecidedAt    *time.Time `json:"decided_at"`
	UpdatedAt    time.Time  `json:"updated_at"`
	Version      int        `json:"version"`
}

type LineInput struct {
	VariantID uuid.UUID `json:"variant_id"`
	Qty       string    `json:"qty"`
	Direction string    `json:"direction"`
	Note      string    `json:"note"`
}

type DocumentInput struct {
	Type         string      `json:"type"`
	BranchID     uuid.UUID   `json:"branch_id"`
	ToBranchID   *uuid.UUID  `json:"to_branch_id"`
	DocumentDate *string     `json:"document_date"`
	Reason       string      `json:"reason"`
	Notes        string      `json:"notes"`
	Lines        []LineInput `json:"lines"`
}

type DocumentPatch struct {
	ToBranchID   httpx.Optional[uuid.UUID]   `json:"to_branch_id"`
	DocumentDate httpx.Optional[string]      `json:"document_date"`
	Reason       httpx.Optional[string]      `json:"reason"`
	Notes        httpx.Optional[string]      `json:"notes"`
	Lines        httpx.Optional[[]LineInput] `json:"lines"`
	Version      *int                        `json:"version"`
}

func errDocNotFound() error { return apperr.NotFound("Stock document not found.") }

func errStatus(d Document, action string) error {
	return apperr.Conflict("INVALID_STATUS", fmt.Sprintf("This %s is %s, so it can't be %s.",
		strings.ReplaceAll(d.Type, "_", " "), strings.ReplaceAll(d.Status, "_", " "), action))
}

func draftRef(id uuid.UUID) string {
	s := strings.ReplaceAll(id.String(), "-", "")
	return "DRAFT-" + strings.ToUpper(s[len(s)-6:])
}

const docSelect = `SELECT d.id, d.type, d.number, b.id, b.name, b.code, tb.id, tb.name, tb.code, d.document_date,
	d.status, d.reason, d.notes, d.decision_note,
	CASE WHEN rq.id IS NULL THEN NULL ELSE json_build_object('id', rq.id, 'number', rq.number, 'status', rq.status) END,
	(SELECT json_build_object('id', f.id, 'number', f.number, 'status', f.status) FROM stock_documents f
	 WHERE f.request_id = d.id LIMIT 1),
	(SELECT count(*) FROM stock_document_lines l WHERE l.document_id = d.id),
	cu.id, cu.name, d.created_at, pu.id, pu.name, d.posted_at, ru.id, ru.name, d.received_at,
	du.id, du.name, d.decided_at, d.updated_at, d.version
	FROM stock_documents d
	JOIN branches b ON b.id = d.branch_id
	LEFT JOIN branches tb ON tb.id = d.to_branch_id
	LEFT JOIN stock_documents rq ON rq.id = d.request_id
	JOIN users cu ON cu.id = d.created_by
	LEFT JOIN users pu ON pu.id = d.posted_by
	LEFT JOIN users ru ON ru.id = d.received_by
	LEFT JOIN users du ON du.id = d.decided_by`

func optRef(id *uuid.UUID, name *string) *Ref {
	if id == nil || name == nil {
		return nil
	}
	return &Ref{ID: *id, Name: *name}
}

func scanDocument(row pgx.Row) (Document, error) {
	var (
		d                   Document
		date                time.Time
		toID                *uuid.UUID
		toName, toCode      *string
		pID, rID, dID       *uuid.UUID
		pName, rName, dName *string
	)
	err := row.Scan(&d.ID, &d.Type, &d.Number, &d.Branch.ID, &d.Branch.Name, &d.Branch.Code, &toID, &toName, &toCode,
		&date, &d.Status, &d.Reason, &d.Notes, &d.DecisionNote, &d.Request, &d.Fulfilment, &d.LineCount,
		&d.CreatedBy.ID, &d.CreatedBy.Name, &d.CreatedAt, &pID, &pName, &d.PostedAt, &rID, &rName, &d.ReceivedAt,
		&dID, &dName, &d.DecidedAt, &d.UpdatedAt, &d.Version)
	if err != nil {
		return d, err
	}
	d.DocumentDate = date.Format(dateLayout)
	d.DraftRef = draftRef(d.ID)
	if toID != nil && toName != nil && toCode != nil {
		d.ToBranch = &BranchRef{ID: *toID, Name: *toName, Code: *toCode}
	}
	d.PostedBy, d.ReceivedBy, d.DecidedBy = optRef(pID, pName), optRef(rID, rName), optRef(dID, dName)
	return d, nil
}

func loadLines(ctx context.Context, tx pgx.Tx, docID uuid.UUID) ([]DocLine, error) {
	rows, err := tx.Query(ctx, `SELECT l.id, l.position, l.qty::text, l.direction, l.note,
		v.id, v.sku, v.name, p.id, p.name, u.code, u.decimals_allowed
		FROM stock_document_lines l
		JOIN product_variants v ON v.id = l.variant_id
		JOIN products p ON p.id = v.product_id
		JOIN units u ON u.id = p.unit_id
		WHERE l.document_id = $1 ORDER BY l.position`, docID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DocLine, error) {
		var (
			l   DocLine
			qty string
		)
		err := r.Scan(&l.ID, &l.Position, &qty, &l.Direction, &l.Note, &l.Variant.ID, &l.Variant.SKU, &l.Variant.Name,
			&l.Variant.ProductID, &l.Variant.ProductName, &l.Variant.Unit.Code, &l.Variant.Unit.DecimalsAllowed)
		l.Qty = money.FormatDB(qty)
		return l, err
	})
}

// loadDocument reads a document with its lines. lock takes the row lock for a state change.
func loadDocument(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (Document, error) {
	if lock {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM stock_documents WHERE id = $1 FOR UPDATE`, id); err != nil {
			return Document{}, err
		}
	}
	d, err := scanDocument(tx.QueryRow(ctx, docSelect+` WHERE d.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return d, errDocNotFound()
	}
	if err != nil {
		return d, err
	}
	d.Lines, err = loadLines(ctx, tx, id)
	return d, err
}

// canView: the caller may see stock in the document's branch or its counterpart.
func canView(ctx context.Context, d Document) bool {
	if allowedIn(ctx, permissions.StockView, d.Branch.ID) {
		return true
	}
	return d.ToBranch != nil && allowedIn(ctx, permissions.StockView, d.ToBranch.ID)
}

// ─────────────────────────────── Reading ───────────────────────────────

var DocumentListSpec = listq.Spec{
	Sorts: map[string]string{
		"created_at": "d.created_at", "document_date": "d.document_date", "number": "d.number", "status": "d.status",
	},
	DefaultSort: "-created_at",
	IDColumn:    "d.id",
}

type DocumentFilter struct {
	Types    []string
	Statuses []string
	BranchID *uuid.UUID // either side of a transfer or request
}

func (s *Service) Documents(ctx context.Context, p listq.Params, f DocumentFilter) ([]Document, listq.Meta, error) {
	var w listq.Where
	if ids := branchFilter(ctx); ids != nil {
		w.Add("(d.branch_id = ANY(?) OR d.to_branch_id = ANY(?))", ids, ids)
	}
	if len(f.Types) > 0 {
		w.Add("d.type = ANY(?)", f.Types)
	}
	if len(f.Statuses) > 0 {
		w.Add("d.status = ANY(?)", f.Statuses)
	}
	if f.BranchID != nil {
		w.Add("(d.branch_id = ? OR d.to_branch_id = ?)", *f.BranchID, *f.BranchID)
	}
	if p.Q != "" {
		w.Add("d.number ILIKE ?", listq.LikePattern(p.Q))
	}
	out := []Document{}
	var total int
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM stock_documents d `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, docSelect+` `+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset,
			w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Document, error) { return scanDocument(r) })
		return err
	})
	return out, p.Meta(total), err
}

func (s *Service) Document(ctx context.Context, id uuid.UUID) (Document, error) {
	var d Document
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		d, err = loadDocument(ctx, tx, id, false)
		if err == nil && !canView(ctx, d) {
			err = errDocNotFound()
		}
		return err
	})
	return d, err
}

// ─────────────────────────────── Drafts ────────────────────────────────

type cleanLine struct {
	variantID uuid.UUID
	qty       decimal.Decimal
	direction string
	note      string
}

// validateLines checks lines against the catalogue: active variants of
// stock-tracked products, quantities within the unit's decimals, no repeats.
func validateLines(ctx context.Context, tx pgx.Tx, docType string, in []LineInput, f httpx.FieldErrors) ([]cleanLine, error) {
	if len(in) > maxLines {
		f.Add("lines", fmt.Sprintf("Use at most %d lines.", maxLines))
		return nil, nil
	}
	ids := make([]uuid.UUID, 0, len(in))
	for _, l := range in {
		ids = append(ids, l.VariantID)
	}
	type variantFacts struct {
		decimals int32
		tracked  bool
		archived bool
	}
	facts := map[uuid.UUID]variantFacts{}
	rows, err := tx.Query(ctx, `SELECT v.id, u.decimals_allowed, p.track_stock,
		v.archived_at IS NOT NULL OR p.archived_at IS NOT NULL
		FROM product_variants v JOIN products p ON p.id = v.product_id JOIN units u ON u.id = p.unit_id
		WHERE v.id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var (
			id uuid.UUID
			vf variantFacts
		)
		if err := rows.Scan(&id, &vf.decimals, &vf.tracked, &vf.archived); err != nil {
			rows.Close()
			return nil, err
		}
		facts[id] = vf
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := make([]cleanLine, 0, len(in))
	seen := map[string]bool{}
	for i, l := range in {
		field := func(name string) string { return fmt.Sprintf("lines[%d].%s", i, name) }
		vf, ok := facts[l.VariantID]
		switch {
		case !ok:
			f.Add(field("variant_id"), "Item not found.")
		case vf.archived:
			f.Add(field("variant_id"), "This item is archived.")
		case !vf.tracked:
			f.Add(field("variant_id"), "This product doesn't track stock.")
		}
		dir := fixedDirection[docType]
		if dir == "" {
			dir = l.Direction
			if dir != "in" && dir != "out" {
				f.Add(field("direction"), "Use in or out.")
			}
		} else if l.Direction != "" && l.Direction != dir {
			f.Add(field("direction"), fmt.Sprintf("Lines of this document are always %q.", dir))
		}
		qty, err := money.Parse(l.Qty, money.Spec{MaxScale: 4, Max: &maxQty})
		switch {
		case err != nil:
			f.Add(field("qty"), err.Error())
		case !qty.IsPositive():
			f.Add(field("qty"), "Enter a quantity above zero.")
		case ok && !qty.Equal(qty.Truncate(vf.decimals)):
			if vf.decimals == 0 {
				f.Add(field("qty"), "This item is counted in whole units.")
			} else {
				f.Add(field("qty"), fmt.Sprintf("Use at most %d decimals for this unit.", vf.decimals))
			}
		}
		note := strings.TrimSpace(l.Note)
		if len([]rune(note)) > 200 {
			f.Add(field("note"), "Use at most 200 characters.")
		}
		key := l.VariantID.String() + dir
		if seen[key] {
			f.Add(field("variant_id"), "This item is already on the document.")
		}
		seen[key] = true
		out = append(out, cleanLine{variantID: l.VariantID, qty: qty, direction: dir, note: note})
	}
	return out, nil
}

func saveLines(ctx context.Context, tx pgx.Tx, docID uuid.UUID, lines []cleanLine) error {
	if _, err := tx.Exec(ctx, `DELETE FROM stock_document_lines WHERE document_id = $1`, docID); err != nil {
		return err
	}
	t := tc(ctx)
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO stock_document_lines (id, tenant_id, document_id, position, variant_id, qty,
			direction, note) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			uuid.Must(uuid.NewV7()), t.TenantID, docID, i, l.variantID, l.qty, l.direction, l.note); err != nil {
			return err
		}
	}
	return nil
}

type headerFields struct {
	toBranchID   *uuid.UUID
	documentDate *string
	reason       string
	notes        string
}

// validateHeader checks the counterpart branch, date and texts. It returns the date to store.
func validateHeader(ctx context.Context, tx pgx.Tx, docType string, branch branchInfo, h headerFields, f httpx.FieldErrors) (time.Time, error) {
	twoBranches := docType == DocTransfer || docType == DocRequest
	switch {
	case twoBranches && h.toBranchID == nil:
		f.Add("to_branch_id", map[string]string{DocTransfer: "Choose the branch receiving the stock.",
			DocRequest: "Choose the branch to ask for stock."}[docType])
	case twoBranches && *h.toBranchID == branch.ID:
		f.Add("to_branch_id", "Choose a different branch.")
	case twoBranches:
		to, err := loadBranch(ctx, tx, *h.toBranchID, "to_branch_id")
		if err != nil {
			var ae *apperr.Error
			if errors.As(err, &ae) {
				f.Add("to_branch_id", "Branch not found.")
			} else {
				return time.Time{}, err
			}
		} else if to.Archived {
			f.Add("to_branch_id", "This branch is archived.")
		}
	case h.toBranchID != nil:
		f.Add("to_branch_id", "Only transfers and requests have a second branch.")
	}
	if len([]rune(h.reason)) > 500 {
		f.Add("reason", "Use at most 500 characters.")
	}
	if len([]rune(h.notes)) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	today, err := branchToday(ctx, tx, branch.ID)
	if err != nil {
		return time.Time{}, err
	}
	if h.documentDate == nil {
		return today, nil
	}
	d, perr := time.Parse(dateLayout, strings.TrimSpace(*h.documentDate))
	switch {
	case perr != nil:
		f.Add("document_date", "Use a date like 2026-04-01.")
	case d.After(today):
		f.Add("document_date", "The date can't be in the future.")
	}
	return d, nil
}

func (s *Service) CreateDocument(ctx context.Context, in DocumentInput) (Document, error) {
	if !contains(DocTypes, in.Type) {
		return Document{}, rowops.FieldErr("type", "Use opening, adjustment, damage, production, transfer or request.")
	}
	if !allowedIn(ctx, permissions.StockDocManage, in.BranchID) {
		return Document{}, errBranchDenied()
	}
	var out Document
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		branch, err := loadBranch(ctx, tx, in.BranchID, "branch_id")
		if err != nil {
			return err
		}
		f := httpx.FieldErrors{}
		if branch.Archived {
			f.Add("branch_id", "This branch is archived.")
		}
		reason, notes := strings.TrimSpace(in.Reason), strings.TrimSpace(in.Notes)
		date, err := validateHeader(ctx, tx, in.Type, branch,
			headerFields{toBranchID: in.ToBranchID, documentDate: in.DocumentDate, reason: reason, notes: notes}, f)
		if err != nil {
			return err
		}
		lines, err := validateLines(ctx, tx, in.Type, in.Lines, f)
		if err != nil {
			return err
		}
		if err := f.Err(); err != nil {
			return err
		}
		t := tc(ctx)
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO stock_documents (id, tenant_id, type, business_entity_id, branch_id,
			to_branch_id, document_date, reason, notes, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
			id, t.TenantID, in.Type, branch.EntityID, branch.ID, in.ToBranchID, date, reason, notes, t.UserID); err != nil {
			return err
		}
		if err := saveLines(ctx, tx, id, lines); err != nil {
			return err
		}
		out, err = loadDocument(ctx, tx, id, false)
		return err
	})
	return out, err
}

func (s *Service) UpdateDocument(ctx context.Context, id uuid.UUID, in DocumentPatch) (Document, error) {
	if in.Version == nil {
		return Document{}, rowops.FieldErr("version", "Send the version you loaded.")
	}
	var out Document
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		d, err := loadDocument(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canView(ctx, d) {
			return errDocNotFound()
		}
		if !allowedIn(ctx, permissions.StockDocManage, d.Branch.ID) {
			return errBranchDenied()
		}
		if d.Status != "draft" {
			return errStatus(d, "edited")
		}
		if d.Version != *in.Version {
			return rowops.ErrVersion()
		}
		branch, err := loadBranch(ctx, tx, d.Branch.ID, "branch_id")
		if err != nil {
			return err
		}
		h := headerFields{reason: d.Reason, notes: d.Notes, documentDate: &d.DocumentDate}
		if d.ToBranch != nil {
			h.toBranchID = &d.ToBranch.ID
		}
		if in.ToBranchID.Set {
			h.toBranchID = in.ToBranchID.Ptr()
		}
		if in.DocumentDate.Set {
			h.documentDate = in.DocumentDate.Ptr()
		}
		if v := in.Reason.Ptr(); in.Reason.Set && v != nil {
			h.reason = strings.TrimSpace(*v)
		}
		if v := in.Notes.Ptr(); in.Notes.Set && v != nil {
			h.notes = strings.TrimSpace(*v)
		}
		f := httpx.FieldErrors{}
		date, err := validateHeader(ctx, tx, d.Type, branch, h, f)
		if err != nil {
			return err
		}
		var lines []cleanLine
		if in.Lines.Set {
			var raw []LineInput
			if v := in.Lines.Ptr(); v != nil {
				raw = *v
			}
			if lines, err = validateLines(ctx, tx, d.Type, raw, f); err != nil {
				return err
			}
		}
		if err := f.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE stock_documents SET to_branch_id = $2, document_date = $3, reason = $4,
			notes = $5, version = version + 1 WHERE id = $1`, id, h.toBranchID, date, h.reason, h.notes); err != nil {
			return err
		}
		if in.Lines.Set {
			if err := saveLines(ctx, tx, id, lines); err != nil {
				return err
			}
		}
		out, err = loadDocument(ctx, tx, id, false)
		return err
	})
	return out, err
}

// DeleteDocument removes an unposted draft. Deleting the transfer drafted to
// fulfil a request puts the request back to "submitted".
func (s *Service) DeleteDocument(ctx context.Context, id uuid.UUID) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		d, err := loadDocument(ctx, tx, id, true)
		if err != nil {
			return err
		}
		if !canView(ctx, d) {
			return errDocNotFound()
		}
		if !allowedIn(ctx, permissions.StockDocManage, d.Branch.ID) {
			return errBranchDenied()
		}
		if d.Status != "draft" {
			return errStatus(d, "deleted")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM stock_documents WHERE id = $1`, id); err != nil {
			return err
		}
		if d.Request != nil {
			if _, err := tx.Exec(ctx, `UPDATE stock_documents SET status = 'submitted', decided_by = NULL,
				decided_at = NULL, version = version + 1 WHERE id = $1 AND status = 'fulfilled'`, d.Request.ID); err != nil {
				return err
			}
		}
		return nil
	})
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
