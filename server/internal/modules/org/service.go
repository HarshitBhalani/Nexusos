// Package org manages the tenant profile, business entities (legal/tax
// registrations), branches, and read access to roles (doc 05).
package org

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/audit"
	"github.com/nexusos/nexusos/server/internal/permissions"
	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/tenancy"
)

type Service struct{ tx *database.TxManager }

func NewService(tx *database.TxManager) *Service { return &Service{tx: tx} }

// ───────────────────────────── Tenant ─────────────────────────────

type Tenant struct {
	ID        uuid.UUID `json:"id"`
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Status    string    `json:"status"`
	Country   string    `json:"country"`
	Currency  string    `json:"currency"`
	Timezone  string    `json:"timezone"`
	State     *string   `json:"state"`
	City      *string   `json:"city"`
	CreatedAt time.Time `json:"created_at"`
	Settings  Settings  `json:"settings"`
	Version   int       `json:"version"`
}

// Settings are tenant-wide preferences kept in tenant_settings.
type Settings struct {
	DateFormat   string `json:"date_format"`
	FYStartMonth int    `json:"fy_start_month"`
	// EnabledModules lists the optional workspaces in use. Management is always on.
	EnabledModules []string `json:"enabled_modules"`
	// NegativeStockPolicy (A2): allow, warn or block stock going below zero. Branches may override it.
	NegativeStockPolicy string `json:"negative_stock_policy"`
	// PricingTaxMode says whether selling prices include tax (inclusive) or
	// have it added on the invoice (exclusive).
	PricingTaxMode string `json:"pricing_tax_mode"`
	// RoundOffStep rounds invoice totals (A9): "0.05", "0.50", "1.00", or null for no rounding.
	RoundOffStep *string `json:"round_off_step"`
	// ReservationEnforcement (A1): when on, sales and stock-outs can't use stock
	// reserved for confirmed orders. Branches may override it.
	ReservationEnforcement bool `json:"reservation_enforcement"`
	// Reservations expire this long after an order's required-by time (R1).
	ReservationGraceHours int `json:"reservation_grace_hours"`
	// ...or this long after confirmation when there is no required-by time.
	ReservationFallbackHours int `json:"reservation_fallback_hours"`
}

// PricingTaxModes are the values of the pricing tax mode setting.
var PricingTaxModes = []string{"inclusive", "exclusive"}

// RoundOffSteps are the allowed invoice round-off steps.
var RoundOffSteps = []string{"0.05", "0.50", "1.00"}

// NegativeStockPolicies are the values of the negative-stock setting.
var NegativeStockPolicies = []string{"allow", "warn", "block"}

// Modules a tenant can switch on. Only workspaces that exist are listed; later
// phases add theirs.
var Modules = []string{"retail", "bulk"}

// DateFormats offered for documents and screens.
var DateFormats = []string{"DD/MM/YYYY", "MM/DD/YYYY", "YYYY-MM-DD"}

const tenantColumns = `t.id, t.name, t.slug, t.status, t.country, t.currency, t.timezone, t.state, t.city, t.created_at,
	s.date_format, s.fy_start_month, s.enabled_modules, s.negative_stock_policy,
	s.pricing_tax_mode, s.round_off_step::text, s.reservation_enforcement, s.reservation_grace_hours,
	s.reservation_fallback_hours, t.version`

func scanTenant(row pgx.Row) (Tenant, error) {
	var t Tenant
	err := row.Scan(&t.ID, &t.Name, &t.Slug, &t.Status, &t.Country, &t.Currency, &t.Timezone, &t.State, &t.City,
		&t.CreatedAt, &t.Settings.DateFormat, &t.Settings.FYStartMonth, &t.Settings.EnabledModules,
		&t.Settings.NegativeStockPolicy, &t.Settings.PricingTaxMode, &t.Settings.RoundOffStep,
		&t.Settings.ReservationEnforcement, &t.Settings.ReservationGraceHours, &t.Settings.ReservationFallbackHours, &t.Version)
	if t.Settings.EnabledModules == nil {
		t.Settings.EnabledModules = []string{}
	}
	return t, err
}

