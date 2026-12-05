package listq

import (
	"net/http/httptest"
	"testing"
)

var spec = Spec{Sorts: map[string]string{"name": "lower(p.name)", "created_at": "p.created_at"},
	DefaultSort: "name", IDColumn: "p.id"}

func parse(t *testing.T, query string) (Params, error) {
	t.Helper()
	return Parse(httptest.NewRequest("GET", "/x?"+query, nil), spec)
}

func TestParse(t *testing.T) {
	p, err := parse(t, "")
	if err != nil || p.Page != 1 || p.PageSize != 25 || p.OrderBy() != "lower(p.name) ASC NULLS LAST, p.id ASC" {
		t.Fatalf("defaults: %+v %v %q", p, err, p.OrderBy())
	}
	p, err = parse(t, "page=3&page_size=10&sort=-created_at,name,name&q=%20tea%20")
	if err != nil || p.Offset() != 20 || p.Q != "tea" ||
		p.OrderBy() != "p.created_at DESC NULLS LAST, lower(p.name) ASC NULLS LAST, p.id ASC" {
		t.Fatalf("parsed: %+v %v %q", p, err, p.OrderBy())
	}
	for _, bad := range []string{"page=0", "page_size=101", "page_size=x", "sort=password", "sort=name%3Bdrop"} {
		if _, err := parse(t, bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	if m := (Params{Page: 2, PageSize: 25}).Meta(51); m.TotalPages != 3 || m.Total != 51 {
		t.Errorf("meta: %+v", m)
	}
}

func TestWhere(t *testing.T) {
	var w Where
	if w.SQL() != "" {
		t.Fatal("empty where")
	}
	w.Add("p.archived_at IS NULL")
	w.Add("p.status = ANY(?)", []string{"active"})
	w.Add("(p.name ILIKE ? OR v.sku ILIKE ?)", "%a%", "%a%")
	if got := w.SQL(); got != "WHERE p.archived_at IS NULL AND p.status = ANY($1) AND (p.name ILIKE $2 OR v.sku ILIKE $3)" {
		t.Fatalf("sql: %s", got)
	}
	if ph := w.Arg(5); ph != "$4" || len(w.Args()) != 4 {
		t.Fatalf("arg: %s %d", ph, len(w.Args()))
	}
	if got := LikePattern(`50%_off\`); got != `%50\%\_off\\%` {
		t.Fatalf("like: %s", got)
	}
}
