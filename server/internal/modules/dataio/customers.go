package dataio

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/modules/customers"
	"github.com/nexusos/nexusos/server/internal/modules/org"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
	"github.com/nexusos/nexusos/server/internal/shared/sheet"
	"github.com/nexusos/nexusos/server/internal/shared/validate"
)

// A row matches an existing customer by code, else by GSTIN; otherwise it
// creates one. Address columns are used only when creating.
type customersKind struct{}

var (
	customerCodePattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{0,19}$`)
	stateCodePattern    = regexp.MustCompile(`^[0-9]{2}$`)
	openingSpec         = money.Spec{MaxScale: 2, AllowNegative: true}
	addressKeys         = []string{"address_line1", "address_line2", "city", "state", "postal_code"}
)

func (customersKind) columns(Caller) []column {
	return []column{
		{Key: "code", Header: "Code", Help: "Customer code. An existing code updates that customer; empty generates one."},
		{Key: "name", Header: "Name", Required: true, Help: "Display name (required for new customers)."},
		{Key: "legal_name", Header: "Legal name"},
		{Key: "type", Header: "Type", Help: "retail or business (default retail)."},
		{Key: "phone", Header: "Phone"},
		{Key: "email", Header: "Email"},
		{Key: "gst_registration", Header: "GST registration", Help: "registered, unregistered, composition or sez (default unregistered)."},
		{Key: "gstin", Header: "GSTIN", Help: "Required unless unregistered. Without a code, an existing customer with this GSTIN is updated."},
		{Key: "state_code", Header: "State code", Help: "Two-digit GST state code, e.g. 27. Taken from the GSTIN when registered."},
		{Key: "group", Header: "Group", Help: "Customer group name."},
		{Key: "price_group", Header: "Price group", Help: "Price group name."},
		{Key: "credit_limit", Header: "Credit limit", Numeric: true},
		{Key: "credit_days", Header: "Credit days", Numeric: true, Help: "0–365."},
		{Key: "opening_balance", Header: "Opening balance", Numeric: true, Help: "Negative for an advance held for the customer."},
		{Key: "status", Header: "Status", Help: "active or inactive."},
		{Key: "notes", Header: "Notes"},
		{Key: "address_line1", Header: "Address line1", Help: "Billing and shipping address of a new customer (ignored when updating)."},
		{Key: "address_line2", Header: "Address line2"},
		{Key: "city", Header: "City"},
		{Key: "state", Header: "State"},
		{Key: "postal_code", Header: "Postal code"},
		{Key: "approval_status", Header: "Approval status", Export: true, Help: "Export only."},
	}
}

func (customersKind) options(context.Context, pgx.Tx, map[string]any) (map[string]any, error) {
	return map[string]any{}, nil
}

type customerLookups struct{ groups, priceGroups nameIndex }

func (customersKind) lookups(ctx context.Context, tx pgx.Tx, _ ImportJob) (any, error) {
	var lk customerLookups
	var err error
	if lk.groups, err = loadNames(ctx, tx, `SELECT id, name FROM customer_groups WHERE archived_at IS NULL`); err != nil {
		return nil, err
	}
	lk.priceGroups, err = loadNames(ctx, tx, `SELECT id, name FROM price_groups WHERE archived_at IS NULL`)
	return &lk, err
}

type customerRow struct {
	id                                     *uuid.UUID
	code                                   string
	d                                      map[string]string
	groupID, priceGroupID                  *uuid.UUID
	creditLimit, openingBalance            *decimal.Decimal
	creditDays                             *int
	typ, gstReg, status, phone, email, gst *string
}

func (customersKind) parse(ctx context.Context, tx pgx.Tx, lkAny any, job ImportJob, d map[string]string) parsed {
	lk := lkAny.(*customerLookups)
	f := httpx.FieldErrors{}
	p := parsed{errs: f}
	r := customerRow{d: d}

	r.code = strings.ToUpper(d["code"])
	if r.code != "" && !customerCodePattern.MatchString(r.code) {
		f.Add("code", "1–20 letters, digits or hyphens.")
	}
	if g := strings.ToUpper(d["gstin"]); g != "" {
		if _, ok := org.ValidGSTIN(g); !ok {
			f.Add("gstin", "Not a valid GSTIN.")
		} else {
			r.gst = &g
		}
	}
	// Match an existing customer.
	var archived *time.Time
	var id uuid.UUID
	switch {
	case r.code != "" && f["code"] == "":
		p.key, p.keyCol = "code:"+r.code, "code"
		err := tx.QueryRow(ctx, `SELECT id, archived_at FROM customers WHERE code = $1`, r.code).Scan(&id, &archived)
		if err == nil {
			r.id = &id
		}
	case r.code == "" && r.gst != nil:
		p.key, p.keyCol = "gstin:"+*r.gst, "gstin"
		var n int
		var first *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT count(*), (array_agg(id))[1], (array_agg(archived_at))[1]
			FROM customers WHERE gstin = $1`, *r.gst).Scan(&n, &first, &archived); err == nil {
			switch {
			case n == 1:
				r.id = first
			case n > 1:
				f.Add("gstin", "Several customers have this GSTIN; add the Code column to choose one.")
			}
		}
	}
	if r.id != nil && archived != nil {
		f.Add(p.keyCol, "This customer is archived; restore it first.")
	}
	p.match = r.id
	create := r.id == nil

	name := d["name"]
	if create && name == "" {
		f.Add("name", "Required for a new customer.")
	} else if utf8.RuneCountInString(name) > 120 {
		f.Add("name", "Use at most 120 characters.")
	}
	r.typ = oneOf(d["type"], "type", []string{"retail", "business"}, f)
	if ph := d["phone"]; ph != "" {
		if v, ok := validate.Phone(ph); ok {
			r.phone = &v
		} else {
			f.Add("phone", "Enter 7–15 digits, optionally starting with +.")
		}
	}
	if em := d["email"]; em != "" {
		if v, ok := validate.Email(em); ok {
			r.email = &v
		} else {
			f.Add("email", "Enter a valid email address.")
		}
	}
	r.gstReg = oneOf(d["gst_registration"], "gst_registration", []string{"registered", "unregistered", "composition", "sez"}, f)
	if create {
		reg := "unregistered"
		if r.gstReg != nil {
			reg = *r.gstReg
		}
		if reg != "unregistered" && d["gstin"] == "" {
			f.Add("gstin", "Required for a registered customer.")
		}
		if reg == "unregistered" && d["gstin"] != "" {
			f.Add("gst_registration", "Set the registration type for a customer with a GSTIN.")
		}
	}
	if sc := d["state_code"]; sc != "" && !stateCodePattern.MatchString(sc) {
		f.Add("state_code", "Use the two-digit GST state code, e.g. 27.")
	}
	r.groupID, _ = lk.groups.find(d["group"], "group", "customer group", f)
	r.priceGroupID, _ = lk.priceGroups.find(d["price_group"], "price_group", "price group", f)
	r.creditLimit = parseMoney(d["credit_limit"], "credit_limit", money.Price, f)
	r.creditDays = parseInt(d["credit_days"], "credit_days", 0, 365, f)
	r.openingBalance = parseMoney(d["opening_balance"], "opening_balance", openingSpec, f)
	r.status = oneOf(d["status"], "status", []string{"active", "inactive"}, f)
	if create {
		hasAddr := false
		for _, k := range addressKeys {
			hasAddr = hasAddr || d[k] != ""
		}
		if hasAddr && d["address_line1"] == "" {
			f.Add("address_line1", "Required when other address columns are filled.")
		}
	}
	p.input = r
	return p
}

