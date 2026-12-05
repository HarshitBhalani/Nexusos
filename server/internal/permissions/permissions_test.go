package permissions

import (
	"regexp"
	"testing"
)

var keyPattern = regexp.MustCompile(`^[a-z_]+\.[a-z_]+\.[a-z_]+$`)

func TestCatalogueKeysAreWellFormed(t *testing.T) {
	for _, p := range All() {
		if !keyPattern.MatchString(p.Key) {
			t.Errorf("bad key %q", p.Key)
		}
		if p.Module == "" || p.Description == "" {
			t.Errorf("%s: module and description are required", p.Key)
		}
		if p.Module != p.Key[:len(p.Module)] {
			t.Errorf("%s: module %q must be the key prefix", p.Key, p.Module)
		}
	}
}

func TestTemplatesReferenceKnownPermissions(t *testing.T) {
	seen := map[string]bool{}
	owners := 0
	for _, tpl := range Templates {
		if seen[tpl.Key] {
			t.Errorf("duplicate template %q", tpl.Key)
		}
		seen[tpl.Key] = true
		if tpl.IsOwner {
			owners++
			if len(tpl.Permissions) != 0 {
				t.Errorf("owner template must not list permissions")
			}
		}
		for _, k := range tpl.Permissions {
			if _, ok := Lookup(k); !ok {
				t.Errorf("template %s references unknown permission %s", tpl.Key, k)
			}
		}
	}
	if owners != 1 {
		t.Errorf("want exactly one owner template, got %d", owners)
	}
}

func TestSetEvaluation(t *testing.T) {
	branchA, branchB := "a", "b"
	s := NewSet([]string{OrgBranchView, TenantSettingsView}, false, false, []string{branchA})

	if !s.Has(TenantSettingsView) || s.Has(TenantSettingsManage) {
		t.Error("tenant-wide permission evaluation wrong")
	}
	if !s.HasInBranch(OrgBranchView, branchA) || s.HasInBranch(OrgBranchView, branchB) {
		t.Error("branch scoping wrong")
	}
	if s.HasInBranch(TenantSettingsManage, branchA) {
		t.Error("missing permission granted in branch")
	}

	owner := NewSet(nil, true, true, nil)
	if !owner.Has(AuditLogView) || !owner.HasInBranch(OrgBranchView, branchB) {
		t.Error("owner must hold every permission in every branch")
	}
	if owner.Has("made.up.key") {
		t.Error("owner must not hold keys outside the catalogue")
	}
}
