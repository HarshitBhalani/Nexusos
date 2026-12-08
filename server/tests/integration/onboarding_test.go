//go:build integration

package integration

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type onboardingDTO struct {
	Status       string  `json:"status"`
	TenantStatus string  `json:"tenant_status"`
	CurrentStep  *string `json:"current_step"`
	StartedAt    *string `json:"started_at"`
	CompletedAt  *string `json:"completed_at"`
	Steps        []struct {
		Key      string          `json:"key"`
		Required bool            `json:"required"`
		Status   string          `json:"status"`
		Problem  *string         `json:"problem"`
		Draft    json.RawMessage `json:"draft"`
	} `json:"steps"`
}

func (o onboardingDTO) step(t *testing.T, key string) (status string, problem *string, draft string) {
	t.Helper()
	for _, s := range o.Steps {
		if s.Key == key {
			return s.Status, s.Problem, string(s.Draft)
		}
	}
	t.Fatalf("no step %s in %+v", key, o.Steps)
	return "", nil, ""
}

func current(o onboardingDTO) string {
	if o.CurrentStep == nil {
		return "<nil>"
	}
	return *o.CurrentStep
}

type tenantDTO struct {
	Status   string  `json:"status"`
	State    *string `json:"state"`
	Timezone string  `json:"timezone"`
	Settings struct {
		DateFormat     string   `json:"date_format"`
		FYStartMonth   int      `json:"fy_start_month"`
		EnabledModules []string `json:"enabled_modules"`
	} `json:"settings"`
	Version int `json:"version"`
}

