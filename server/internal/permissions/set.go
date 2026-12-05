package permissions

import "sort"

// Set is the effective access of one membership inside one tenant.
type Set struct {
	keys        map[string]bool
	isOwner     bool
	allBranches bool
	branches    map[string]bool
}

// NewSet builds an evaluated permission set. Unknown keys are dropped so a
// stale role row can never grant something outside the catalogue.
func NewSet(keys []string, isOwner, allBranches bool, branchIDs []string) Set {
	s := Set{keys: map[string]bool{}, isOwner: isOwner, allBranches: allBranches || isOwner, branches: map[string]bool{}}
	for _, k := range keys {
		if _, ok := byKey[k]; ok {
			s.keys[k] = true
		}
	}
	for _, b := range branchIDs {
		s.branches[b] = true
	}
	return s
}

// Has reports whether the permission is held at all (in at least one branch
// for branch-scoped keys).
func (s Set) Has(key string) bool {
	if _, ok := byKey[key]; !ok {
		return false
	}
	return s.isOwner || s.keys[key]
}

// HasInBranch reports whether the permission applies to branchID.
func (s Set) HasInBranch(key, branchID string) bool {
	return s.Has(key) && s.CanAccessBranch(branchID)
}

// CanAccessBranch reports whether the membership may act in branchID.
func (s Set) CanAccessBranch(branchID string) bool {
	return s.allBranches || s.branches[branchID]
}

// AllBranches reports whether access is not restricted to a branch list.
func (s Set) AllBranches() bool { return s.allBranches }

// BranchIDs returns the allowed branch IDs (empty when AllBranches).
func (s Set) BranchIDs() []string {
	out := make([]string, 0, len(s.branches))
	for b := range s.branches {
		out = append(out, b)
	}
	sort.Strings(out)
	return out
}

// Keys returns the effective permission keys, sorted.
func (s Set) Keys() []string {
	var out []string
	for _, p := range catalogue {
		if s.isOwner || s.keys[p.Key] {
			out = append(out, p.Key)
		}
	}
	sort.Strings(out)
	return out
}

func (s Set) IsOwner() bool { return s.isOwner }
