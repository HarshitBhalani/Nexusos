// Package customers manages customers, customer groups (A6), contacts,
// addresses and the customer approval workflow (doc 05 §3).
package customers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/org"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/listq"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
	"github.com/nexusos/nexusos/server/internal/shared/validate"
)

type Service struct{ tx *database.TxManager }

func NewService(tx *database.TxManager) *Service { return &Service{tx: tx} }

var (
	tc           = rowops.Tenancy
	fieldErr     = rowops.FieldErr
	record       = rowops.Record
	checkVersion = rowops.CheckVersion
	setArchived  = rowops.SetArchived
)

// Caller carries the permissions that change behaviour inside the service.
type Caller struct {
	// CanApprove: new customers are approved immediately, and credit terms
	// and opening balances of approved customers may be changed.
	CanApprove bool
}

// OpeningBalance may be negative (an advance held for the customer).
var openingBalanceSpec = money.Spec{MaxScale: 2, AllowNegative: true}

func runes(s string) int      { return utf8.RuneCountInString(s) }
func trimmed(s string) string { return strings.TrimSpace(s) }
func dbMoney(d *decimal.Decimal) *string {
	if d == nil {
		return nil
	}
	s := d.String()
	return &s
}

func fmtMoney(s *string) *string {
	if s == nil {
		return nil
	}
	v := money.FormatDB(*s)
	return &v
}

func parseMoneyPtr(s *string, spec money.Spec, field string, f httpx.FieldErrors) *decimal.Decimal {
	if s == nil {
		return nil
	}
	d, err := money.Parse(*s, spec)
	if err != nil {
		f.Add(field, err.Error())
		return nil
	}
	return &d
}

// ───────────────────────────── Types ─────────────────────────────

type CustomerRef struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
}

type GroupRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type Customer struct {
	ID              uuid.UUID  `json:"id"`
	Code            string     `json:"code"`
	Name            string     `json:"name"`
	LegalName       string     `json:"legal_name"`
	Type            string     `json:"type"`
	Group           *GroupRef  `json:"group"`
	IsGroupBilling  bool       `json:"is_group_billing_account"`
	PriceGroup      *GroupRef  `json:"price_group"`
	Phone           *string    `json:"phone"`
	Email           *string    `json:"email"`
	GSTRegistration string     `json:"gst_registration"`
	GSTIN           *string    `json:"gstin"`
	StateCode       *string    `json:"state_code"`
	CreditLimit     *string    `json:"credit_limit"`
	CreditDays      *int       `json:"credit_days"`
	OpeningBalance  string     `json:"opening_balance"`
	ApprovalStatus  string     `json:"approval_status"`
	ApprovalNote    string     `json:"approval_note"`
	ReviewedBy      *uuid.UUID `json:"reviewed_by"`
	ReviewedAt      *time.Time `json:"reviewed_at"`
	Status          string     `json:"status"`
	Notes           string     `json:"notes"`
	ArchivedAt      *time.Time `json:"archived_at"`
	CreatedBy       *uuid.UUID `json:"created_by"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
	Version         int        `json:"version"`
	Contacts        []Contact  `json:"contacts"`
	Addresses       []Address  `json:"addresses"`
}

type CreateInput struct {
	Code            *string        `json:"code"`
	Name            string         `json:"name"`
	LegalName       *string        `json:"legal_name"`
	Type            *string        `json:"type"`
	GroupID         *uuid.UUID     `json:"group_id"`
	PriceGroupID    *uuid.UUID     `json:"price_group_id"`
	Phone           *string        `json:"phone"`
	Email           *string        `json:"email"`
	GSTRegistration *string        `json:"gst_registration"`
	GSTIN           *string        `json:"gstin"`
	StateCode       *string        `json:"state_code"`
	CreditLimit     *string        `json:"credit_limit"`
	CreditDays      *int           `json:"credit_days"`
	OpeningBalance  *string        `json:"opening_balance"`
	Status          *string        `json:"status"`
	Notes           *string        `json:"notes"`
	Contacts        []ContactInput `json:"contacts"`
	Addresses       []AddressInput `json:"addresses"`
}

// Patch changes only the fields present; null clears a nullable field.
type Patch struct {
	Name            httpx.Optional[string]    `json:"name"`
	LegalName       httpx.Optional[string]    `json:"legal_name"`
	Type            httpx.Optional[string]    `json:"type"`
	GroupID         httpx.Optional[uuid.UUID] `json:"group_id"`
	PriceGroupID    httpx.Optional[uuid.UUID] `json:"price_group_id"`
	Phone           httpx.Optional[string]    `json:"phone"`
	Email           httpx.Optional[string]    `json:"email"`
	GSTRegistration httpx.Optional[string]    `json:"gst_registration"`
	GSTIN           httpx.Optional[string]    `json:"gstin"`
	StateCode       httpx.Optional[string]    `json:"state_code"`
	CreditLimit     httpx.Optional[string]    `json:"credit_limit"`
	CreditDays      httpx.Optional[int]       `json:"credit_days"`
	OpeningBalance  httpx.Optional[string]    `json:"opening_balance"`
	Status          httpx.Optional[string]    `json:"status"`
	Notes           httpx.Optional[string]    `json:"notes"`
	Version         *int                      `json:"version"`
}

// fields is the full editable state, validated as a whole.
type fields struct {
	name, legalName, typ string
	groupID              *uuid.UUID
	priceGroupID         *uuid.UUID
	phone, email         *string
	gstReg               string
	gstin, stateCode     *string
	creditLimit          *decimal.Decimal
	creditDays           *int
	opening              decimal.Decimal
	status, notes        string
}

var (
	codePattern      = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,19}$`)
	stateCodePattern = regexp.MustCompile(`^[0-9]{2}$`)
)

