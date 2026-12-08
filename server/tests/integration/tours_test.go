//go:build integration

package integration

import "testing"

type tourDTO struct {
	Key       string `json:"key"`
	Status    string `json:"status"`
	UpdatedAt string `json:"updated_at"`
}

func TestTours(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("tours"), "Tours Co")
	tok := call{token: o.AccessToken}

	var list []tourDTO
	a.do(t, "GET", "/me/tours", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 0 {
		t.Fatalf("new user has tours %+v", list)
	}

	var one tourDTO
	a.do(t, "PUT", "/me/tours/welcome", map[string]any{"status": "dismissed"}, tok).must(t, 200).into(t, &one)
	if one.Key != "welcome" || one.Status != "dismissed" || one.UpdatedAt == "" {
		t.Fatalf("saved %+v", one)
	}
	// Replaying and finishing a dismissed tour overwrites the outcome.
	a.do(t, "PUT", "/me/tours/welcome", map[string]any{"status": "completed"}, tok).must(t, 200)
	a.do(t, "PUT", "/me/tours/management_basics", map[string]any{"status": "completed"}, tok).must(t, 200)
	a.do(t, "GET", "/me/tours", nil, tok).must(t, 200).into(t, &list)
	if len(list) != 2 || list[0].Key != "management_basics" || list[1].Key != "welcome" || list[1].Status != "completed" {
		t.Fatalf("list %+v", list)
	}

	t.Run("validation", func(t *testing.T) {
		a.do(t, "PUT", "/me/tours/welcome", map[string]any{"status": "seen"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PUT", "/me/tours/Bad-Key", map[string]any{"status": "completed"}, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("private to the user and the tenant", func(t *testing.T) {
		manager := call{token: staffToken(t, a, o, "manager")}
		a.do(t, "GET", "/me/tours", nil, manager).must(t, 200).into(t, &list)
		if len(list) != 0 {
			t.Fatalf("another user's tours leaked: %+v", list)
		}
		other := a.signUp(t, uniqueEmail("tours-b"), "Other Tours")
		a.do(t, "GET", "/me/tours", nil, call{token: other.AccessToken}).must(t, 200).into(t, &list)
		if len(list) != 0 {
			t.Fatalf("another tenant's tours leaked: %+v", list)
		}
	})
}
