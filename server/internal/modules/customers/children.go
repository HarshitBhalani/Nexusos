package customers

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/validate"
)

const (
	maxContacts  = 20
	maxAddresses = 20
)

// ───────────────────────────── Contacts ─────────────────────────────

type Contact struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	Designation string    `json:"designation"`
	Phone       *string   `json:"phone"`
	Email       *string   `json:"email"`
	IsPrimary   bool      `json:"is_primary"`
}

type ContactInput struct {
	Name        string  `json:"name"`
	Designation *string `json:"designation"`
	Phone       *string `json:"phone"`
	Email       *string `json:"email"`
	IsPrimary   bool    `json:"is_primary"`
}

func (c *ContactInput) validate(prefix string, f httpx.FieldErrors) {
	c.Name = trimmed(c.Name)
	if n := runes(c.Name); n < 1 || n > 120 {
		f.Add(prefix+"name", "Use 1–120 characters.")
	}
	if c.Designation != nil {
		d := trimmed(*c.Designation)
		c.Designation = &d
		if runes(d) > 80 {
			f.Add(prefix+"designation", "Use at most 80 characters.")
		}
	}
	if c.Phone = optText(c.Phone); c.Phone != nil {
		if p, ok := validate.Phone(*c.Phone); ok {
			c.Phone = &p
		} else {
			f.Add(prefix+"phone", "Enter 7–15 digits, optionally starting with +.")
		}
	}
	if c.Email = optText(c.Email); c.Email != nil {
		if e, ok := validate.Email(*c.Email); ok {
			c.Email = &e
		} else {
			f.Add(prefix+"email", "Enter a valid email address.")
		}
	}
}

// validateContacts checks a create payload; with no primary flagged, the
// first contact becomes primary.
func validateContacts(in []ContactInput, f httpx.FieldErrors) []ContactInput {
	if len(in) > maxContacts {
		f.Add("contacts", fmt.Sprintf("Add at most %d contacts.", maxContacts))
		return nil
	}
	primaries := 0
	for i := range in {
		in[i].validate(fmt.Sprintf("contacts[%d].", i), f)
		if in[i].IsPrimary {
			primaries++
		}
	}
	if primaries > 1 {
		f.Add("contacts", "Only one contact can be primary.")
	}
	if primaries == 0 && len(in) > 0 {
		in[0].IsPrimary = true
	}
	return in
}

