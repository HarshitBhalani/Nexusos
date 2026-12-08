//go:build integration

package integration

import "testing"

// TestMyBranches: every member can list the branches they may work in
// (org.branch.view is not needed); a branch-limited member sees only theirs.
func TestMyBranches(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	w := newShopWorld(t, a, "Branch List")
	type br struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		IsDefault  bool   `json:"is_default"`
		Accessible bool   `json:"accessible"`
	}

	var all []br
	a.do(t, "GET", "/me/branches", nil, w.tok).must(t, 200).into(t, &all)
	ids := map[string]bool{}
	for _, b := range all {
		ids[b.ID] = true
	}
	for _, want := range []string{w.b1, w.b2, w.sweet} {
		if !ids[want] {
			t.Fatalf("owner list misses %s: %+v", want, all)
		}
	}

	cashier := staffTokenIn(t, a, w.owner, "cashier", w.b2)
	var mine []br
	a.do(t, "GET", "/me/branches", nil, call{token: cashier}).must(t, 200).into(t, &mine)
	if len(mine) != 1 || mine[0].ID != w.b2 || mine[0].Name != "Second" {
		t.Fatalf("cashier branches = %+v, want only Second", mine)
	}
	var every []br
	a.do(t, "GET", "/me/branches?all=true", nil, call{token: cashier}).must(t, 200).into(t, &every)
	acc := map[string]bool{}
	for _, b := range every {
		acc[b.ID] = b.Accessible
	}
	if len(every) != len(all) || !acc[w.b2] || acc[w.b1] || acc[w.sweet] {
		t.Fatalf("all=true for cashier = %+v", every)
	}

	// Another tenant's member sees none of these.
	other := newShopWorld(t, a, "Other Shop")
	var theirs []br
	a.do(t, "GET", "/me/branches", nil, other.tok).must(t, 200).into(t, &theirs)
	for _, b := range theirs {
		if ids[b.ID] {
			t.Fatalf("tenant leak: %+v", b)
		}
	}
}