func (s *Service) Tenant(ctx context.Context) (Tenant, error) {
	var t Tenant
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		t, err = scanTenant(tx.QueryRow(ctx, `SELECT `+tenantColumns+`
			FROM tenants t JOIN tenant_settings s ON s.tenant_id = t.id WHERE t.id = app_current_tenant()`))
		return err
	})
	return t, err
}

// TenantPatch changes the business profile and settings. Absent fields are kept.
type TenantPatch struct {
	Name                     *string                `json:"name"`
	Timezone                 *string                `json:"timezone"`
	State                    httpx.Optional[string] `json:"state"`
	City                     httpx.Optional[string] `json:"city"`
	DateFormat               *string                `json:"date_format"`
	FYStartMonth             *int                   `json:"fy_start_month"`
	EnabledModules           *[]string              `json:"enabled_modules"`
	NegativeStock            *string                `json:"negative_stock_policy"`
	PricingTaxMode           *string                `json:"pricing_tax_mode"`
	RoundOffStep             httpx.Optional[string] `json:"round_off_step"`
	ReservationEnforcement   *bool                  `json:"reservation_enforcement"`
	ReservationGraceHours    *int                   `json:"reservation_grace_hours"`
	ReservationFallbackHours *int                   `json:"reservation_fallback_hours"`
	Version                  *int                   `json:"version"`
}

func optionalText(o httpx.Optional[string], field string, max int, f httpx.FieldErrors) *string {
	v := o.Ptr()
	if v == nil {
		return nil
	}
	t := strings.TrimSpace(*v)
	if t == "" {
		return nil
	}
	if runeLen(t) > max {
		f.Add(field, fmt.Sprintf("Use at most %d characters.", max))
	}
	return &t
}