func insertContact(ctx context.Context, tx pgx.Tx, id, customerID uuid.UUID, c ContactInput) error {
	designation := ""
	if c.Designation != nil {
		designation = *c.Designation
	}
	_, err := tx.Exec(ctx, `INSERT INTO customer_contacts (id, tenant_id, customer_id, name, designation, phone, email, is_primary)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		id, tc(ctx).TenantID, customerID, c.Name, designation, c.Phone, c.Email, c.IsPrimary)
	return err
}

func loadContacts(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) ([]Contact, error) {
	rows, err := tx.Query(ctx, `SELECT id, name, designation, phone, email, is_primary FROM customer_contacts
		WHERE customer_id = $1 ORDER BY is_primary DESC, created_at, id`, customerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Contact, error) {
		var c Contact
		err := r.Scan(&c.ID, &c.Name, &c.Designation, &c.Phone, &c.Email, &c.IsPrimary)
		return c, err
	})
}

// ───────────────────────────── Addresses ─────────────────────────────

type Address struct {
	ID                uuid.UUID `json:"id"`
	Label             string    `json:"label"`
	Line1             string    `json:"line1"`
	Line2             string    `json:"line2"`
	City              string    `json:"city"`
	State             string    `json:"state"`
	StateCode         *string   `json:"state_code"`
	PostalCode        string    `json:"postal_code"`
	Country           string    `json:"country"`
	IsDefaultBilling  bool      `json:"is_default_billing"`
	IsDefaultShipping bool      `json:"is_default_shipping"`
}

type AddressInput struct {
	Label             string  `json:"label"`
	Line1             string  `json:"line1"`
	Line2             string  `json:"line2"`
	City              string  `json:"city"`
	State             string  `json:"state"`
	StateCode         *string `json:"state_code"`
	PostalCode        string  `json:"postal_code"`
	Country           string  `json:"country"`
	IsDefaultBilling  bool    `json:"is_default_billing"`
	IsDefaultShipping bool    `json:"is_default_shipping"`
}

var countryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

func (a *AddressInput) validate(prefix string, f httpx.FieldErrors) {
	check := func(p *string, name string, min, max int) {
		*p = trimmed(*p)
		if n := runes(*p); n < min || n > max {
			if min > 0 {
				f.Add(prefix+name, fmt.Sprintf("Use %d–%d characters.", min, max))
			} else {
				f.Add(prefix+name, fmt.Sprintf("Use at most %d characters.", max))
			}
		}
	}
	check(&a.Label, "label", 0, 40)
	check(&a.Line1, "line1", 1, 200)
	check(&a.Line2, "line2", 0, 200)
	check(&a.City, "city", 0, 80)
	check(&a.State, "state", 0, 80)
	check(&a.PostalCode, "postal_code", 0, 12)
	a.Country = strings.ToUpper(trimmed(a.Country))
	if a.Country == "" {
		a.Country = "IN"
	}
	if !countryPattern.MatchString(a.Country) {
		f.Add(prefix+"country", "Use a two-letter country code, e.g. IN.")
	}
	if a.StateCode = optText(a.StateCode); a.StateCode != nil && !validStateCode(*a.StateCode) {
		f.Add(prefix+"state_code", "Use a two-digit GST state code, e.g. 27.")
	}
}

// validateAddresses checks a create payload; unflagged defaults go to the
// first address.
func validateAddresses(in []AddressInput, f httpx.FieldErrors) []AddressInput {
	if len(in) > maxAddresses {
		f.Add("addresses", fmt.Sprintf("Add at most %d addresses.", maxAddresses))
		return nil
	}
	billing, shipping := 0, 0
	for i := range in {
		in[i].validate(fmt.Sprintf("addresses[%d].", i), f)
		if in[i].IsDefaultBilling {
			billing++
		}
		if in[i].IsDefaultShipping {
			shipping++
		}
	}
	if billing > 1 || shipping > 1 {
		f.Add("addresses", "Only one address can be the default billing address, and one the default shipping address.")
	}
	if len(in) > 0 {
		if billing == 0 {
			in[0].IsDefaultBilling = true
		}
		if shipping == 0 {
			in[0].IsDefaultShipping = true
		}
	}
	return in
}

func insertAddress(ctx context.Context, tx pgx.Tx, customerID uuid.UUID, a AddressInput) error {
	return insertAddressWithID(ctx, tx, uuid.Must(uuid.NewV7()), customerID, a)
}

func loadAddresses(ctx context.Context, tx pgx.Tx, customerID uuid.UUID) ([]Address, error) {
	rows, err := tx.Query(ctx, `SELECT id, label, line1, line2, city, state, state_code, postal_code, country,
			is_default_billing, is_default_shipping
		FROM customer_addresses WHERE customer_id = $1
		ORDER BY is_default_billing DESC, is_default_shipping DESC, created_at, id`, customerID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Address, error) {
		var a Address
		err := r.Scan(&a.ID, &a.Label, &a.Line1, &a.Line2, &a.City, &a.State, &a.StateCode, &a.PostalCode, &a.Country,
			&a.IsDefaultBilling, &a.IsDefaultShipping)
		return a, err
	})
}

// ───────────────────────────── Child edits ─────────────────────────────

// editChild locks a live customer, runs fn, bumps the customer's version and
// returns the reloaded customer.
func (s *Service) editChild(ctx context.Context, customerID uuid.UUID, action string, fn func(tx pgx.Tx) (uuid.UUID, error)) (Customer, error) {
	var out Customer
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		var archived bool
		err := tx.QueryRow(ctx, `SELECT archived_at IS NOT NULL FROM customers WHERE id = $1 FOR UPDATE`, customerID).Scan(&archived)
		if errors.Is(err, pgx.ErrNoRows) {
			return apperr.NotFound("Customer not found.")
		}
		if err != nil {
			return err
		}
		if archived {
			return apperr.Conflict("ARCHIVED", "Restore the customer first.")
		}
		childID, err := fn(tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE customers SET version = version + 1, updated_by = $2 WHERE id = $1`,
			customerID, tc(ctx).UserID); err != nil {
			return err
		}
		if out, err = loadCustomer(ctx, tx, customerID); err != nil {
			return err
		}
		return record(ctx, tx, action, "customer", customerID, nil, map[string]any{"child_id": childID})
	})
	return out, err
}