func validStateCode(s string) bool {
	if !stateCodePattern.MatchString(s) {
		return false
	}
	n, _ := strconv.Atoi(s)
	return (n >= 1 && n <= 38) || n == 97
}

func optText(p *string) *string {
	if p == nil {
		return nil
	}
	v := strings.TrimSpace(*p)
	if v == "" {
		return nil
	}
	return &v
}

func (c *fields) validate(f httpx.FieldErrors) {
	c.name, c.legalName, c.notes = trimmed(c.name), trimmed(c.legalName), trimmed(c.notes)
	if n := runes(c.name); n < 1 || n > 200 {
		f.Add("name", "Use 1–200 characters.")
	}
	if runes(c.legalName) > 200 {
		f.Add("legal_name", "Use at most 200 characters.")
	}
	if runes(c.notes) > 2000 {
		f.Add("notes", "Use at most 2000 characters.")
	}
	if c.typ != "retail" && c.typ != "business" {
		f.Add("type", "Use retail or business.")
	}
	if c.status != "active" && c.status != "inactive" {
		f.Add("status", "Use active or inactive.")
	}
	if c.phone = optText(c.phone); c.phone != nil {
		if p, ok := validate.Phone(*c.phone); ok {
			c.phone = &p
		} else {
			f.Add("phone", "Enter 7–15 digits, optionally starting with +.")
		}
	}
	if c.email = optText(c.email); c.email != nil {
		if e, ok := validate.Email(*c.email); ok {
			c.email = &e
		} else {
			f.Add("email", "Enter a valid email address.")
		}
	}
	if c.creditDays != nil && (*c.creditDays < 0 || *c.creditDays > 365) {
		f.Add("credit_days", "Use 0–365 days.")
	}

	// GST: registered, composition and SEZ customers need a GSTIN, whose first
	// two digits are the state; unregistered customers have none.
	c.gstin, c.stateCode = optText(c.gstin), optText(c.stateCode)
	if c.gstin != nil {
		g := strings.ToUpper(*c.gstin)
		c.gstin = &g
	}
	switch c.gstReg {
	case "unregistered":
		if c.gstin != nil {
			f.Add("gstin", "Unregistered customers have no GSTIN. Change the GST registration or remove the GSTIN.")
		}
		if c.stateCode != nil && !validStateCode(*c.stateCode) {
			f.Add("state_code", "Use a two-digit GST state code, e.g. 27.")
		}
	case "registered", "composition", "sez":
		if c.gstin == nil {
			f.Add("gstin", "Enter the customer's GSTIN.")
			break
		}
		state, ok := org.ValidGSTIN(*c.gstin)
		if !ok {
			f.Add("gstin", "This GSTIN is not valid. Check for typing mistakes.")
			break
		}
		if c.stateCode != nil && *c.stateCode != state {
			f.Add("state_code", "The state must match the GSTIN ("+state+").")
		}
		c.stateCode = &state
	default:
		f.Add("gst_registration", "Use registered, unregistered, composition or sez.")
	}
}