func (s *Service) UpdateTenant(ctx context.Context, in TenantPatch) (Tenant, error) {
	f := httpx.FieldErrors{}
	if in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		in.Name = &n
		if l := runeLen(n); l < 2 || l > 120 {
			f.Add("name", "Use 2–120 characters.")
		}
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil || *in.Timezone == "" || *in.Timezone == "Local" {
			f.Add("timezone", "Use an IANA time zone such as Asia/Kolkata.")
		}
	}
	state := optionalText(in.State, "state", 80, f)
	city := optionalText(in.City, "city", 80, f)
	if in.DateFormat != nil && !slices.Contains(DateFormats, *in.DateFormat) {
		f.Add("date_format", "Use DD/MM/YYYY, MM/DD/YYYY or YYYY-MM-DD.")
	}
	if in.FYStartMonth != nil && (*in.FYStartMonth < 1 || *in.FYStartMonth > 12) {
		f.Add("fy_start_month", "Use a month from 1 to 12.")
	}
	if in.NegativeStock != nil && !slices.Contains(NegativeStockPolicies, *in.NegativeStock) {
		f.Add("negative_stock_policy", "Use allow, warn or block.")
	}
	if in.PricingTaxMode != nil && !slices.Contains(PricingTaxModes, *in.PricingTaxMode) {
		f.Add("pricing_tax_mode", "Use inclusive or exclusive.")
	}
	if v := in.RoundOffStep.Ptr(); in.RoundOffStep.Set && v != nil && !slices.Contains(RoundOffSteps, *v) {
		f.Add("round_off_step", "Use 0.05, 0.50 or 1.00, or null for no rounding.")
	}
	if v := in.ReservationGraceHours; v != nil && (*v < 0 || *v > 720) {
		f.Add("reservation_grace_hours", "Use 0–720 hours.")
	}
	if v := in.ReservationFallbackHours; v != nil && (*v < 1 || *v > 720) {
		f.Add("reservation_fallback_hours", "Use 1–720 hours.")
	}
	var modules []string
	if in.EnabledModules != nil {
		for _, m := range *in.EnabledModules {
			if !slices.Contains(Modules, m) {
				f.Add("enabled_modules", "Use retail and/or bulk.")
				break
			}
			if !slices.Contains(modules, m) {
				modules = append(modules, m)
			}
		}
		if modules == nil {
			modules = []string{}
		}
		slices.Sort(modules)
	}
	if err := f.Err(); err != nil {
		return Tenant{}, err
	}
	var after Tenant
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		c := tc(ctx)
		before, err := scanTenant(tx.QueryRow(ctx, `SELECT `+tenantColumns+`
			FROM tenants t JOIN tenant_settings s ON s.tenant_id = t.id WHERE t.id = app_current_tenant() FOR UPDATE OF t`))
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersionConflict()
		}
		name, tz := before.Name, before.Timezone
		if in.Name != nil {
			name = *in.Name
		}
		if in.Timezone != nil {
			tz = *in.Timezone
		}
		newState, newCity := before.State, before.City
		if in.State.Set {
			newState = state
		}
		if in.City.Set {
			newCity = city
		}
		if _, err := tx.Exec(ctx, `UPDATE tenants SET name = $1, timezone = $2, state = $3, city = $4, version = version + 1
			WHERE id = app_current_tenant()`, name, tz, newState, newCity); err != nil {
			return err
		}
		set := before.Settings
		if in.DateFormat != nil {
			set.DateFormat = *in.DateFormat
		}
		if in.FYStartMonth != nil {
			set.FYStartMonth = *in.FYStartMonth
		}
		if in.EnabledModules != nil {
			set.EnabledModules = modules
		}
		if in.NegativeStock != nil {
			set.NegativeStockPolicy = *in.NegativeStock
		}
		if in.PricingTaxMode != nil {
			set.PricingTaxMode = *in.PricingTaxMode
		}
		if in.RoundOffStep.Set {
			set.RoundOffStep = nil
			if v := in.RoundOffStep.Ptr(); v != nil {
				step := *v
				set.RoundOffStep = &step
			}
		}
		if in.ReservationEnforcement != nil {
			set.ReservationEnforcement = *in.ReservationEnforcement
		}
		if in.ReservationGraceHours != nil {
			set.ReservationGraceHours = *in.ReservationGraceHours
		}
		if in.ReservationFallbackHours != nil {
			set.ReservationFallbackHours = *in.ReservationFallbackHours
		}
		if _, err := tx.Exec(ctx, `UPDATE tenant_settings SET date_format = $1, fy_start_month = $2, enabled_modules = $3,
			negative_stock_policy = $4, pricing_tax_mode = $5, round_off_step = $6::numeric,
			reservation_enforcement = $7, reservation_grace_hours = $8, reservation_fallback_hours = $9
			WHERE tenant_id = app_current_tenant()`,
			set.DateFormat, set.FYStartMonth, set.EnabledModules, set.NegativeStockPolicy,
			set.PricingTaxMode, set.RoundOffStep, set.ReservationEnforcement, set.ReservationGraceHours,
			set.ReservationFallbackHours); err != nil {
			return err
		}
		after, err = scanTenant(tx.QueryRow(ctx, `SELECT `+tenantColumns+`
			FROM tenants t JOIN tenant_settings s ON s.tenant_id = t.id WHERE t.id = app_current_tenant()`))
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: c.TenantID, ActorID: c.UserID, Action: "tenant.updated",
			EntityType: "tenant", EntityID: c.TenantID, Before: before, After: after})
	})
	return after, err
}

// ───────────────────────────── Shared ─────────────────────────────

