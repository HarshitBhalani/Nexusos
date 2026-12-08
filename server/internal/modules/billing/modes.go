package billing

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/nexusos/nexusos/server/internal/shared/apperr"
	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/rowops"
)

// ModeTypes are the kinds of payment mode. Only cash takes a tendered amount.
var ModeTypes = []string{"cash", "upi", "card", "bank", "cheque", "other"}

type PaymentMode struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Active   bool      `json:"active"`
	Position int       `json:"position"`
	Version  int       `json:"version"`
}

type PaymentModeInput struct {
	Name     *string `json:"name"`
	Type     *string `json:"type"`
	Active   *bool   `json:"active"`
	Position *int    `json:"position"`
	Version  *int    `json:"version"` // required on update
}

const modeColumns = `id, name, type, active, position, version`

func scanMode(row pgx.Row) (PaymentMode, error) {
	var m PaymentMode
	err := row.Scan(&m.ID, &m.Name, &m.Type, &m.Active, &m.Position, &m.Version)
	return m, err
}

func errModeNotFound() error { return apperr.NotFound("Payment mode not found.") }

// PaymentModes lists the modes in display order; inactive ones only on request.
func (s *Service) PaymentModes(ctx context.Context, includeInactive bool) ([]PaymentMode, error) {
	out := []PaymentMode{}
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT `+modeColumns+` FROM payment_modes WHERE active OR $1
			ORDER BY position, lower(name), id`, includeInactive)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PaymentMode, error) { return scanMode(r) })
		return err
	})
	return out, err
}

func validateMode(in PaymentModeInput, create bool, f httpx.FieldErrors) {
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		in.Name = &n
		if n == "" || len([]rune(n)) > 60 {
			f.Add("name", "Enter a name of up to 60 characters.")
		}
	} else if create {
		f.Add("name", "Enter a name.")
	}
	if in.Type != nil && !slices.Contains(ModeTypes, *in.Type) {
		f.Add("type", "Use cash, upi, card, bank, cheque or other.")
	} else if in.Type == nil && create {
		f.Add("type", "Choose a type.")
	}
	if in.Position != nil && (*in.Position < 0 || *in.Position > 999) {
		f.Add("position", "Use 0–999.")
	}
	if !create && in.Version == nil {
		f.Add("version", "Required.")
	}
}

func modeConflict(err error) error {
	var pg *pgconn.PgError
	if errors.As(err, &pg) && pg.Code == "23505" {
		return rowops.FieldErr("name", "A payment mode with this name already exists.")
	}
	return err
}

func (s *Service) CreatePaymentMode(ctx context.Context, in PaymentModeInput) (PaymentMode, error) {
	f := httpx.FieldErrors{}
	validateMode(in, true, f)
	if err := f.Err(); err != nil {
		return PaymentMode{}, err
	}
	active, position := true, 0
	if in.Active != nil {
		active = *in.Active
	}
	if in.Position != nil {
		position = *in.Position
	}
	var m PaymentMode
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		t := rowops.Tenancy(ctx)
		var err error
		m, err = scanMode(tx.QueryRow(ctx, `INSERT INTO payment_modes (id, tenant_id, name, type, active, position)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING `+modeColumns,
			uuid.Must(uuid.NewV7()), t.TenantID, strings.TrimSpace(*in.Name), *in.Type, active, position))
		if err != nil {
			return modeConflict(err)
		}
		return rowops.Record(ctx, tx, "payment_mode.created", "payment_mode", m.ID, nil, m)
	})
	return m, err
}

func (s *Service) UpdatePaymentMode(ctx context.Context, id uuid.UUID, in PaymentModeInput) (PaymentMode, error) {
	f := httpx.FieldErrors{}
	validateMode(in, false, f)
	if err := f.Err(); err != nil {
		return PaymentMode{}, err
	}
	var after PaymentMode
	err := s.tx.WithTenantTx(ctx, func(tx pgx.Tx) error {
		before, err := scanMode(tx.QueryRow(ctx, `SELECT `+modeColumns+` FROM payment_modes WHERE id = $1 FOR UPDATE`, id))
		if errors.Is(err, pgx.ErrNoRows) {
			return errModeNotFound()
		}
		if err != nil {
			return err
		}
		if before.Version != *in.Version {
			return rowops.ErrVersion()
		}
		next := before
		if in.Name != nil {
			next.Name = strings.TrimSpace(*in.Name)
		}
		if in.Type != nil {
			next.Type = *in.Type
		}
		if in.Active != nil {
			next.Active = *in.Active
		}
		if in.Position != nil {
			next.Position = *in.Position
		}
		after, err = scanMode(tx.QueryRow(ctx, `UPDATE payment_modes SET name = $2, type = $3, active = $4, position = $5,
			version = version + 1 WHERE id = $1 RETURNING `+modeColumns, id, next.Name, next.Type, next.Active, next.Position))
		if err != nil {
			return modeConflict(err)
		}
		return rowops.Record(ctx, tx, "payment_mode.updated", "payment_mode", id, before, after)
	})
	return after, err
}