func countChildren(ctx context.Context, tx pgx.Tx, table string, customerID uuid.UUID) (int, error) {
	var n int
	err := tx.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE customer_id = $1`, customerID).Scan(&n)
	return n, err
}

// childExists reports whether the child row belongs to the customer.
func childExists(ctx context.Context, tx pgx.Tx, table string, customerID, id uuid.UUID, notFound string) error {
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1 AND customer_id = $2)`, id, customerID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return apperr.NotFound(notFound)
	}
	return nil
}

func (s *Service) SaveContact(ctx context.Context, customerID uuid.UUID, contactID *uuid.UUID, in ContactInput) (Customer, error) {
	f := httpx.FieldErrors{}
	in.validate("", f)
	if err := f.Err(); err != nil {
		return Customer{}, err
	}
	action := map[bool]string{true: "customer.contact_added", false: "customer.contact_updated"}[contactID == nil]
	return s.editChild(ctx, customerID, action, func(tx pgx.Tx) (uuid.UUID, error) {
		n, err := countChildren(ctx, tx, "customer_contacts", customerID)
		if err != nil {
			return uuid.Nil, err
		}
		if contactID == nil && n >= maxContacts {
			return uuid.Nil, apperr.Conflict("LIMIT_REACHED", fmt.Sprintf("A customer can have at most %d contacts.", maxContacts))
		}
		if contactID != nil {
			if err := childExists(ctx, tx, "customer_contacts", customerID, *contactID, "Contact not found."); err != nil {
				return uuid.Nil, err
			}
		}
		primary := in.IsPrimary || n == 0
		if primary {
			if _, err := tx.Exec(ctx, `UPDATE customer_contacts SET is_primary = false WHERE customer_id = $1 AND is_primary`, customerID); err != nil {
				return uuid.Nil, err
			}
		}
		designation := ""
		if in.Designation != nil {
			designation = *in.Designation
		}
		if contactID == nil {
			id := uuid.Must(uuid.NewV7())
			in.IsPrimary = primary
			return id, insertContact(ctx, tx, id, customerID, in)
		}
		_, err = tx.Exec(ctx, `UPDATE customer_contacts SET name = $2, designation = $3, phone = $4, email = $5,
			is_primary = is_primary OR $6 WHERE id = $1`, *contactID, in.Name, designation, in.Phone, in.Email, primary)
		return *contactID, err
	})
}

func (s *Service) DeleteContact(ctx context.Context, customerID, contactID uuid.UUID) (Customer, error) {
	return s.editChild(ctx, customerID, "customer.contact_deleted", func(tx pgx.Tx) (uuid.UUID, error) {
		var wasPrimary bool
		err := tx.QueryRow(ctx, `DELETE FROM customer_contacts WHERE id = $1 AND customer_id = $2 RETURNING is_primary`,
			contactID, customerID).Scan(&wasPrimary)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, apperr.NotFound("Contact not found.")
		}
		if err != nil {
			return uuid.Nil, err
		}
		if wasPrimary { // promote the oldest remaining contact
			_, err = tx.Exec(ctx, `UPDATE customer_contacts SET is_primary = true WHERE id =
				(SELECT id FROM customer_contacts WHERE customer_id = $1 ORDER BY created_at, id LIMIT 1)`, customerID)
		}
		return contactID, err
	})
}