type Address struct {
	Line1      string `json:"line1,omitempty"`
	Line2      string `json:"line2,omitempty"`
	City       string `json:"city,omitempty"`
	State      string `json:"state,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	Country    string `json:"country,omitempty"`
}

var countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

func (a *Address) validate(prefix string, f httpx.FieldErrors) {
	trim := func(p *string, name string, max int) {
		*p = strings.TrimSpace(*p)
		if utf8.RuneCountInString(*p) > max {
			f.Add(prefix+"."+name, fmt.Sprintf("Use at most %d characters.", max))
		}
	}
	trim(&a.Line1, "line1", 200)
	trim(&a.Line2, "line2", 200)
	trim(&a.City, "city", 80)
	trim(&a.State, "state", 80)
	trim(&a.PostalCode, "postal_code", 12)
	if a.Country != "" && !countryPattern.MatchString(a.Country) {
		f.Add(prefix+".country", "Use a two-letter country code, e.g. IN.")
	}
}

func errVersionConflict() error {
	return apperr.Conflict("VERSION_CONFLICT", "This record was changed by someone else. Reload and try again.")
}

func tc(ctx context.Context) tenancy.Context {
	t, _ := tenancy.From(ctx)
	return t
}

func runeLen(s string) int { return utf8.RuneCountInString(s) }

// ───────────────────────────── Business entities ─────────────────────────────

type BusinessEntity struct {
	ID                    uuid.UUID `json:"id"`
	LegalName             string    `json:"legal_name"`
	TaxRegime             string    `json:"tax_regime"`
	TaxID                 *string   `json:"tax_id"`
	RegistrationStateCode *string   `json:"registration_state_code"`
	Address               Address   `json:"address"`
	IsDefault             bool      `json:"is_default"`
	Version               int       `json:"version"`
}

type EntityInput struct {
	LegalName string   `json:"legal_name"`
	TaxRegime string   `json:"tax_regime"`
	TaxID     *string  `json:"tax_id"`
	Address   *Address `json:"address"`
	IsDefault *bool    `json:"is_default"`
	Version   *int     `json:"version"` // required on update
}

// normalise validates the input and derives the registration state from the GSTIN.
func (in *EntityInput) normalise(update bool) (stateCode *string, err error) {
	f := httpx.FieldErrors{}
	in.LegalName = strings.TrimSpace(in.LegalName)
	if n := runeLen(in.LegalName); n < 2 || n > 200 {
		f.Add("legal_name", "Enter the legal name (2–200 characters).")
	}
	switch in.TaxRegime {
	case "gst_regular", "gst_composition":
		if in.TaxID == nil || strings.TrimSpace(*in.TaxID) == "" {
			f.Add("tax_id", "Enter the GSTIN.")
			break
		}
		g := strings.ToUpper(strings.TrimSpace(*in.TaxID))
		in.TaxID = &g
		code, ok := ValidGSTIN(g)
		if !ok {
			f.Add("tax_id", "This GSTIN is not valid. Check the 15 characters.")
			break
		}
		stateCode = &code
	case "unregistered":
		if in.TaxID != nil && strings.TrimSpace(*in.TaxID) != "" {
			f.Add("tax_id", "An unregistered business has no GSTIN.")
		}
		in.TaxID = nil
	default:
		f.Add("tax_regime", "Choose gst_regular, gst_composition or unregistered.")
	}
	if in.Address != nil {
		in.Address.validate("address", f)
	}
	if update && in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	return stateCode, f.Err()
}

const entityColumns = `id, legal_name, tax_regime, tax_id, registration_state_code, address, is_default, version`

func scanEntity(row pgx.Row) (BusinessEntity, error) {
	var e BusinessEntity
	var addr []byte
	if err := row.Scan(&e.ID, &e.LegalName, &e.TaxRegime, &e.TaxID, &e.RegistrationStateCode, &addr, &e.IsDefault, &e.Version); err != nil {
		return e, err
	}
	return e, json.Unmarshal(addr, &e.Address)
}

func (s *Service) Entities(ctx context.Context) ([]BusinessEntity, error) {
	out := []BusinessEntity{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+entityColumns+` FROM business_entities
			WHERE archived_at IS NULL ORDER BY is_default DESC, legal_name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			e, err := scanEntity(rows)
			if err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	return out, err
}

