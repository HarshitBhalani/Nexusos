package catalog

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/platform/database"
	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// GSTStart is the default start of a tax class's first rate: GST began on
// 1 July 2017, so a rate from this date applies to every GST-era document.
var GSTStart = time.Date(2017, 7, 1, 0, 0, 0, 0, time.UTC)

const dateLayout = "2006-01-02"

type TaxRate struct {
	ID            uuid.UUID `json:"id"`
	Rate          string    `json:"rate"`
	CessRate      string    `json:"cess_rate"`
	EffectiveFrom string    `json:"effective_from"`
	EffectiveTo   *string   `json:"effective_to"`
}

type TaxClass struct {
	ID           uuid.UUID  `json:"id"`
	Name         string     `json:"name"`
	Jurisdiction string     `json:"jurisdiction"`
	SupplyKind   string     `json:"supply_kind"`
	Code         string     `json:"code"`
	CurrentRate  *TaxRate   `json:"current_rate"`
	Rates        []TaxRate  `json:"rates"` // newest first
	ArchivedAt   *time.Time `json:"archived_at"`
	Version      int        `json:"version"`
}

type TaxClassInput struct {
	Name       string `json:"name"`
	SupplyKind string `json:"supply_kind"`
	Code       string `json:"code"`
	// Create only: the first rate.
	Rate          *string `json:"rate"`
	CessRate      *string `json:"cess_rate"`
	EffectiveFrom *string `json:"effective_from"`
	Version       *int    `json:"version"` // update only
}

type RateInput struct {
	Rate          string  `json:"rate"`
	CessRate      *string `json:"cess_rate"`
	EffectiveFrom string  `json:"effective_from"`
}

var hsnPattern = regexp.MustCompile(`^[0-9]{4}([0-9]{2}){0,2}$`)

var cessSpec = money.Spec{MaxScale: 4, Max: ptrDec(decimal.NewFromInt(400))}

func ptrDec(d decimal.Decimal) *decimal.Decimal { return &d }

func parseDate(f httpx.FieldErrors, field, s string) time.Time {
	d, err := time.Parse(dateLayout, strings.TrimSpace(s))
	if err != nil {
		f.Add(field, "Use a date like 2025-04-01.")
		return time.Time{}
	}
	if d.Before(GSTStart) {
		f.Add(field, "Dates before GST (2017-07-01) aren't supported.")
	}
	return d
}

func (in *TaxClassInput) validate(update bool) (rate, cess decimal.Decimal, from time.Time, err error) {
	f := httpx.FieldErrors{}
	in.Name = strings.TrimSpace(in.Name)
	in.Code = strings.TrimSpace(in.Code)
	if n := runes(in.Name); n < 1 || n > 80 {
		f.Add("name", "Enter a name, e.g. \"GST 18%\" (up to 80 characters).")
	}
	if in.SupplyKind == "" {
		in.SupplyKind = "goods"
	}
	if in.SupplyKind != "goods" && in.SupplyKind != "services" {
		f.Add("supply_kind", "Use goods or services.")
	}
	if !hsnPattern.MatchString(in.Code) {
		f.Add("code", "Enter the HSN/SAC code: 4, 6 or 8 digits.")
	}
	if update {
		if in.Version == nil {
			f.Add("version", "Send the version you edited.")
		}
		if in.Rate != nil || in.CessRate != nil || in.EffectiveFrom != nil {
			f.Add("rate", "Change rates with POST /tax-classes/{id}/rates so history is kept.")
		}
		return rate, cess, from, f.Err()
	}
	if in.Rate == nil {
		f.Add("rate", "Enter the GST rate, e.g. 18.")
	} else if r, err := money.Parse(*in.Rate, money.Rate); err != nil {
		f.Add("rate", err.Error())
	} else {
		rate = r
	}
	if in.CessRate != nil {
		if c, err := money.Parse(*in.CessRate, cessSpec); err != nil {
			f.Add("cess_rate", err.Error())
		} else {
			cess = c
		}
	}
	from = GSTStart
	if in.EffectiveFrom != nil {
		from = parseDate(f, "effective_from", *in.EffectiveFrom)
	}
	return rate, cess, from, f.Err()
}

func taxClassWriteErr(err error) error {
	switch {
	case database.IsUniqueViolation(err, "tax_classes_name_uq"):
		return apperr.Conflict("DUPLICATE_NAME", "A tax class with this name already exists.")
	case database.IsExclusionViolation(err, "tax_class_rates_no_overlap"):
		return apperr.Conflict("RATE_OVERLAP", "This rate's dates overlap another rate of the same tax class.")
	}
	return err
}