// ───────────────────────────── Reads ─────────────────────────────

const customerCols = `c.id, c.code, c.name, c.legal_name, c.type, c.phone, c.email, c.gst_registration, c.gstin, c.state_code,
	c.credit_limit::text, c.credit_days, c.opening_balance::text, c.approval_status, c.approval_note, c.reviewed_by, c.reviewed_at,
	c.status, c.notes, c.archived_at, c.created_by, c.created_at, c.updated_at, c.version,
	g.id, g.name, (g.parent_customer_id IS NOT NULL AND g.parent_customer_id = c.id),
	pg.id, pg.name`

func scanCustomer(row pgx.Row) (Customer, error) {
	var (
		c         Customer
		limit     *string
		days      *int16
		opening   string
		gid       *uuid.UUID
		gname     *string
		isBilling *bool
		pgid      *uuid.UUID
		pgname    *string
	)
	err := row.Scan(&c.ID, &c.Code, &c.Name, &c.LegalName, &c.Type, &c.Phone, &c.Email, &c.GSTRegistration, &c.GSTIN, &c.StateCode,
		&limit, &days, &opening, &c.ApprovalStatus, &c.ApprovalNote, &c.ReviewedBy, &c.ReviewedAt,
		&c.Status, &c.Notes, &c.ArchivedAt, &c.CreatedBy, &c.CreatedAt, &c.UpdatedAt, &c.Version,
		&gid, &gname, &isBilling, &pgid, &pgname)
	if err != nil {
		return c, err
	}
	c.CreditLimit = fmtMoney(limit)
	if days != nil {
		d := int(*days)
		c.CreditDays = &d
	}
	c.OpeningBalance = money.FormatDB(opening)
	if gid != nil {
		c.Group = &GroupRef{ID: *gid, Name: *gname}
	}
	c.IsGroupBilling = isBilling != nil && *isBilling
	if pgid != nil {
		c.PriceGroup = &GroupRef{ID: *pgid, Name: *pgname}
	}
	return c, nil
}