func (customersKind) apply(ctx context.Context, s *Service, job ImportJob, p parsed) outcome {
	r := p.input.(customerRow)
	c := customers.Caller{CanApprove: job.caller.CanApprove}
	fail := func(err error) outcome {
		msg, fields := userMessage(err)
		return outcome{status: "failed", message: msg, errs: fields}
	}
	d := r.d
	if r.id == nil {
		in := customers.CreateInput{Code: strPtr(r.code), Name: d["name"], LegalName: strPtr(d["legal_name"]), Type: r.typ,
			GroupID: r.groupID, PriceGroupID: r.priceGroupID, Phone: r.phone, Email: r.email, GSTRegistration: r.gstReg,
			GSTIN: r.gst, StateCode: strPtr(d["state_code"]), CreditLimit: decStr(r.creditLimit), CreditDays: r.creditDays,
			OpeningBalance: decStr(r.openingBalance), Status: r.status, Notes: strPtr(d["notes"])}
		if d["address_line1"] != "" {
			in.Addresses = []customers.AddressInput{{Line1: d["address_line1"], Line2: d["address_line2"], City: d["city"],
				State: d["state"], StateCode: strPtr(d["state_code"]), PostalCode: d["postal_code"],
				IsDefaultBilling: true, IsDefaultShipping: true}}
		}
		cu, err := s.customers.Create(ctx, in, c)
		if err != nil {
			return fail(err)
		}
		return outcome{status: "committed", target: &cu.ID, message: "Created."}
	}

	cur, err := s.customers.Customer(ctx, *r.id)
	if err != nil {
		return fail(err)
	}
	var patch customers.Patch
	changed := false
	setStr := func(o *httpx.Optional[string], v *string, current *string) {
		if v != nil && !sameStr(v, current) {
			*o, changed = httpx.Optional[string]{Set: true, Value: *v}, true
		}
	}
	setID := func(o *httpx.Optional[uuid.UUID], v *uuid.UUID, current *customers.GroupRef) {
		var curID *uuid.UUID
		if current != nil {
			curID = &current.ID
		}
		if v != nil && !sameID(v, curID) {
			*o, changed = httpx.Optional[uuid.UUID]{Set: true, Value: *v}, true
		}
	}
	setMoney := func(o *httpx.Optional[string], v *decimal.Decimal, current *string) {
		if v != nil && !sameMoney(decStr(v), current) {
			*o, changed = httpx.Optional[string]{Set: true, Value: v.String()}, true
		}
	}
	setStr(&patch.Name, strPtr(d["name"]), &cur.Name)
	setStr(&patch.LegalName, strPtr(d["legal_name"]), &cur.LegalName)
	setStr(&patch.Type, r.typ, &cur.Type)
	setStr(&patch.Phone, r.phone, cur.Phone)
	setStr(&patch.Email, r.email, cur.Email)
	setStr(&patch.GSTRegistration, r.gstReg, &cur.GSTRegistration)
	setStr(&patch.GSTIN, r.gst, cur.GSTIN)
	setStr(&patch.StateCode, strPtr(d["state_code"]), cur.StateCode)
	setID(&patch.GroupID, r.groupID, cur.Group)
	setID(&patch.PriceGroupID, r.priceGroupID, cur.PriceGroup)
	setMoney(&patch.CreditLimit, r.creditLimit, cur.CreditLimit)
	setMoney(&patch.OpeningBalance, r.openingBalance, &cur.OpeningBalance)
	if r.creditDays != nil && (cur.CreditDays == nil || *cur.CreditDays != *r.creditDays) {
		patch.CreditDays, changed = httpx.Optional[int]{Set: true, Value: *r.creditDays}, true
	}
	setStr(&patch.Status, r.status, &cur.Status)
	setStr(&patch.Notes, strPtr(d["notes"]), &cur.Notes)
	if !changed {
		return outcome{status: "skipped", target: r.id, message: "No changes."}
	}
	patch.Version = &cur.Version
	if _, err := s.customers.Update(ctx, *r.id, patch, c); err != nil {
		return fail(err)
	}
	return outcome{status: "committed", target: r.id, message: "Updated."}
}