func entityWriteError(err error) error {
	if database.IsUniqueViolation(err, "business_entities_tax_id_uq") {
		return apperr.Conflict("DUPLICATE_TAX_ID", "Another business entity already uses this GSTIN.")
	}
	return err
}

func (s *Service) CreateEntity(ctx context.Context, in EntityInput) (BusinessEntity, error) {
	state, err := in.normalise(false)
	if err != nil {
		return BusinessEntity{}, err
	}
	addr := Address{}
	if in.Address != nil {
		addr = *in.Address
	}
	var e BusinessEntity
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := tc(ctx)
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM business_entities WHERE archived_at IS NULL`).Scan(&count); err != nil {
			return err
		}
		isDefault := count == 0 || (in.IsDefault != nil && *in.IsDefault)
		if isDefault {
			if _, err := tx.Exec(ctx, `UPDATE business_entities SET is_default = false, version = version + 1 WHERE is_default`); err != nil {
				return err
			}
		}
		id := uuid.Must(uuid.NewV7())
		e, err = scanEntity(tx.QueryRow(ctx, `
			INSERT INTO business_entities (id, tenant_id, legal_name, tax_regime, tax_id, registration_state_code, address, is_default)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING `+entityColumns,
			id, t.TenantID, in.LegalName, in.TaxRegime, in.TaxID, state, addr, isDefault))
		if err != nil {
			return entityWriteError(err)
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: t.TenantID, ActorID: t.UserID, Action: "business_entity.created",
			EntityType: "business_entity", EntityID: e.ID, After: e})
	})
	return e, err
}

func (s *Service) UpdateEntity(ctx context.Context, id uuid.UUID, in EntityInput) (BusinessEntity, error) {
	state, err := in.normalise(true)
	if err != nil {
		return BusinessEntity{}, err
	}
	var e BusinessEntity
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := tc(ctx)
		before, err := scanEntity(tx.QueryRow(ctx, `SELECT `+entityColumns+` FROM business_entities
			WHERE id = $1 AND archived_at IS NULL FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Business entity not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersionConflict()
		}
		addr := before.Address
		if in.Address != nil {
			addr = *in.Address
		}
		isDefault := before.IsDefault
		if in.IsDefault != nil {
			if before.IsDefault && !*in.IsDefault {
				f := httpx.FieldErrors{}
				f.Add("is_default", "Make another entity the default instead.")
				return f.Err()
			}
			if *in.IsDefault && !before.IsDefault {
				if _, err := tx.Exec(ctx, `UPDATE business_entities SET is_default = false, version = version + 1 WHERE is_default`); err != nil {
					return err
				}
				isDefault = true
			}
		}
		e, err = scanEntity(tx.QueryRow(ctx, `
			UPDATE business_entities SET legal_name = $2, tax_regime = $3, tax_id = $4, registration_state_code = $5,
			  address = $6, is_default = $7, version = version + 1
			WHERE id = $1 RETURNING `+entityColumns,
			id, in.LegalName, in.TaxRegime, in.TaxID, state, addr, isDefault))
		if err != nil {
			return entityWriteError(err)
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: t.TenantID, ActorID: t.UserID, Action: "business_entity.updated",
			EntityType: "business_entity", EntityID: e.ID, Before: before, After: e})
	})
	return e, err
}

// ───────────────────────────── Branches ─────────────────────────────

type Branch struct {
	ID               uuid.UUID `json:"id"`
	BusinessEntityID uuid.UUID `json:"business_entity_id"`
	Name             string    `json:"name"`
	Code             string    `json:"code"`
	Address          Address   `json:"address"`
	StateCode        *string   `json:"state_code"`
	Timezone         string    `json:"timezone"`
	Phone            *string   `json:"phone"`
	Status           string    `json:"status"`
	IsDefault        bool      `json:"is_default"`
	// NegativeStockPolicy overrides the business setting; null uses it.
	NegativeStockPolicy *string `json:"negative_stock_policy"`
	// ReservationEnforcement overrides the business setting; null uses it.
	ReservationEnforcement *bool `json:"reservation_enforcement"`
	Version                int   `json:"version"`
}