func loadCustomer(ctx context.Context, tx pgx.Tx, id uuid.UUID) (Customer, error) {
	c, err := scanCustomer(tx.QueryRow(ctx, `SELECT `+customerCols+` FROM customers c
		LEFT JOIN customer_groups g ON g.id = c.group_id
		LEFT JOIN price_groups pg ON pg.id = c.price_group_id WHERE c.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apperr.NotFound("Customer not found.")
	}
	if err != nil {
		return c, err
	}
	if c.Contacts, err = loadContacts(ctx, tx, id); err != nil {
		return c, err
	}
	c.Addresses, err = loadAddresses(ctx, tx, id)
	return c, err
}

func (s *Service) Customer(ctx context.Context, id uuid.UUID) (Customer, error) {
	var c Customer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) (err error) {
		c, err = loadCustomer(ctx, tx, id)
		return err
	})
	return c, err
}

// ListItem is a customer row in lists (no contacts or addresses).
type ListItem struct {
	ID              uuid.UUID  `json:"id"`
	Code            string     `json:"code"`
	Name            string     `json:"name"`
	Type            string     `json:"type"`
	Group           *GroupRef  `json:"group"`
	PriceGroup      *GroupRef  `json:"price_group"`
	Phone           *string    `json:"phone"`
	Email           *string    `json:"email"`
	GSTRegistration string     `json:"gst_registration"`
	GSTIN           *string    `json:"gstin"`
	StateCode       *string    `json:"state_code"`
	CreditLimit     *string    `json:"credit_limit"`
	ApprovalStatus  string     `json:"approval_status"`
	Status          string     `json:"status"`
	ArchivedAt      *time.Time `json:"archived_at"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

var ListSpec = listq.Spec{
	Sorts: map[string]string{
		"name": "lower(c.name)", "code": "c.code", "created_at": "c.created_at", "updated_at": "c.updated_at",
	},
	DefaultSort: "name",
	IDColumn:    "c.id",
}

type Filter struct {
	Type            []string
	GroupID         *uuid.UUID
	PriceGroupID    *uuid.UUID
	ApprovalStatus  []string
	GSTRegistration []string
	Status          []string
	IncludeArchived bool
	ArchivedOnly    bool
}

func (s *Service) List(ctx context.Context, p listq.Params, f Filter) ([]ListItem, listq.Meta, error) {
	var w listq.Where
	switch {
	case f.ArchivedOnly:
		w.Add("c.archived_at IS NOT NULL")
	case !f.IncludeArchived:
		w.Add("c.archived_at IS NULL")
	}
	if len(f.Type) > 0 {
		w.Add("c.type = ANY(?)", f.Type)
	}
	if f.GroupID != nil {
		w.Add("c.group_id = ?", *f.GroupID)
	}
	if f.PriceGroupID != nil {
		w.Add("c.price_group_id = ?", *f.PriceGroupID)
	}
	if len(f.ApprovalStatus) > 0 {
		w.Add("c.approval_status = ANY(?)", f.ApprovalStatus)
	}
	if len(f.GSTRegistration) > 0 {
		w.Add("c.gst_registration = ANY(?)", f.GSTRegistration)
	}
	if len(f.Status) > 0 {
		w.Add("c.status = ANY(?)", f.Status)
	}
	if p.Q != "" {
		like := listq.LikePattern(p.Q)
		digits, _ := validate.Phone(p.Q)
		w.Add(`(c.name ILIKE ? OR c.legal_name ILIKE ? OR c.code ILIKE ? OR c.email ILIKE ? OR c.gstin = ? OR c.phone LIKE ?)`,
			like, like, like, like, strings.ToUpper(p.Q), listq.LikePattern(digits))
	}
	var (
		out   = []ListItem{}
		total int
	)
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM customers c `+w.SQL(), w.Args()...).Scan(&total); err != nil {
			return err
		}
		limit, offset := w.Arg(p.Limit()), w.Arg(p.Offset())
		rows, err := tx.Query(ctx, `
			SELECT c.id, c.code, c.name, c.type, g.id, g.name, c.phone, c.email, c.gst_registration, c.gstin, c.state_code,
			       c.credit_limit::text, c.approval_status, c.status, c.archived_at, c.created_at, c.updated_at, pg.id, pg.name
			FROM customers c LEFT JOIN customer_groups g ON g.id = c.group_id LEFT JOIN price_groups pg ON pg.id = c.price_group_id
			`+w.SQL()+` ORDER BY `+p.OrderBy()+` LIMIT `+limit+` OFFSET `+offset, w.Args()...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ListItem, error) {
			var (
				it     ListItem
				gid    *uuid.UUID
				gname  *string
				limit  *string
				pgid   *uuid.UUID
				pgname *string
			)
			err := r.Scan(&it.ID, &it.Code, &it.Name, &it.Type, &gid, &gname, &it.Phone, &it.Email, &it.GSTRegistration,
				&it.GSTIN, &it.StateCode, &limit, &it.ApprovalStatus, &it.Status, &it.ArchivedAt, &it.CreatedAt, &it.UpdatedAt, &pgid, &pgname)
			if pgid != nil {
				it.PriceGroup = &GroupRef{ID: *pgid, Name: *pgname}
			}
			if gid != nil {
				it.Group = &GroupRef{ID: *gid, Name: *gname}
			}
			it.CreditLimit = fmtMoney(limit)
			return it, err
		})
		return err
	})
	return out, p.Meta(total), err
}

// ───────────────────────────── Writes ─────────────────────────────

func customerWriteErr(err error, code string) error {
	if database.IsUniqueViolation(err, "customers_code_uq") {
		return apperr.Conflict("DUPLICATE_CODE", "Another customer already uses this code.").
			WithDetails(map[string]any{"code": code})
	}
	return err
}

// nextCode allocates the next free generated code (C00001, C00002, ...),
// skipping codes that were entered by hand.
func nextCode(ctx context.Context, tx pgx.Tx) (string, error) {
	for range 100 {
		var n int64
		err := tx.QueryRow(ctx, `
			INSERT INTO tenant_counters (tenant_id, key, next_value) VALUES ($1, 'customer_code', 2)
			ON CONFLICT (tenant_id, key) DO UPDATE SET next_value = tenant_counters.next_value + 1
			RETURNING next_value - 1`, tc(ctx).TenantID).Scan(&n)
		if err != nil {
			return "", err
		}
		code := fmt.Sprintf("C%05d", n)
		var taken bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM customers WHERE code = $1)`, code).Scan(&taken); err != nil {
			return "", err
		}
		if !taken {
			return code, nil
		}
	}
	return "", errors.New("customers: no free generated code after 100 attempts")
}

// checkGroup verifies that a group exists and is live.
func checkGroup(ctx context.Context, tx pgx.Tx, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	var archived *time.Time
	err := tx.QueryRow(ctx, `SELECT archived_at FROM customer_groups WHERE id = $1`, *id).Scan(&archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return fieldErr("group_id", "Customer group not found.")
	}
	if err != nil {
		return err
	}
	if archived != nil {
		return fieldErr("group_id", "This customer group is archived.")
	}
	return nil
}

func (s *Service) Create(ctx context.Context, in CreateInput, c Caller) (Customer, error) {
	f := httpx.FieldErrors{}
	cf := fields{name: in.Name, typ: "retail", groupID: in.GroupID, priceGroupID: in.PriceGroupID, phone: in.Phone, email: in.Email,
		gstReg: "unregistered", gstin: in.GSTIN, stateCode: in.StateCode, creditDays: in.CreditDays, status: "active"}
	if in.LegalName != nil {
		cf.legalName = *in.LegalName
	}
	if in.Type != nil {
		cf.typ = *in.Type
	}
	if in.GSTRegistration != nil {
		cf.gstReg = *in.GSTRegistration
	}
	if in.Status != nil {
		cf.status = *in.Status
	}
	if in.Notes != nil {
		cf.notes = *in.Notes
	}
	cf.creditLimit = parseMoneyPtr(in.CreditLimit, money.Price, "credit_limit", f)
	if d := parseMoneyPtr(in.OpeningBalance, openingBalanceSpec, "opening_balance", f); d != nil {
		cf.opening = *d
	}
	cf.validate(f)
	var code string
	if in.Code != nil && trimmed(*in.Code) != "" {
		code = strings.ToUpper(trimmed(*in.Code))
		if !codePattern.MatchString(code) {
			f.Add("code", "Use 1–20 letters, digits or hyphens.")
		}
	}
	contacts := validateContacts(in.Contacts, f)
	addresses := validateAddresses(in.Addresses, f)
	if err := f.Err(); err != nil {
		return Customer{}, err
	}

	var out Customer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := tc(ctx)
		if err := checkGroup(ctx, tx, cf.groupID); err != nil {
			return err
		}
		if err := checkPriceGroup(ctx, tx, cf.priceGroupID); err != nil {
			return err
		}
		if code == "" {
			var err error
			if code, err = nextCode(ctx, tx); err != nil {
				return err
			}
		}
		status, reviewedBy, reviewedAt := "pending", (*uuid.UUID)(nil), (*time.Time)(nil)
		if c.CanApprove {
			now := time.Now()
			status, reviewedBy, reviewedAt = "approved", &t.UserID, &now
		}
		id := uuid.Must(uuid.NewV7())
		_, err := tx.Exec(ctx, `INSERT INTO customers (id, tenant_id, code, name, legal_name, type, group_id, phone, email,
				gst_registration, gstin, state_code, credit_limit, credit_days, opening_balance, approval_status,
				reviewed_by, reviewed_at, status, notes, created_by, updated_by, price_group_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13::numeric, $14, $15::numeric, $16, $17, $18, $19, $20, $21, $21, $22)`,
			id, t.TenantID, code, cf.name, cf.legalName, cf.typ, cf.groupID, cf.phone, cf.email,
			cf.gstReg, cf.gstin, cf.stateCode, dbMoney(cf.creditLimit), cf.creditDays, cf.opening.String(), status,
			reviewedBy, reviewedAt, cf.status, cf.notes, t.UserID, cf.priceGroupID)
		if err != nil {
			return customerWriteErr(err, code)
		}
		for i := range contacts {
			if err := insertContact(ctx, tx, uuid.Must(uuid.NewV7()), id, contacts[i]); err != nil {
				return err
			}
		}
		for i := range addresses {
			if err := insertAddress(ctx, tx, id, addresses[i]); err != nil {
				return err
			}
		}
		if out, err = loadCustomer(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "customer.created", "customer", id, nil, out)
	})
	return out, err
}

