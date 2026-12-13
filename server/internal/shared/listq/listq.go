// Package listq implements the list conventions of doc 10: page/page_size
// pagination, an allowlisted multi-field sort with a final id tie-breaker,
// a free-text query and a small parameterised WHERE builder.
package listq

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/nexusos/nexusos/server/internal/shared/httpx"
)

const (
	DefaultPageSize = 25
	MaxPageSize     = 100
)

// Spec describes one list endpoint.
type Spec struct {
	// Sorts maps API sort names to SQL expressions (trusted constants).
	Sorts map[string]string
	// DefaultSort is used when ?sort is absent, e.g. "name" or "-created_at".
	DefaultSort string
	// IDColumn is the tie-breaker, e.g. "p.id".
	IDColumn string
}

type term struct {
	expr string
	desc bool
}

// Params are the parsed list parameters.
type Params struct {
	Page     int
	PageSize int
	Q        string
	order    []term
	idColumn string
}

// DefaultParams constructs Params with Spec's DefaultSort and IDColumn.
func (spec Spec) DefaultParams(pageSize int) Params {
	if pageSize < 1 || pageSize > MaxPageSize {
		pageSize = DefaultPageSize
	}
	p := Params{Page: 1, PageSize: pageSize, idColumn: spec.IDColumn}
	for _, raw := range strings.Split(spec.DefaultSort, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		desc := strings.HasPrefix(name, "-")
		name = strings.TrimPrefix(name, "-")
		if expr, ok := spec.Sorts[name]; ok {
			p.order = append(p.order, term{expr: expr, desc: desc})
		}
	}
	return p
}

// Parse reads page, page_size, sort and q. Invalid values are a 422 with
// field details.
func Parse(r *http.Request, spec Spec) (Params, error) {
	qs := r.URL.Query()
	f := httpx.FieldErrors{}
	p := Params{Page: 1, PageSize: DefaultPageSize, idColumn: spec.IDColumn}

	if v := qs.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100_000 {
			f.Add("page", "Use a page number of 1 or more.")
		} else {
			p.Page = n
		}
	}
	if v := qs.Get("page_size"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxPageSize {
			f.Add("page_size", fmt.Sprintf("Use a page size from 1 to %d.", MaxPageSize))
		} else {
			p.PageSize = n
		}
	}
	p.Q = strings.TrimSpace(qs.Get("q"))
	if len(p.Q) > 100 {
		f.Add("q", "Search text is too long.")
	}

	sort := qs.Get("sort")
	if sort == "" {
		sort = spec.DefaultSort
	}
	seen := map[string]bool{}
	for _, raw := range strings.Split(sort, ",") {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		desc := strings.HasPrefix(name, "-")
		name = strings.TrimPrefix(name, "-")
		expr, ok := spec.Sorts[name]
		if !ok {
			f.Add("sort", fmt.Sprintf("Can't sort by %q. Allowed: %s.", name, allowed(spec)))
			break
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		p.order = append(p.order, term{expr: expr, desc: desc})
	}
	if len(p.order) > 3 {
		f.Add("sort", "Sort by at most 3 fields.")
	}
	return p, f.Err()
}

func allowed(spec Spec) string {
	names := make([]string, 0, len(spec.Sorts))
	for k := range spec.Sorts {
		names = append(names, k)
	}
	// Small maps; sort for a stable message.
	for i := 1; i < len(names); i++ {
		for j := i; j > 0 && names[j] < names[j-1]; j-- {
			names[j], names[j-1] = names[j-1], names[j]
		}
	}
	return strings.Join(names, ", ")
}

// OrderBy returns the ORDER BY clause body, always ending with the id.
func (p Params) OrderBy() string {
	parts := make([]string, 0, len(p.order)+1)
	for _, t := range p.order {
		dir := "ASC"
		if t.desc {
			dir = "DESC"
		}
		parts = append(parts, t.expr+" "+dir+" NULLS LAST")
	}
	return strings.Join(append(parts, p.idColumn+" ASC"), ", ")
}

func (p Params) Limit() int  { return p.PageSize }
func (p Params) Offset() int { return (p.Page - 1) * p.PageSize }

// Meta is the pagination block of a list response.
type Meta struct {
	Page       int `json:"page"`
	PageSize   int `json:"page_size"`
	Total      int `json:"total"`
	TotalPages int `json:"total_pages"`
}

func (p Params) Meta(total int) Meta {
	pages := (total + p.PageSize - 1) / p.PageSize
	return Meta{Page: p.Page, PageSize: p.PageSize, Total: total, TotalPages: pages}
}

// Where accumulates AND-ed conditions with positional arguments. Conditions
// use "?" for arguments; they're renumbered to $n.
type Where struct {
	conds []string
	args  []any
}

func (w *Where) Add(cond string, args ...any) {
	var b strings.Builder
	i := 0
	for _, r := range cond {
		if r == '?' && i < len(args) {
			w.args = append(w.args, args[i])
			i++
			fmt.Fprintf(&b, "$%d", len(w.args))
			continue
		}
		b.WriteRune(r)
	}
	w.conds = append(w.conds, b.String())
}

// Arg appends a value and returns its placeholder, for use outside Add.
func (w *Where) Arg(v any) string {
	w.args = append(w.args, v)
	return fmt.Sprintf("$%d", len(w.args))
}

// SQL returns "WHERE ..." or "".
func (w *Where) SQL() string {
	if len(w.conds) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(w.conds, " AND ")
}

func (w *Where) Args() []any { return w.args }

// LikePattern escapes s for ILIKE '%s%'.
func LikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(s) + "%"
}

// Filters parses common filter parameters, collecting errors.
type Filters struct {
	r *http.Request
	f httpx.FieldErrors
}

func NewFilters(r *http.Request) *Filters { return &Filters{r: r, f: httpx.FieldErrors{}} }

// UUID returns the parsed ?name (nil when absent).
func (fl *Filters) UUID(name string) *uuid.UUID {
	v := fl.r.URL.Query().Get(name)
	if v == "" {
		return nil
	}
	id, err := uuid.Parse(v)
	if err != nil {
		fl.f.Add(name, "Invalid id.")
		return nil
	}
	return &id
}

// Enum returns the comma-separated values of ?name, each from allowed.
func (fl *Filters) Enum(name string, allowed ...string) []string {
	v := fl.r.URL.Query().Get(name)
	if v == "" {
		return nil
	}
	var out []string
	for _, s := range strings.Split(v, ",") {
		s = strings.TrimSpace(s)
		ok := false
		for _, a := range allowed {
			ok = ok || s == a
		}
		if !ok {
			fl.f.Add(name, "Allowed values: "+strings.Join(allowed, ", ")+".")
			return nil
		}
		out = append(out, s)
	}
	return out
}

// Bool returns ?name as a bool (def when absent).
func (fl *Filters) Bool(name string, def bool) bool {
	switch fl.r.URL.Query().Get(name) {
	case "":
		return def
	case "true", "1":
		return true
	case "false", "0":
		return false
	}
	fl.f.Add(name, "Use true or false.")
	return def
}

func (fl *Filters) Err() error { return fl.f.Err() }