type BranchInput struct {
	BusinessEntityID string   `json:"business_entity_id"`
	Name             string   `json:"name"`
	Code             string   `json:"code"`
	Address          *Address `json:"address"`
	StateCode        *string  `json:"state_code"`
	Timezone         *string  `json:"timezone"`
	Phone            *string  `json:"phone"`
	IsDefault        *bool    `json:"is_default"`
	Status           *string  `json:"status"` // update only
	// NegativeStockPolicy: allow, warn, block, or null for the business setting.
	NegativeStockPolicy httpx.Optional[string] `json:"negative_stock_policy"`
	// ReservationEnforcement: true, false, or null for the business setting.
	ReservationEnforcement httpx.Optional[bool] `json:"reservation_enforcement"`
	Version                *int                 `json:"version"` // required on update

	entityID uuid.UUID
}

var (
	branchCodePattern = regexp.MustCompile(`^[A-Z0-9-]{2,12}$`)
	stateCodePattern  = regexp.MustCompile(`^[0-9]{2}$`)
	phonePattern      = regexp.MustCompile(`^\+?[0-9]{7,15}$`)
)

func (in *BranchInput) normalise(update bool) error {
	f := httpx.FieldErrors{}
	id, err := uuid.Parse(in.BusinessEntityID)
	if err != nil {
		f.Add("business_entity_id", "Choose a business entity.")
	}
	in.entityID = id
	in.Name = strings.TrimSpace(in.Name)
	if n := runeLen(in.Name); n < 2 || n > 120 {
		f.Add("name", "Enter the branch name (2–120 characters).")
	}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	if !branchCodePattern.MatchString(in.Code) {
		f.Add("code", "Use 2–12 capital letters, digits or hyphens.")
	}
	if in.StateCode != nil {
		if *in.StateCode == "" {
			in.StateCode = nil
		} else if n := atoi2(*in.StateCode); !stateCodePattern.MatchString(*in.StateCode) || !validStateCode(n) {
			f.Add("state_code", "Use a valid two-digit GST state code.")
		}
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil || *in.Timezone == "" || *in.Timezone == "Local" {
			f.Add("timezone", "Use an IANA time zone such as Asia/Kolkata.")
		}
	}
	if in.Phone != nil {
		if p := strings.TrimSpace(*in.Phone); p == "" {
			in.Phone = nil
		} else if !phonePattern.MatchString(p) {
			f.Add("phone", "Enter 7–15 digits, optionally starting with +.")
		} else {
			in.Phone = &p
		}
	}
	if in.Address != nil {
		in.Address.validate("address", f)
	}
	if in.Status != nil {
		if !update {
			f.Add("status", "Status can only be changed on an existing branch.")
		} else if *in.Status != "active" && *in.Status != "inactive" {
			f.Add("status", "Use active or inactive.")
		}
	}
	if v := in.NegativeStockPolicy.Ptr(); in.NegativeStockPolicy.Set && v != nil && !slices.Contains(NegativeStockPolicies, *v) {
		f.Add("negative_stock_policy", "Use allow, warn or block, or null for the business setting.")
	}
	if update && in.Version == nil {
		f.Add("version", "Send the version you edited.")
	}
	return f.Err()
}

// negativeStockPolicy is the branch override to store: nil when absent or null.
// reservationEnforcement is the branch override to store: nil (use the
// business setting) when absent or null.
func (in *BranchInput) reservationEnforcement() *bool {
	if !in.ReservationEnforcement.Set {
		return nil
	}
	return in.ReservationEnforcement.Ptr()
}

func (in *BranchInput) negativeStockPolicy() *string {
	if !in.NegativeStockPolicy.Set {
		return nil
	}
	return in.NegativeStockPolicy.Ptr()
}

func atoi2(s string) int {
	if len(s) != 2 || s[0] < '0' || s[0] > '9' || s[1] < '0' || s[1] > '9' {
		return -1
	}
	return int(s[0]-'0')*10 + int(s[1]-'0')
}