func (s *Service) SaveAddress(ctx context.Context, customerID uuid.UUID, addressID *uuid.UUID, in AddressInput) (Customer, error) {
	f := httpx.FieldErrors{}
	in.validate("", f)
	if err := f.Err(); err != nil {
		return Customer{}, err
	}
	action := map[bool]string{true: "customer.address_added", false: "customer.address_updated"}[addressID == nil]
	return s.editChild(ctx, customerID, action, func(tx pgx.Tx) (uuid.UUID, error) {
		n, err := countChildren(ctx, tx, "customer_addresses", customerID)
		if err != nil {
			return uuid.Nil, err
		}
		if addressID == nil && n >= maxAddresses {
			return uuid.Nil, apperr.Conflict("LIMIT_REACHED", fmt.Sprintf("A customer can have at most %d addresses.", maxAddresses))
		}
		if addressID != nil {
			if err := childExists(ctx, tx, "customer_addresses", customerID, *addressID, "Address not found."); err != nil {
				return uuid.Nil, err
			}
		}
		billing, shipping := in.IsDefaultBilling || n == 0, in.IsDefaultShipping || n == 0
		if billing {
			if _, err := tx.Exec(ctx, `UPDATE customer_addresses SET is_default_billing = false WHERE customer_id = $1 AND is_default_billing`, customerID); err != nil {
				return uuid.Nil, err
			}
		}
		if shipping {
			if _, err := tx.Exec(ctx, `UPDATE customer_addresses SET is_default_shipping = false WHERE customer_id = $1 AND is_default_shipping`, customerID); err != nil {
				return uuid.Nil, err
			}
		}
		in.IsDefaultBilling, in.IsDefaultShipping = billing, shipping
		if addressID == nil {
			id := uuid.Must(uuid.NewV7())
			return id, insertAddressWithID(ctx, tx, id, customerID, in)
		}
		// A default is moved by flagging another address, not by unflagging this one.
		_, err = tx.Exec(ctx, `UPDATE customer_addresses SET label = $2, line1 = $3, line2 = $4, city = $5, state = $6,
				state_code = $7, postal_code = $8, country = $9,
				is_default_billing = is_default_billing OR $10, is_default_shipping = is_default_shipping OR $11
			WHERE id = $1`, *addressID, in.Label, in.Line1, in.Line2, in.City, in.State, in.StateCode, in.PostalCode, in.Country,
			billing, shipping)
		return *addressID, err
	})
}

func insertAddressWithID(ctx context.Context, tx pgx.Tx, id, customerID uuid.UUID, a AddressInput) error {
	_, err := tx.Exec(ctx, `INSERT INTO customer_addresses (id, tenant_id, customer_id, label, line1, line2, city, state,
			state_code, postal_code, country, is_default_billing, is_default_shipping)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
		id, tc(ctx).TenantID, customerID, a.Label, a.Line1, a.Line2, a.City, a.State,
		a.StateCode, a.PostalCode, a.Country, a.IsDefaultBilling, a.IsDefaultShipping)
	return err
}

func (s *Service) DeleteAddress(ctx context.Context, customerID, addressID uuid.UUID) (Customer, error) {
	return s.editChild(ctx, customerID, "customer.address_deleted", func(tx pgx.Tx) (uuid.UUID, error) {
		var billing, shipping bool
		err := tx.QueryRow(ctx, `DELETE FROM customer_addresses WHERE id = $1 AND customer_id = $2
			RETURNING is_default_billing, is_default_shipping`, addressID, customerID).Scan(&billing, &shipping)
		if errors.Is(err, pgx.ErrNoRows) {
			return uuid.Nil, apperr.NotFound("Address not found.")
		}
		if err != nil {
			return uuid.Nil, err
		}
		const oldest = `(SELECT id FROM customer_addresses WHERE customer_id = $1 ORDER BY created_at, id LIMIT 1)`
		if billing {
			if _, err := tx.Exec(ctx, `UPDATE customer_addresses SET is_default_billing = true WHERE id = `+oldest, customerID); err != nil {
				return uuid.Nil, err
			}
		}
		if shipping {
			if _, err := tx.Exec(ctx, `UPDATE customer_addresses SET is_default_shipping = true WHERE id = `+oldest, customerID); err != nil {
				return uuid.Nil, err
			}
		}
		return addressID, nil
	})
}