func (k customersKind) export(ctx context.Context, tx pgx.Tx, params map[string]any, c Caller) (sheet.Sheet, error) {
	where := `WHERE cu.archived_at IS NULL`
	if inc, _ := params["include_archived"].(bool); inc {
		where = ``
	}
	rows, err := tx.Query(ctx, `
		SELECT cu.code, cu.name, cu.legal_name, cu.type, cu.phone, cu.email, cu.gst_registration, cu.gstin, cu.state_code,
		       g.name, pg.name, cu.credit_limit::text, cu.credit_days, cu.opening_balance::text, cu.status, cu.notes,
		       a.line1, a.line2, a.city, a.state, a.postal_code, cu.approval_status
		FROM customers cu
		LEFT JOIN customer_groups g ON g.id = cu.group_id
		LEFT JOIN price_groups pg ON pg.id = cu.price_group_id
		LEFT JOIN customer_addresses a ON a.customer_id = cu.id AND a.is_default_billing
		`+where+` ORDER BY cu.code`)
	if err != nil {
		return sheet.Sheet{}, err
	}
	defer rows.Close()
	cols := k.columns(c)
	sh := sheet.Sheet{Name: "Customers"}
	for _, col := range cols {
		sh.Header = append(sh.Header, col.Header)
		sh.Numeric = append(sh.Numeric, col.Numeric)
	}
	for rows.Next() {
		var code, name, legal, typ, reg, opening, status, notes, approval string
		var phone, email, gstin, state, group, pgroup, limit, line1, line2, city, st, postal *string
		var days *int
		if err := rows.Scan(&code, &name, &legal, &typ, &phone, &email, &reg, &gstin, &state, &group, &pgroup, &limit,
			&days, &opening, &status, &notes, &line1, &line2, &city, &st, &postal, &approval); err != nil {
			return sheet.Sheet{}, err
		}
		dayStr := ""
		if days != nil {
			dayStr = strconv.Itoa(*days)
		}
		vals := map[string]string{"code": code, "name": name, "legal_name": legal, "type": typ, "phone": deref(phone),
			"email": deref(email), "gst_registration": reg, "gstin": deref(gstin), "state_code": deref(state),
			"group": deref(group), "price_group": deref(pgroup), "credit_limit": fmtMoney(limit), "credit_days": dayStr,
			"opening_balance": money.FormatDB(opening), "status": status, "notes": notes, "address_line1": deref(line1),
			"address_line2": deref(line2), "city": deref(city), "state": deref(st), "postal_code": deref(postal),
			"approval_status": approval}
		row := make([]string, len(cols))
		for i, col := range cols {
			row[i] = vals[col.Key]
		}
		sh.Rows = append(sh.Rows, row)
	}
	return sh, rows.Err()
}