func TestOnboarding(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	owner := a.signUp(t, uniqueEmail("onb"), "Onboard Traders")
	tok := call{token: owner.AccessToken}

	get := func(t *testing.T) onboardingDTO {
		t.Helper()
		var o onboardingDTO
		a.do(t, "GET", "/onboarding", nil, tok).must(t, 200).into(t, &o)
		return o
	}
	tenant := func(t *testing.T) tenantDTO {
		t.Helper()
		var x tenantDTO
		a.do(t, "GET", "/tenant", nil, tok).must(t, 200).into(t, &x)
		return x
	}

	t.Run("a new business starts at the first step", func(t *testing.T) {
		o := get(t)
		if o.Status != "not_started" || o.TenantStatus != "onboarding" || current(o) != "business_profile" || o.StartedAt != nil {
			t.Fatalf("fresh: %+v", o)
		}
		var keys []string
		for _, s := range o.Steps {
			keys = append(keys, s.Key)
			if s.Status != "pending" || string(s.Draft) != "{}" {
				t.Fatalf("fresh step %+v", s)
			}
		}
		want := []string{"business_profile", "entities_tax", "branches", "modules", "products", "customers", "team", "preferences"}
		if !slices.Equal(keys, want) {
			t.Fatalf("steps %v", keys)
		}
	})

	t.Run("drafts survive a reload and never change the status", func(t *testing.T) {
		a.do(t, "PUT", "/onboarding/steps/business_profile/draft",
			map[string]any{"data": map[string]any{"name": "Onboard Traders", "city": "Pune"}}, tok).must(t, 200)
		o := get(t)
		status, _, draft := o.step(t, "business_profile")
		if o.Status != "in_progress" || o.StartedAt == nil || status != "pending" || !strings.Contains(draft, `"Pune"`) {
			t.Fatalf("after draft: %+v / %s", o, draft)
		}
		a.do(t, "PUT", "/onboarding/steps/business_profile/draft", map[string]any{"data": []int{1}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PUT", "/onboarding/steps/business_profile/draft",
			map[string]any{"data": map[string]any{"x": strings.Repeat("a", 33<<10)}}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PUT", "/onboarding/steps/nope/draft", map[string]any{"data": map[string]any{}}, tok).code(t, 404, "RESOURCE_NOT_FOUND")
	})

	t.Run("a step completes only when its records exist", func(t *testing.T) {
		a.do(t, "POST", "/onboarding/steps/business_profile/complete", nil, tok).code(t, 409, "STEP_INCOMPLETE")

		x := tenant(t)
		if x.Settings.DateFormat != "DD/MM/YYYY" || x.Settings.FYStartMonth != 4 || len(x.Settings.EnabledModules) != 0 {
			t.Fatalf("tenant defaults %+v", x)
		}
		r := a.do(t, "PATCH", "/tenant", map[string]any{"timezone": "Mars/Base", "date_format": "DD-MM", "fy_start_month": 13,
			"enabled_modules": []string{"pos"}, "name": "X", "version": x.Version}, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, f := range []string{"timezone", "date_format", "fy_start_month", "enabled_modules", "name"} {
			if _, ok := fields[f]; !ok {
				t.Fatalf("missing field error %s: %v", f, fields)
			}
		}
		a.do(t, "PATCH", "/tenant", map[string]any{"state": "Maharashtra", "version": x.Version + 7}, tok).code(t, 409, "VERSION_CONFLICT")
		var y tenantDTO
		a.do(t, "PATCH", "/tenant", map[string]any{"state": " Maharashtra ", "city": "Pune", "date_format": "YYYY-MM-DD",
			"version": x.Version}, tok).must(t, 200).into(t, &y)
		if y.State == nil || *y.State != "Maharashtra" || y.Settings.DateFormat != "YYYY-MM-DD" || y.Version != x.Version+1 {
			t.Fatalf("patched %+v", y)
		}

		var o onboardingDTO
		a.do(t, "POST", "/onboarding/steps/business_profile/complete", nil, tok).must(t, 200).into(t, &o)
		status, _, draft := o.step(t, "business_profile")
		if status != "completed" || draft != "{}" || current(o) != "entities_tax" {
			t.Fatalf("completed profile: %s %s %s", status, draft, current(o))
		}
	})

	t.Run("required steps can't be skipped and launch waits for them", func(t *testing.T) {
		a.do(t, "POST", "/onboarding/steps/entities_tax/skip", nil, tok).code(t, 409, "STEP_REQUIRED")
		r := a.do(t, "POST", "/onboarding/complete", nil, tok)
		r.code(t, 409, "ONBOARDING_INCOMPLETE")
		missing, _ := r.Error.Details["steps"].([]any)
		if len(missing) != 3 || missing[0] != "entities_tax" {
			t.Fatalf("missing %v", missing)
		}
	})

	t.Run("finish the required steps, skip the rest, launch", func(t *testing.T) {
		a.do(t, "POST", "/onboarding/steps/entities_tax/complete", nil, tok).code(t, 409, "STEP_INCOMPLETE")
		var ent idv
		a.do(t, "POST", "/business-entities", map[string]any{"legal_name": "Onboard Traders LLP", "tax_regime": "unregistered"},
			tok).must(t, 201).into(t, &ent)
		a.do(t, "POST", "/onboarding/steps/entities_tax/complete", nil, tok).must(t, 200)

		a.do(t, "POST", "/onboarding/steps/branches/complete", nil, tok).code(t, 409, "STEP_INCOMPLETE")
		a.do(t, "POST", "/branches", map[string]any{"business_entity_id": ent.ID, "name": "Pune Main", "code": "PUNE"},
			tok).must(t, 201)
		a.do(t, "POST", "/onboarding/steps/branches/complete", nil, tok).must(t, 200)

		x := tenant(t)
		var y tenantDTO
		a.do(t, "PATCH", "/tenant", map[string]any{"enabled_modules": []string{"retail", "retail"}, "version": x.Version},
			tok).must(t, 200).into(t, &y)
		if !slices.Equal(y.Settings.EnabledModules, []string{"retail"}) {
			t.Fatalf("modules %v", y.Settings.EnabledModules)
		}
		var o onboardingDTO
		a.do(t, "POST", "/onboarding/steps/modules/complete", nil, tok).must(t, 200).into(t, &o)
		if current(o) != "products" {
			t.Fatalf("after required steps: %s", current(o))
		}
		for _, k := range []string{"products", "customers", "team", "preferences"} {
			a.do(t, "POST", "/onboarding/steps/"+k+"/skip", nil, tok).must(t, 200).into(t, &o)
		}
		if current(o) != "review" || o.TenantStatus != "onboarding" {
			t.Fatalf("before launch: %+v", o)
		}

		a.do(t, "POST", "/onboarding/complete", nil, tok).must(t, 200).into(t, &o)
		if o.Status != "completed" || o.TenantStatus != "active" || o.CompletedAt == nil || o.CurrentStep != nil {
			t.Fatalf("launched: %+v", o)
		}
		if tenant(t).Status != "active" {
			t.Fatal("tenant not active")
		}
		// Every member learns the status and workspaces from /me/permissions.
		var me struct {
			TenantStatus   string   `json:"tenant_status"`
			EnabledModules []string `json:"enabled_modules"`
		}
		a.do(t, "GET", "/me/permissions", nil, tok).must(t, 200).into(t, &me)
		if me.TenantStatus != "active" || !slices.Equal(me.EnabledModules, []string{"retail"}) {
			t.Fatalf("me/permissions after launch: %+v", me)
		}
		// Launching again changes nothing.
		a.do(t, "POST", "/onboarding/complete", nil, tok).must(t, 200).into(t, &o)
		if o.Status != "completed" {
			t.Fatalf("relaunch %+v", o)
		}
		// Optional steps can still be finished after launch; skipping a completed step keeps it completed.
		a.do(t, "POST", "/onboarding/steps/team/complete", nil, tok).must(t, 200)
		a.do(t, "POST", "/onboarding/steps/team/skip", nil, tok).must(t, 200).into(t, &o)
		if s, _, _ := o.step(t, "team"); s != "completed" {
			t.Fatalf("team after skip: %s", s)
		}
	})

	t.Run("a completed step whose records break needs action", func(t *testing.T) {
		x := tenant(t)
		a.do(t, "PATCH", "/tenant", map[string]any{"state": nil, "version": x.Version}, tok).must(t, 200)
		o := get(t)
		status, problem, _ := o.step(t, "business_profile")
		if o.Status != "action_required" || status != "action_required" || problem == nil || current(o) != "business_profile" {
			t.Fatalf("action required: %+v", o)
		}
		var c struct {
			Items []struct {
				Key  string `json:"key"`
				Done bool   `json:"done"`
			} `json:"items"`
		}
		a.do(t, "GET", "/onboarding/checklist", nil, tok).must(t, 200).into(t, &c)
		if len(c.Items) == 0 || c.Items[0].Key != "fix_business_profile" {
			t.Fatalf("checklist %+v", c)
		}
		x = tenant(t)
		a.do(t, "PATCH", "/tenant", map[string]any{"state": "Maharashtra", "version": x.Version}, tok).must(t, 200)
		if get(t).Status != "completed" {
			t.Fatal("fixed state still needs action")
		}
	})

	t.Run("checklist reflects real data and can be dismissed", func(t *testing.T) {
		var c struct {
			Dismissed bool `json:"dismissed"`
			Items     []struct {
				Key  string `json:"key"`
				Done bool   `json:"done"`
			} `json:"items"`
		}
		a.do(t, "GET", "/onboarding/checklist", nil, tok).must(t, 200).into(t, &c)
		done := map[string]bool{}
		for _, i := range c.Items {
			done[i.Key] = i.Done
		}
		if c.Dismissed || done["products"] || done["customers"] || done["team"] {
			t.Fatalf("checklist %+v", c)
		}
		a.do(t, "POST", "/customers", map[string]any{"name": "First Customer"}, tok).must(t, 201)
		a.do(t, "GET", "/onboarding/checklist", nil, tok).must(t, 200).into(t, &c)
		for _, i := range c.Items {
			if i.Key == "customers" && !i.Done {
				t.Fatal("customers not ticked")
			}
		}
		a.do(t, "POST", "/onboarding/checklist/dismiss", nil, tok).must(t, 204)
		a.do(t, "GET", "/onboarding/checklist", nil, tok).must(t, 200).into(t, &c)
		if !c.Dismissed {
			t.Fatal("not dismissed")
		}
	})

	t.Run("staff without settings access and other tenants can't see it", func(t *testing.T) {
		staffEmail := uniqueEmail("onb-staff")
		staff := a.signUp(t, staffEmail, "Staff Own")
		addMember(t, owner.Tenant.ID, staff.User.ID, "cashier")
		var sw session
		a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID},
			call{token: staff.AccessToken}).must(t, 200).into(t, &sw)
		a.do(t, "GET", "/onboarding", nil, call{token: sw.AccessToken}).code(t, 403, "FORBIDDEN")
		a.do(t, "PATCH", "/tenant", map[string]any{"name": "Taken", "version": 1}, call{token: sw.AccessToken}).code(t, 403, "FORBIDDEN")

		// The staff member's own business is untouched by the owner's progress.
		var o onboardingDTO
		a.do(t, "GET", "/onboarding", nil, call{token: staff.AccessToken}).must(t, 200).into(t, &o)
		if o.Status != "not_started" || o.TenantStatus != "onboarding" {
			t.Fatalf("other tenant %+v", o)
		}
	})
}
