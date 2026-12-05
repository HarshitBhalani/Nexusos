package dataio

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"github.com/nexusos/nexusos/server/internal/shared/httpx"
	"github.com/nexusos/nexusos/server/internal/shared/money"
)

// nameIndex maps lower-cased names to ids; a name used twice maps to
// several ids and is reported as ambiguous.
type nameIndex map[string][]uuid.UUID

func loadNames(ctx context.Context, tx pgx.Tx, q string) (nameIndex, error) {
	rows, err := tx.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	idx := nameIndex{}
	for rows.Next() {
		var id uuid.UUID
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, err
		}
		k := strings.ToLower(strings.TrimSpace(name))
		idx[k] = append(idx[k], id)
	}
	return idx, rows.Err()
}

// find resolves a cell to an id; ok=false when the cell is empty.
func (n nameIndex) find(cell, col, what string, f httpx.FieldErrors) (*uuid.UUID, bool) {
	if cell == "" {
		return nil, false
	}
	ids := n[strings.ToLower(cell)]
	switch len(ids) {
	case 0:
		f.Add(col, "No "+what+" named \""+cell+"\".")
		return nil, true
	case 1:
		return &ids[0], true
	default:
		f.Add(col, "Several "+what+"s are named \""+cell+"\".")
		return nil, true
	}
}

func parseMoney(cell, col string, spec money.Spec, f httpx.FieldErrors) *decimal.Decimal {
	if cell == "" {
		return nil
	}
	d, err := money.Parse(strings.ReplaceAll(cell, ",", ""), spec)
	if err != nil {
		f.Add(col, err.Error())
		return nil
	}
	return &d
}

func parseBool(cell, col string, f httpx.FieldErrors) *bool {
	switch strings.ToLower(cell) {
	case "":
		return nil
	case "yes", "y", "true", "1":
		t := true
		return &t
	case "no", "n", "false", "0":
		v := false
		return &v
	}
	f.Add(col, "Use yes or no.")
	return nil
}

func parseInt(cell, col string, min, max int, f httpx.FieldErrors) *int {
	if cell == "" {
		return nil
	}
	n, err := strconv.Atoi(cell)
	if err != nil || n < min || n > max {
		f.Add(col, "Use a whole number from "+strconv.Itoa(min)+" to "+strconv.Itoa(max)+".")
		return nil
	}
	return &n
}

func oneOf(cell, col string, allowed []string, f httpx.FieldErrors) *string {
	if cell == "" {
		return nil
	}
	v := strings.ToLower(cell)
	for _, a := range allowed {
		if v == a {
			return &v
		}
	}
	f.Add(col, "Use "+strings.Join(allowed, " or ")+".")
	return nil
}

func ptr[T any](v T) *T { return &v }

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func decStr(d *decimal.Decimal) *string {
	if d == nil {
		return nil
	}
	return ptr(d.String())
}

// sameMoney compares two optional decimal strings by value.
func sameMoney(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	da, err1 := decimal.NewFromString(*a)
	db, err2 := decimal.NewFromString(*b)
	return err1 == nil && err2 == nil && da.Equal(db)
}

func sameStr(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameID(a, b *uuid.UUID) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func fmtMoney(s *string) string {
	if s == nil {
		return ""
	}
	return money.FormatDB(*s)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