func toFields(c Customer) fields {
	cf := fields{name: c.Name, legalName: c.LegalName, typ: c.Type, phone: c.Phone, email: c.Email,
		gstReg: c.GSTRegistration, gstin: c.GSTIN, stateCode: c.StateCode, creditDays: c.CreditDays,
		opening: decimal.RequireFromString(c.OpeningBalance), status: c.Status, notes: c.Notes}
	if c.Group != nil {
		id := c.Group.ID
		cf.groupID = &id
	}
	if c.CreditLimit != nil {
		d := decimal.RequireFromString(*c.CreditLimit)
		cf.creditLimit = &d
	}
	if c.PriceGroup != nil {
		id := c.PriceGroup.ID
		cf.priceGroupID = &id
	}
	return cf
}

// checkPriceGroup verifies that a price group exists and is live.
func checkPriceGroup(ctx context.Context, tx pgx.Tx, id *uuid.UUID) error {
	if id == nil {
		return nil
	}
	var archived *time.Time
	err := tx.QueryRow(ctx, `SELECT archived_at FROM price_groups WHERE id = $1`, *id).Scan(&archived)
	if errors.Is(err, pgx.ErrNoRows) {
		return fieldErr("price_group_id", "Price group not found.")
	}
	if err != nil {
		return err
	}
	if archived != nil {
		return fieldErr("price_group_id", "This price group is archived.")
	}
	return nil
}