func (s *Service) TaxClasses(ctx context.Context, includeArchived bool) ([]TaxClass, error) {
	out := []TaxClass{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, name, jurisdiction, supply_kind, code, archived_at, version
			FROM tax_classes WHERE $1 OR archived_at IS NULL ORDER BY lower(name), id`, includeArchived)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (TaxClass, error) {
			var c TaxClass
			err := r.Scan(&c.ID, &c.Name, &c.Jurisdiction, &c.SupplyKind, &c.Code, &c.ArchivedAt, &c.Version)
			return c, err
		})
		if err != nil {
			return err
		}
		return attachRates(ctx, tx, out)
	})
	return out, err
}

func (s *Service) TaxClass(ctx context.Context, id uuid.UUID) (TaxClass, error) {
	var c TaxClass
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var err error
		c, err = loadTaxClass(ctx, tx, id)
		return err
	})
	return c, err
}

func loadTaxClass(ctx context.Context, tx pgx.Tx, id uuid.UUID) (TaxClass, error) {
	var c TaxClass
	err := tx.QueryRow(ctx, `SELECT id, name, jurisdiction, supply_kind, code, archived_at, version
		FROM tax_classes WHERE id = $1`, id).Scan(&c.ID, &c.Name, &c.Jurisdiction, &c.SupplyKind, &c.Code, &c.ArchivedAt, &c.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return c, apperr.NotFound("Tax class not found.")
	}
	if err != nil {
		return c, err
	}
	list := []TaxClass{c}
	if err := attachRates(ctx, tx, list); err != nil {
		return c, err
	}
	return list[0], nil
}

// attachRates loads rate history and picks the rate in force today in the
// tenant's time zone.
func attachRates(ctx context.Context, tx pgx.Tx, classes []TaxClass) error {
	if len(classes) == 0 {
		return nil
	}
	ids := make([]uuid.UUID, len(classes))
	idx := map[uuid.UUID]int{}
	for i, c := range classes {
		ids[i] = c.ID
		idx[c.ID] = i
		classes[i].Rates = []TaxRate{}
	}
	var today time.Time
	if err := tx.QueryRow(ctx, `SELECT (now() AT TIME ZONE timezone)::date FROM tenants WHERE id = app_current_tenant()`).Scan(&today); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, tax_class_id, rate::text, cess_rate::text, effective_from, effective_to
		FROM tax_class_rates WHERE tax_class_id = ANY($1) ORDER BY effective_from DESC`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			r        TaxRate
			classID  uuid.UUID
			rate, cs string
			from     time.Time
			to       *time.Time
		)
		if err := rows.Scan(&r.ID, &classID, &rate, &cs, &from, &to); err != nil {
			return err
		}
		r.Rate = money.FormatRate(decimal.RequireFromString(rate))
		r.CessRate = money.FormatRate(decimal.RequireFromString(cs))
		r.EffectiveFrom = from.Format(dateLayout)
		if to != nil {
			s := to.Format(dateLayout)
			r.EffectiveTo = &s
		}
		c := &classes[idx[classID]]
		c.Rates = append(c.Rates, r)
		if !from.After(today) && (to == nil || today.Before(*to)) {
			cur := r
			c.CurrentRate = &cur
		}
	}
	return rows.Err()
}

func (s *Service) CreateTaxClass(ctx context.Context, in TaxClassInput) (TaxClass, error) {
	rate, cess, from, err := in.validate(false)
	if err != nil {
		return TaxClass{}, err
	}
	var c TaxClass
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		id := uuid.Must(uuid.NewV7())
		t := tc(ctx)
		if _, err := tx.Exec(ctx, `INSERT INTO tax_classes (id, tenant_id, name, supply_kind, code) VALUES ($1, $2, $3, $4, $5)`,
			id, t.TenantID, in.Name, in.SupplyKind, in.Code); err != nil {
			return taxClassWriteErr(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tax_class_rates (id, tenant_id, tax_class_id, rate, cess_rate, effective_from)
			VALUES ($1, $2, $3, $4::numeric, $5::numeric, $6)`, uuid.Must(uuid.NewV7()), t.TenantID, id, rate.String(), cess.String(), from); err != nil {
			return taxClassWriteErr(err)
		}
		var err error
		if c, err = loadTaxClass(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "tax_class.created", "tax_class", id, nil, c)
	})
	return c, err
}

func (s *Service) UpdateTaxClass(ctx context.Context, id uuid.UUID, in TaxClassInput) (TaxClass, error) {
	if _, _, _, err := in.validate(true); err != nil {
		return TaxClass{}, err
	}
	var c TaxClass
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := checkVersion(ctx, tx, "tax_classes", id, *in.Version, "Tax class not found."); err != nil {
			return err
		}
		before, err := loadTaxClass(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tax_classes SET name = $2, supply_kind = $3, code = $4, version = version + 1 WHERE id = $1`,
			id, in.Name, in.SupplyKind, in.Code); err != nil {
			return taxClassWriteErr(err)
		}
		if c, err = loadTaxClass(ctx, tx, id); err != nil {
			return err
		}
		return record(ctx, tx, "tax_class.updated", "tax_class", id, before, c)
	})
	return c, err
}