const branchColumns = `id, business_entity_id, name, code, address, state_code, timezone, phone, status, is_default,
	negative_stock_policy, reservation_enforcement, version`

func scanBranch(row pgx.Row) (Branch, error) {
	var b Branch
	var addr []byte
	if err := row.Scan(&b.ID, &b.BusinessEntityID, &b.Name, &b.Code, &addr, &b.StateCode, &b.Timezone, &b.Phone,
		&b.Status, &b.IsDefault, &b.NegativeStockPolicy, &b.ReservationEnforcement, &b.Version); err != nil {
		return b, err
	}
	return b, json.Unmarshal(addr, &b.Address)
}

// Branches lists branches; when allBranches is false only ids in scope.
func (s *Service) Branches(ctx context.Context, allBranches bool, scope []string) ([]Branch, error) {
	out := []Branch{}
	if scope == nil {
		scope = []string{}
	}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+branchColumns+` FROM branches
			WHERE archived_at IS NULL AND ($1 OR id::text = ANY($2))
			ORDER BY is_default DESC, name`, allBranches, scope)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			b, err := scanBranch(rows)
			if err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	return out, err
}

func branchWriteError(err error) error {
	if database.IsUniqueViolation(err, "branches_tenant_id_code_key") {
		return apperr.Conflict("DUPLICATE_BRANCH_CODE", "Another branch already uses this code.")
	}
	return err
}

// entityState returns the entity's registration state, or a field error if
// the entity doesn't exist in this tenant.
func entityState(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*string, error) {
	var state *string
	err := tx.QueryRow(ctx, `SELECT registration_state_code FROM business_entities WHERE id = $1 AND archived_at IS NULL`, id).Scan(&state)
	if errors.Is(err, pgx.ErrNoRows) {
		f := httpx.FieldErrors{}
		f.Add("business_entity_id", "Business entity not found.")
		return nil, f.Err()
	}
	return state, err
}

