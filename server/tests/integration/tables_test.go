//go:build integration

package integration

import "testing"

type tablePrefsDTO struct {
	TableKey string `json:"table_key"`
	Columns  []struct {
		Key     string `json:"key"`
		Visible bool   `json:"visible"`
		Width   *int   `json:"width"`
	} `json:"columns"`
	SavedViews []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Query string `json:"query"`
	} `json:"saved_views"`
	UpdatedAt *string `json:"updated_at"`
}

func TestTablePreferences(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("tables"), "Tables Co")
	tok := call{token: o.AccessToken}
	const path = "/me/tables/catalog.products"

	var p tablePrefsDTO
	a.do(t, "GET", path, nil, tok).must(t, 200).into(t, &p)
	if p.TableKey != "catalog.products" || len(p.Columns) != 0 || len(p.SavedViews) != 0 || p.UpdatedAt != nil {
		t.Fatalf("defaults %+v", p)
	}

	body := map[string]any{
		"columns": []map[string]any{
			{"key": "name", "visible": true, "width": 240},
			{"key": "sku", "visible": false, "width": nil},
		},
		"saved_views": []map[string]any{{"id": "v1", "name": " Inactive ", "query": "?status=inactive&sort=-updated_at"}},
	}
	a.do(t, "PUT", path, body, tok).must(t, 200).into(t, &p)
	if p.UpdatedAt == nil || len(p.Columns) != 2 || p.Columns[1].Visible || p.Columns[1].Width != nil ||
		p.SavedViews[0].Name != "Inactive" || p.SavedViews[0].Query != "status=inactive&sort=-updated_at" {
		t.Fatalf("saved %+v", p)
	}
	a.do(t, "GET", path, nil, tok).must(t, 200).into(t, &p)
	if len(p.Columns) != 2 || p.Columns[0].Width == nil || *p.Columns[0].Width != 240 || len(p.SavedViews) != 1 {
		t.Fatalf("reloaded %+v", p)
	}

	t.Run("validation", func(t *testing.T) {
		bad := map[string]any{
			"columns": []map[string]any{{"key": "Name", "visible": true}, {"key": "sku", "visible": true, "width": 5},
				{"key": "sku", "visible": true}},
			"saved_views": []map[string]any{{"id": "a", "name": "X", "query": ""}, {"id": "a", "name": "x", "query": "q=\x01x"}},
		}
		r := a.do(t, "PUT", path, bad, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, f := range []string{"columns[0].key", "columns[1].width", "columns[2].key", "saved_views[1].id",
			"saved_views[1].name", "saved_views[1].query"} {
			if _, ok := fields[f]; !ok {
				t.Errorf("no error for %s: %v", f, fields)
			}
		}
		a.do(t, "GET", "/me/tables/Bad Key", nil, tok).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "PUT", "/me/tables/x.y.z.w", body, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("private to the user and the tenant", func(t *testing.T) {
		manager := call{token: staffToken(t, a, o, "manager")}
		a.do(t, "GET", path, nil, manager).must(t, 200).into(t, &p)
		if len(p.Columns) != 0 || p.UpdatedAt != nil {
			t.Fatalf("another user's prefs leaked: %+v", p)
		}
		other := a.signUp(t, uniqueEmail("tables-b"), "Other Tables")
		a.do(t, "GET", path, nil, call{token: other.AccessToken}).must(t, 200).into(t, &p)
		if len(p.SavedViews) != 0 {
			t.Fatalf("another tenant's prefs leaked: %+v", p)
		}
	})

	t.Run("an empty PUT resets", func(t *testing.T) {
		a.do(t, "PUT", path, map[string]any{"columns": []any{}, "saved_views": []any{}}, tok).must(t, 200)
		a.do(t, "GET", path, nil, tok).must(t, 200).into(t, &p)
		if len(p.Columns) != 0 || len(p.SavedViews) != 0 || p.UpdatedAt == nil {
			t.Fatalf("reset %+v", p)
		}
	})
}