// AddRate schedules a rate change: the new rate applies from effective_from
// and the previous open-ended rate ends there. History is never rewritten.
func (s *Service) AddRate(ctx context.Context, classID uuid.UUID, in RateInput) (TaxClass, error) {
	f := httpx.FieldErrors{}
	rate, err := money.Parse(in.Rate, money.Rate)
	if err != nil {
		f.Add("rate", err.Error())
	}
	cess := decimal.Zero
	if in.CessRate != nil {
		if cess, err = money.Parse(*in.CessRate, cessSpec); err != nil {
			f.Add("cess_rate", err.Error())
		}
	}
	from := parseDate(f, "effective_from", in.EffectiveFrom)
	if err := f.Err(); err != nil {
		return TaxClass{}, err
	}
	var c TaxClass
	err = s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if err := lockRow(ctx, tx, "tax_classes", classID, "Tax class not found."); err != nil {
			return err
		}
		var latest time.Time
		var latestID uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id, effective_from FROM tax_class_rates WHERE tax_class_id = $1
			ORDER BY effective_from DESC LIMIT 1 FOR UPDATE`, classID).Scan(&latestID, &latest)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err == nil {
			if !from.After(latest) {
				return fieldErr("effective_from", "The new rate must start after the latest rate ("+latest.Format(dateLayout)+").")
			}
			if _, err := tx.Exec(ctx, `UPDATE tax_class_rates SET effective_to = $2 WHERE id = $1`, latestID, from); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO tax_class_rates (id, tenant_id, tax_class_id, rate, cess_rate, effective_from)
			VALUES ($1, $2, $3, $4::numeric, $5::numeric, $6)`, uuid.Must(uuid.NewV7()), tc(ctx).TenantID, classID,
			rate.String(), cess.String(), from); err != nil {
			return taxClassWriteErr(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE tax_classes SET version = version + 1 WHERE id = $1`, classID); err != nil {
			return err
		}
		if c, err = loadTaxClass(ctx, tx, classID); err != nil {
			return err
		}
		return record(ctx, tx, "tax_class.rate_added", "tax_class", classID, nil,
			map[string]any{"rate": rate.String(), "cess_rate": cess.String(), "effective_from": from.Format(dateLayout)})
	})
	return c, err
}

// DeleteRate removes a scheduled rate that hasn't taken effect yet (the
// latest one) and reopens the previous rate.
func (s *Service) DeleteRate(ctx context.Context, classID, rateID uuid.UUID) (TaxClass, error) {
	var c TaxClass
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var from time.Time
		var future, isLatest bool
		err := tx.QueryRow(ctx, `
			SELECT r.effective_from,
			       r.effective_from > (now() AT TIME ZONE t.timezone)::date,
			       NOT EXISTS (SELECT 1 FROM tax_class_rates o WHERE o.tax_class_id = r.tax_class_id AND o.effective_from > r.effective_from)
			FROM tax_class_rates r JOIN tenants t ON t.id = r.tenant_id
			WHERE r.id = $1 AND r.tax_class_id = $2 FOR UPDATE OF r`, rateID, classID).Scan(&from, &future, &isLatest)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Rate not found.")
		}
		if err != nil {
			return err
		}
		if !future || !isLatest {
			return apperr.Conflict("RATE_IN_EFFECT", "Only the latest rate, before it takes effect, can be deleted.")
		}
		var prev uuid.UUID
		err = tx.QueryRow(ctx, `SELECT id FROM tax_class_rates WHERE tax_class_id = $1 AND effective_to = $2`, classID, from).Scan(&prev)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.Conflict("LAST_RATE", "A tax class needs at least one rate.")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM tax_class_rates WHERE id = $1`, rateID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tax_class_rates SET effective_to = NULL WHERE id = $1`, prev); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE tax_classes SET version = version + 1 WHERE id = $1`, classID); err != nil {
			return err
		}
		if c, err = loadTaxClass(ctx, tx, classID); err != nil {
			return err
		}
		return record(ctx, tx, "tax_class.rate_deleted", "tax_class", classID,
			map[string]any{"rate_id": rateID, "effective_from": from.Format(dateLayout)}, nil)
	})
	return c, err
}

func (s *Service) ArchiveTaxClass(ctx context.Context, id uuid.UUID, archive bool) error {
	return s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		if archive {
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE tax_class_id = $1 AND archived_at IS NULL)`, id).Scan(&used); err != nil {
				return err
			}
			if used {
				return apperr.Conflict("IN_USE", "Active products use this tax class. Change or archive them first.")
			}
		}
		if err := setArchived(ctx, tx, "tax_classes", id, archive, "Tax class not found."); err != nil {
			return taxClassWriteErr(err)
		}
		return record(ctx, tx, map[bool]string{true: "tax_class.archived", false: "tax_class.restored"}[archive], "tax_class", id, nil, nil)
	})
}