func required[T any](o httpx.Optional[T], dst *T, field string, f httpx.FieldErrors) {
	if !o.Set {
		return
	}
	if o.Null {
		f.Add(field, "This field can't be empty.")
		return
	}
	*dst = o.Value
}

func eqDec(a, b *decimal.Decimal) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func eqInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Service) Update(ctx context.Context, id uuid.UUID, in Patch, c Caller) (Customer, error) {
	if in.Version == nil {
		return Customer{}, fieldErr("version", "Send the version you loaded.")
	}
	var out Customer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "customers", id, *in.Version, "Customer not found."); err != nil {
			return err
		}
		before, err := loadCustomer(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.ArchivedAt != nil {
			return apperr.Conflict("ARCHIVED", "Restore the customer first.")
		}
		f := httpx.FieldErrors{}
		cf := toFields(before)
		required(in.Name, &cf.name, "name", f)
		required(in.Type, &cf.typ, "type", f)
		required(in.GSTRegistration, &cf.gstReg, "gst_registration", f)
		required(in.Status, &cf.status, "status", f)
		if in.LegalName.Set {
			cf.legalName = in.LegalName.Value // null clears to ""
		}
		if in.Notes.Set {
			cf.notes = in.Notes.Value
		}
		if in.GroupID.Set {
			cf.groupID = in.GroupID.Ptr()
		}
		if in.PriceGroupID.Set {
			cf.priceGroupID = in.PriceGroupID.Ptr()
		}
		if in.Phone.Set {
			cf.phone = in.Phone.Ptr()
		}
		if in.Email.Set {
			cf.email = in.Email.Ptr()
		}
		if in.GSTIN.Set {
			cf.gstin = in.GSTIN.Ptr()
		}
		if in.StateCode.Set {
			cf.stateCode = in.StateCode.Ptr()
		} else if cf.gstin != nil {
			// The GSTIN determines the state; re-derive it rather than let the
			// stored value conflict with a new GSTIN.
			cf.stateCode = nil
		}
		if in.CreditLimit.Set {
			cf.creditLimit = parseMoneyPtr(in.CreditLimit.Ptr(), money.Price, "credit_limit", f)
		}
		if in.CreditDays.Set {
			cf.creditDays = in.CreditDays.Ptr()
		}
		if in.OpeningBalance.Set {
			if in.OpeningBalance.Null {
				cf.opening = decimal.Zero
			} else if d := parseMoneyPtr(&in.OpeningBalance.Value, openingBalanceSpec, "opening_balance", f); d != nil {
				cf.opening = *d
			}
		}
		cf.validate(f)
		if err := f.Err(); err != nil {
			return err
		}
		// The opening balance is the start of the customer's account; once
		// sales or payments are posted against it, it can't change (C1).
		if in.OpeningBalance.Set && !cf.opening.Equal(toFields(before).opening) {
			var posted bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ledger_entries WHERE customer_id = $1)`, id).
				Scan(&posted); err != nil {
				return err
			}
			if posted {
				return apperr.Conflict("OPENING_BALANCE_LOCKED",
					"This customer already has sales or payments, so the opening balance can't change.")
			}
		}

		// Credit terms and opening balances of an approved customer are
		// controlled by approvers; others may only propose them while the
		// customer awaits review.
		old := toFields(before)
		financial := !eqDec(old.creditLimit, cf.creditLimit) || !eqInt(old.creditDays, cf.creditDays) || !old.opening.Equal(cf.opening) ||
			!uuidEq(old.priceGroupID, cf.priceGroupID)
		if financial && before.ApprovalStatus == "approved" && !c.CanApprove {
			return apperr.New(apperr.KindAuthorization, "FORBIDDEN",
				"Only approvers can change credit terms, the opening balance or the price group of an approved customer.").
				WithDetails(map[string]any{"permission": "customers.customer.approve"})
		}
		if !uuidEq(old.priceGroupID, cf.priceGroupID) {
			if err := checkPriceGroup(ctx, tx, cf.priceGroupID); err != nil {
				return err
			}
		}
		if !uuidEq(old.groupID, cf.groupID) {
			if before.IsGroupBilling {
				return apperr.Conflict("IS_GROUP_BILLING_ACCOUNT",
					"This customer is its group's billing account. Choose another billing account for the group first.")
			}
			if err := checkGroup(ctx, tx, cf.groupID); err != nil {
				return err
			}
		}

		// Editing a rejected customer resubmits it for review.
		approval := before.ApprovalStatus
		resubmit := approval == "rejected"
		if resubmit {
			approval = "pending"
		}
		_, err = tx.Exec(ctx, `UPDATE customers SET name = $2, legal_name = $3, type = $4, group_id = $5, phone = $6, email = $7,
				gst_registration = $8, gstin = $9, state_code = $10, credit_limit = $11::numeric, credit_days = $12,
				opening_balance = $13::numeric, status = $14, notes = $15, approval_status = $16,
				reviewed_by = CASE WHEN $17 THEN NULL ELSE reviewed_by END,
				reviewed_at = CASE WHEN $17 THEN NULL ELSE reviewed_at END,
				updated_by = $18, price_group_id = $19, version = version + 1
			WHERE id = $1`,
			id, cf.name, cf.legalName, cf.typ, cf.groupID, cf.phone, cf.email, cf.gstReg, cf.gstin, cf.stateCode,
			dbMoney(cf.creditLimit), cf.creditDays, cf.opening.String(), cf.status, cf.notes, approval, resubmit, tc(ctx).UserID, cf.priceGroupID)
		if err != nil {
			return err
		}
		if out, err = loadCustomer(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "customer.updated", "customer", id, before, out)
	})
	return out, err
}

func uuidEq(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// ReviewInput approves or rejects a pending customer.
type ReviewInput struct {
	Version *int   `json:"version"`
	Note    string `json:"note"` // required to reject
}

func (s *Service) Review(ctx context.Context, id uuid.UUID, approve bool, in ReviewInput) (Customer, error) {
	if in.Version == nil {
		return Customer{}, fieldErr("version", "Send the version you loaded.")
	}
	note := trimmed(in.Note)
	if runes(note) > 500 {
		return Customer{}, fieldErr("note", "Use at most 500 characters.")
	}
	if !approve && note == "" {
		return Customer{}, fieldErr("note", "Say why the customer is rejected.")
	}
	var out Customer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "customers", id, *in.Version, "Customer not found."); err != nil {
			return err
		}
		before, err := loadCustomer(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.ArchivedAt != nil {
			return apperr.Conflict("ARCHIVED", "Restore the customer first.")
		}
		allowed := before.ApprovalStatus == "pending" || (approve && before.ApprovalStatus == "rejected")
		if !allowed {
			return apperr.Conflict("INVALID_STATE", "This customer is already "+before.ApprovalStatus+".").
				WithDetails(map[string]any{"approval_status": before.ApprovalStatus})
		}
		status := map[bool]string{true: "approved", false: "rejected"}[approve]
		if _, err := tx.Exec(ctx, `UPDATE customers SET approval_status = $2, approval_note = $3, reviewed_by = $4,
			reviewed_at = now(), version = version + 1 WHERE id = $1`, id, status, note, tc(ctx).UserID); err != nil {
			return err
		}
		if out, err = loadCustomer(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "customer."+status, "customer", id,
			map[string]any{"approval_status": before.ApprovalStatus}, map[string]any{"approval_status": status, "note": note})
	})
	return out, err
}

func (s *Service) Archive(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var (
			billing       bool
			groupArchived bool
		)
		err := tx.QueryRow(ctx, `SELECT
				EXISTS (SELECT 1 FROM customer_groups g WHERE g.parent_customer_id = c.id AND g.archived_at IS NULL),
				COALESCE((SELECT g.archived_at IS NOT NULL FROM customer_groups g WHERE g.id = c.group_id), false)
			FROM customers c WHERE c.id = $1`, id).Scan(&billing, &groupArchived)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Customer not found.")
		}
		if err != nil {
			return err
		}
		if archive && billing {
			return apperr.Conflict("IS_GROUP_BILLING_ACCOUNT",
				"This customer is a group's billing account. Choose another billing account for the group first.")
		}
		if !archive && groupArchived {
			return apperr.Conflict("GROUP_ARCHIVED", "Restore the customer's group first.")
		}
		if err := setArchived(ctx, tx, "customers", id, archive, "Customer not found."); err != nil {
			return err
		}
		return record(ctx, tx, map[bool]string{true: "customer.archived", false: "customer.restored"}[archive],
			"customer", id, nil, nil)
	})
}