func (s *Service) CreateBranch(ctx context.Context, in BranchInput) (Branch, error) {
	if err := in.normalise(false); err != nil {
		return Branch{}, err
	}
	var b Branch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := tc(ctx)
		entityStateCode, err := entityState(ctx, tx, in.entityID)
		if err != nil {
			return err
		}
		state := in.StateCode
		if state == nil {
			state = entityStateCode
		}
		tz := "Asia/Kolkata"
		if in.Timezone != nil {
			tz = *in.Timezone
		}
		addr := Address{}
		if in.Address != nil {
			addr = *in.Address
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM branches WHERE archived_at IS NULL`).Scan(&count); err != nil {
			return err
		}
		isDefault := count == 0 || (in.IsDefault != nil && *in.IsDefault)
		if isDefault {
			if _, err := tx.Exec(ctx, `UPDATE branches SET is_default = false, version = version + 1 WHERE is_default`); err != nil {
				return err
			}
		}
		b, err = scanBranch(tx.QueryRow(ctx, `
			INSERT INTO branches (id, tenant_id, business_entity_id, name, code, address, state_code, timezone, phone, is_default,
			  negative_stock_policy, reservation_enforcement)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING `+branchColumns,
			uuid.Must(uuid.NewV7()), t.TenantID, in.entityID, in.Name, in.Code, addr, state, tz, in.Phone, isDefault,
			in.negativeStockPolicy(), in.reservationEnforcement()))
		if err != nil {
			return branchWriteError(err)
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: t.TenantID, ActorID: t.UserID, Action: "branch.created",
			EntityType: "branch", EntityID: b.ID, After: b})
	})
	return b, err
}

func (s *Service) UpdateBranch(ctx context.Context, id uuid.UUID, in BranchInput) (Branch, error) {
	if err := in.normalise(true); err != nil {
		return Branch{}, err
	}
	var b Branch
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := tc(ctx)
		before, err := scanBranch(tx.QueryRow(ctx, `SELECT `+branchColumns+` FROM branches
			WHERE id = $1 AND archived_at IS NULL FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Branch not found.")
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return errVersionConflict()
		}
		if in.entityID != before.BusinessEntityID {
			if _, err := entityState(ctx, tx, in.entityID); err != nil {
				return err
			}
		}
		state, tz, phone, addr, status := before.StateCode, before.Timezone, before.Phone, before.Address, before.Status
		if in.StateCode != nil {
			state = in.StateCode
		}
		if in.Timezone != nil {
			tz = *in.Timezone
		}
		if in.Phone != nil {
			phone = in.Phone
		}
		if in.Address != nil {
			addr = *in.Address
		}
		if in.Status != nil {
			status = *in.Status
		}
		enforce := before.ReservationEnforcement
		if in.ReservationEnforcement.Set {
			enforce = in.ReservationEnforcement.Ptr()
		}
		negative := before.NegativeStockPolicy
		if in.NegativeStockPolicy.Set {
			negative = in.negativeStockPolicy()
		}
		isDefault := before.IsDefault
		if in.IsDefault != nil {
			if before.IsDefault && !*in.IsDefault {
				f := httpx.FieldErrors{}
				f.Add("is_default", "Make another branch the default instead.")
				return f.Err()
			}
			if *in.IsDefault && !before.IsDefault {
				if _, err := tx.Exec(ctx, `UPDATE branches SET is_default = false, version = version + 1 WHERE is_default`); err != nil {
					return err
				}
				isDefault = true
			}
		}
		if isDefault && status != "active" {
			f := httpx.FieldErrors{}
			f.Add("status", "The default branch can't be inactive. Make another branch the default first.")
			return f.Err()
		}
		b, err = scanBranch(tx.QueryRow(ctx, `
			UPDATE branches SET business_entity_id = $2, name = $3, code = $4, address = $5, state_code = $6,
			  timezone = $7, phone = $8, status = $9, is_default = $10, negative_stock_policy = $11,
			  reservation_enforcement = $12, version = version + 1
			WHERE id = $1 RETURNING `+branchColumns,
			id, in.entityID, in.Name, in.Code, addr, state, tz, phone, status, isDefault, negative, enforce))
		if err != nil {
			return branchWriteError(err)
		}
		return audit.Record(ctx, tx, audit.Entry{TenantID: t.TenantID, ActorID: t.UserID, Action: "branch.updated",
			EntityType: "branch", EntityID: b.ID, Before: before, After: b})
	})
	return b, err
}

// ───────────────────────────── Roles ─────────────────────────────

type Role struct {
	ID          uuid.UUID `json:"id"`
	Key         string    `json:"key"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	IsSystem    bool      `json:"is_system"`
	IsOwner     bool      `json:"is_owner"`
	Permissions []string  `json:"permissions"`
	Version     int       `json:"version"`
}

func (s *Service) Roles(ctx context.Context) ([]Role, error) {
	out := []Role{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.key, r.name, r.description, r.is_system, r.is_owner, r.version,
			       COALESCE(array_agg(rp.permission_key ORDER BY rp.permission_key) FILTER (WHERE rp.permission_key IS NOT NULL), '{}')
			FROM roles r LEFT JOIN role_permissions rp ON rp.tenant_id = r.tenant_id AND rp.role_id = r.id
			GROUP BY r.id ORDER BY r.is_owner DESC, r.is_system DESC, r.name`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (Role, error) {
			var r Role
			err := row.Scan(&r.ID, &r.Key, &r.Name, &r.Description, &r.IsSystem, &r.IsOwner, &r.Version, &r.Permissions)
			return r, err
		})
		return err
	})
	all := permissions.All()
	for i := range out {
		if out[i].IsOwner {
			out[i].Permissions = make([]string, 0, len(all))
			for _, p := range all {
				out[i].Permissions = append(out[i].Permissions, p.Key)
			}
		}
	}
	return out, err
}
