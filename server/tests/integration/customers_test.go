//go:build integration

package integration

import (
	"testing"

	"github.com/google/uuid"
)

type customerDTO struct {
	Notes           string  `json:"notes"`
	ID              string  `json:"id"`
	Code            string  `json:"code"`
	Name            string  `json:"name"`
	Type            string  `json:"type"`
	Phone           *string `json:"phone"`
	Email           *string `json:"email"`
	GSTRegistration string  `json:"gst_registration"`
	GSTIN           *string `json:"gstin"`
	StateCode       *string `json:"state_code"`
	CreditLimit     *string `json:"credit_limit"`
	CreditDays      *int    `json:"credit_days"`
	OpeningBalance  string  `json:"opening_balance"`
	ApprovalStatus  string  `json:"approval_status"`
	ApprovalNote    string  `json:"approval_note"`
	IsGroupBilling  bool    `json:"is_group_billing_account"`
	Group           *struct {
		ID string `json:"id"`
	} `json:"group"`
	Version  int `json:"version"`
	Contacts []struct {
		ID        string `json:"id"`
		Name      string `json:"name"`
		IsPrimary bool   `json:"is_primary"`
	} `json:"contacts"`
	Addresses []struct {
		ID                string `json:"id"`
		Line1             string `json:"line1"`
		IsDefaultBilling  bool   `json:"is_default_billing"`
		IsDefaultShipping bool   `json:"is_default_shipping"`
	} `json:"addresses"`
}

// staffToken adds a new user to owner's tenant with roleKey and returns an
// access token scoped to that tenant.
func staffToken(t *testing.T, a *app, owner session, roleKey string) string {
	t.Helper()
	staff := a.signUp(t, uniqueEmail(roleKey), roleKey+" home")
	addMember(t, owner.Tenant.ID, staff.User.ID, roleKey)
	var sw session
	a.do(t, "POST", "/auth/switch-tenant", map[string]any{"tenant_id": owner.Tenant.ID}, call{token: staff.AccessToken}).
		must(t, 200).into(t, &sw)
	return sw.AccessToken
}

func TestCustomers(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("cust"), "Customer Co")
	tok := call{token: o.AccessToken}
	gstin := validGSTIN(t, "27AABCU9603R1Z")

	var acme customerDTO
	a.do(t, "POST", "/customers", map[string]any{
		"name": "Acme Traders", "type": "business", "gst_registration": "registered", "gstin": gstin,
		"phone": "+91 98200-12345", "email": "accounts@acme.example", "credit_limit": "50000", "credit_days": 30,
		"opening_balance": "-1200.5",
		"contacts":        []map[string]any{{"name": "Ravi"}, {"name": "Meena", "phone": "9820011111"}},
		"addresses":       []map[string]any{{"line1": "12 MG Road", "city": "Pune", "state_code": "27"}},
	}, tok).must(t, 201).into(t, &acme)

	t.Run("create: approver auto-approves, code, GST state, defaults", func(t *testing.T) {
		if acme.Code != "C00001" || acme.ApprovalStatus != "approved" || acme.StateCode == nil || *acme.StateCode != "27" ||
			*acme.Phone != "+919820012345" || *acme.CreditLimit != "50000.00" || acme.OpeningBalance != "-1200.50" {
			t.Fatalf("customer: %+v", acme)
		}
		if len(acme.Contacts) != 2 || !acme.Contacts[0].IsPrimary || acme.Contacts[0].Name != "Ravi" {
			t.Fatalf("contacts: %+v", acme.Contacts)
		}
		if len(acme.Addresses) != 1 || !acme.Addresses[0].IsDefaultBilling || !acme.Addresses[0].IsDefaultShipping {
			t.Fatalf("addresses: %+v", acme.Addresses)
		}
	})

	t.Run("create: validation", func(t *testing.T) {
		r := a.do(t, "POST", "/customers", map[string]any{"name": "Bad", "gst_registration": "registered",
			"gstin": gstin, "state_code": "24", "email": "nope", "phone": "12"}, tok)
		r.code(t, 422, "VALIDATION_FAILED")
		fields, _ := r.Error.Details["fields"].(map[string]any)
		for _, k := range []string{"state_code", "email", "phone"} {
			if fields[k] == nil {
				t.Errorf("missing %s in %v", k, fields)
			}
		}
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "gstin": gstin}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "gst_registration": "sez"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "gst_registration": "registered",
			"gstin": "27AABCU9603R1ZZ"}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "credit_limit": 100}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "POST", "/customers", map[string]any{"name": "X", "contacts": []map[string]any{
			{"name": "A", "is_primary": true}, {"name": "B", "is_primary": true}}}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("codes: manual codes are upper-cased, unique, and skipped by the generator", func(t *testing.T) {
		var c customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Manual", "code": "c00002"}, tok).must(t, 201).into(t, &c)
		if c.Code != "C00002" {
			t.Fatalf("code %q", c.Code)
		}
		a.do(t, "POST", "/customers", map[string]any{"name": "Dup", "code": "C00002"}, tok).code(t, 409, "DUPLICATE_CODE")
		a.do(t, "POST", "/customers", map[string]any{"name": "Auto"}, tok).must(t, 201).into(t, &c)
		if c.Code != "C00003" {
			t.Fatalf("generated code %q, want C00003", c.Code)
		}
	})

	t.Run("patch: absent keeps, null clears, required fields stay required", func(t *testing.T) {
		var c customerDTO
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"phone": nil, "notes": "VIP", "version": acme.Version}, tok).
			must(t, 200).into(t, &c)
		if c.Phone != nil || c.Email == nil || c.Name != "Acme Traders" || c.GSTIN == nil || c.Version != acme.Version+1 {
			t.Fatalf("patched: %+v", c)
		}
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"name": "Again", "version": acme.Version}, tok).
			code(t, 409, "VERSION_CONFLICT")
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"name": nil, "version": c.Version}, tok).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"code": "NEW", "version": c.Version}, tok).code(t, 422, "VALIDATION_FAILED")
		// Switching to unregistered requires dropping the GSTIN.
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"gst_registration": "unregistered", "version": c.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")
		a.do(t, "PATCH", "/customers/"+acme.ID, map[string]any{"gst_registration": "unregistered", "gstin": nil, "version": c.Version}, tok).
			must(t, 200).into(t, &acme)
		if acme.GSTIN != nil || acme.StateCode == nil || *acme.StateCode != "27" {
			t.Fatalf("unregistered: %+v", acme)
		}
	})

	t.Run("contacts and addresses", func(t *testing.T) {
		var c customerDTO
		a.do(t, "POST", "/customers/"+acme.ID+"/contacts", map[string]any{"name": "Owner", "is_primary": true}, tok).
			must(t, 201).into(t, &c)
		if len(c.Contacts) != 3 || c.Contacts[0].Name != "Owner" || !c.Contacts[0].IsPrimary || c.Contacts[1].IsPrimary {
			t.Fatalf("primary not moved: %+v", c.Contacts)
		}
		a.do(t, "DELETE", "/customers/"+acme.ID+"/contacts/"+c.Contacts[0].ID, nil, tok).must(t, 200).into(t, &c)
		if len(c.Contacts) != 2 || !c.Contacts[0].IsPrimary || c.Contacts[0].Name != "Ravi" {
			t.Fatalf("primary not promoted: %+v", c.Contacts)
		}
		a.do(t, "PUT", "/customers/"+acme.ID+"/contacts/"+uuid.NewString(), map[string]any{"name": "X"}, tok).
			code(t, 404, "RESOURCE_NOT_FOUND")

		a.do(t, "POST", "/customers/"+acme.ID+"/addresses", map[string]any{"line1": "Warehouse 4", "is_default_shipping": true}, tok).
			must(t, 201).into(t, &c)
		var office, warehouse = c.Addresses[0], c.Addresses[1]
		if office.Line1 != "12 MG Road" || !office.IsDefaultBilling || office.IsDefaultShipping || !warehouse.IsDefaultShipping {
			t.Fatalf("addresses: %+v", c.Addresses)
		}
		a.do(t, "DELETE", "/customers/"+acme.ID+"/addresses/"+warehouse.ID, nil, tok).must(t, 200).into(t, &c)
		if len(c.Addresses) != 1 || !c.Addresses[0].IsDefaultShipping {
			t.Fatalf("shipping default not promoted: %+v", c.Addresses)
		}
		a.do(t, "POST", "/customers/"+acme.ID+"/addresses", map[string]any{"line1": "", "state_code": "99"}, tok).
			code(t, 422, "VALIDATION_FAILED")
		acme.Version = c.Version
	})

	t.Run("groups and billing accounts", func(t *testing.T) {
		var g struct {
			ID             string  `json:"id"`
			Version        int     `json:"version"`
			CreditLimit    *string `json:"credit_limit"`
			MemberCount    int     `json:"member_count"`
			ParentCustomer *struct {
				ID string `json:"id"`
			} `json:"parent_customer"`
		}
		a.do(t, "POST", "/customer-groups", map[string]any{"name": "Sharma Chain", "credit_limit": "200000", "credit_days": 45}, tok).
			must(t, 201).into(t, &g)
		a.do(t, "POST", "/customer-groups", map[string]any{"name": "sharma chain"}, tok).code(t, 409, "DUPLICATE_NAME")
		// The billing account must be a member.
		a.do(t, "PATCH", "/customer-groups/"+g.ID, map[string]any{"parent_customer_id": acme.ID, "version": g.Version}, tok).
			code(t, 422, "VALIDATION_FAILED")

		var outlet customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "Sharma Outlet 1", "group_id": g.ID}, tok).must(t, 201).into(t, &outlet)
		a.do(t, "PATCH", "/customer-groups/"+g.ID, map[string]any{"parent_customer_id": outlet.ID, "version": g.Version}, tok).
			must(t, 200).into(t, &g)
		if g.ParentCustomer == nil || g.ParentCustomer.ID != outlet.ID || g.MemberCount != 1 || *g.CreditLimit != "200000.00" {
			t.Fatalf("group: %+v", g)
		}
		a.do(t, "GET", "/customers/"+outlet.ID, nil, tok).must(t, 200).into(t, &outlet)
		if !outlet.IsGroupBilling {
			t.Fatal("billing flag missing")
		}
		a.do(t, "POST", "/customers/"+outlet.ID+"/archive", nil, tok).code(t, 409, "IS_GROUP_BILLING_ACCOUNT")
		a.do(t, "PATCH", "/customers/"+outlet.ID, map[string]any{"group_id": nil, "version": outlet.Version}, tok).
			code(t, 409, "IS_GROUP_BILLING_ACCOUNT")
		a.do(t, "POST", "/customer-groups/"+g.ID+"/archive", nil, tok).code(t, 409, "IN_USE")

		// Clearing the billing account frees the outlet; then the group can empty out and be archived.
		a.do(t, "PATCH", "/customer-groups/"+g.ID, map[string]any{"parent_customer_id": nil, "version": g.Version}, tok).must(t, 200)
		a.do(t, "PATCH", "/customers/"+outlet.ID, map[string]any{"group_id": nil, "version": outlet.Version}, tok).must(t, 200)
		a.do(t, "POST", "/customer-groups/"+g.ID+"/archive", nil, tok).must(t, 204)
		a.do(t, "POST", "/customers", map[string]any{"name": "Late", "group_id": g.ID}, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("list: search, filter, sort", func(t *testing.T) {
		var items []customerDTO
		r := a.do(t, "GET", "/customers?q=acme&sort=code", nil, tok).must(t, 200)
		r.into(t, &items)
		if len(items) != 1 || items[0].ID != acme.ID || r.Meta.Total != 1 {
			t.Fatalf("q=acme: %+v", items)
		}
		a.do(t, "GET", "/customers?q=98200%2011111", nil, tok).must(t, 200).into(t, &items) // contact phone isn't searched
		if len(items) != 0 {
			t.Fatalf("contact phone matched: %+v", items)
		}
		a.do(t, "GET", "/customers?sort=-code&page_size=2", nil, tok).must(t, 200).into(t, &items)
		if len(items) != 2 || items[0].Code < items[1].Code {
			t.Fatalf("sort: %+v", items)
		}
		a.do(t, "GET", "/customers?approval_status=maybe", nil, tok).code(t, 422, "VALIDATION_FAILED")
	})

	t.Run("tenant isolation", func(t *testing.T) {
		other := a.signUp(t, uniqueEmail("cust-b"), "Other Co")
		ot := call{token: other.AccessToken}
		a.do(t, "GET", "/customers/"+acme.ID, nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
		a.do(t, "POST", "/customers/"+acme.ID+"/contacts", map[string]any{"name": "X"}, ot).code(t, 404, "RESOURCE_NOT_FOUND")
		var gA struct {
			ID string `json:"id"`
		}
		a.do(t, "POST", "/customer-groups", map[string]any{"name": "A only"}, tok).must(t, 201).into(t, &gA)
		a.do(t, "POST", "/customers", map[string]any{"name": "Sneaky", "group_id": gA.ID}, ot).code(t, 422, "VALIDATION_FAILED")
		a.do(t, "GET", "/customer-groups/"+gA.ID, nil, ot).code(t, 404, "RESOURCE_NOT_FOUND")
		var c customerDTO
		a.do(t, "POST", "/customers", map[string]any{"name": "First"}, ot).must(t, 201).into(t, &c)
		if c.Code != "C00001" {
			t.Fatalf("codes must be per tenant, got %q", c.Code)
		}
		var items []customerDTO
		a.do(t, "GET", "/customers", nil, ot).must(t, 200).into(t, &items)
		if len(items) != 1 {
			t.Fatalf("tenant B sees %d customers", len(items))
		}
	})
}

func TestCustomerApproval(t *testing.T) {
	a := newApp(t, relaxedPolicy())
	o := a.signUp(t, uniqueEmail("appr"), "Approval Co")
	owner := call{token: o.AccessToken}
	sales := call{token: staffToken(t, a, o, "salesperson")}
	cashier := call{token: staffToken(t, a, o, "cashier")}

	var c customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "New Shop", "credit_limit": "10000", "credit_days": 15}, sales).
		must(t, 201).into(t, &c)
	if c.ApprovalStatus != "pending" || *c.CreditLimit != "10000.00" {
		t.Fatalf("salesperson create: %+v", c)
	}
	// While pending, the proposer may still adjust the proposed terms.
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"credit_limit": "8000", "version": c.Version}, sales).must(t, 200).into(t, &c)

	a.do(t, "POST", "/customers/"+c.ID+"/approve", map[string]any{"version": c.Version}, sales).code(t, 403, "FORBIDDEN")
	a.do(t, "POST", "/customers/"+c.ID+"/reject", map[string]any{"version": c.Version}, owner).code(t, 422, "VALIDATION_FAILED")
	a.do(t, "POST", "/customers/"+c.ID+"/reject", map[string]any{"version": c.Version, "note": "Need GST details"}, owner).
		must(t, 200).into(t, &c)
	if c.ApprovalStatus != "rejected" || c.ApprovalNote != "Need GST details" {
		t.Fatalf("rejected: %+v", c)
	}
	a.do(t, "POST", "/customers/"+c.ID+"/reject", map[string]any{"version": c.Version, "note": "again"}, owner).
		code(t, 409, "INVALID_STATE")

	// Editing a rejected customer resubmits it.
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"type": "business", "version": c.Version}, sales).must(t, 200).into(t, &c)
	if c.ApprovalStatus != "pending" {
		t.Fatalf("resubmit: %+v", c)
	}
	a.do(t, "POST", "/customers/"+c.ID+"/approve", map[string]any{"version": c.Version}, owner).must(t, 200).into(t, &c)
	if c.ApprovalStatus != "approved" {
		t.Fatalf("approve: %+v", c)
	}
	a.do(t, "POST", "/customers/"+c.ID+"/approve", map[string]any{"version": c.Version}, owner).code(t, 409, "INVALID_STATE")

	// Once approved, only approvers change credit terms; other edits are fine.
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"credit_limit": "90000", "version": c.Version}, sales).code(t, 403, "FORBIDDEN")
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"opening_balance": "100", "version": c.Version}, sales).code(t, 403, "FORBIDDEN")
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"credit_limit": "8000", "phone": "9876543210", "version": c.Version}, sales).
		must(t, 200).into(t, &c) // unchanged credit limit is not a change
	a.do(t, "PATCH", "/customers/"+c.ID, map[string]any{"credit_limit": "90000", "version": c.Version}, owner).must(t, 200).into(t, &c)

	// Cashiers create walk-in customers (pending) but can't edit.
	var w customerDTO
	a.do(t, "POST", "/customers", map[string]any{"name": "Walk-in Ravi", "phone": "9000000001"}, cashier).must(t, 201).into(t, &w)
	if w.ApprovalStatus != "pending" {
		t.Fatalf("cashier create: %+v", w)
	}
	a.do(t, "PATCH", "/customers/"+w.ID, map[string]any{"name": "Ravi", "version": w.Version}, cashier).code(t, 403, "FORBIDDEN")
	a.do(t, "POST", "/customer-groups", map[string]any{"name": "G"}, sales).code(t, 403, "FORBIDDEN")

	// Pending filter for the approval queue.
	var queue []customerDTO
	r := a.do(t, "GET", "/customers?approval_status=pending", nil, owner).must(t, 200)
	r.into(t, &queue)
	if len(queue) != 1 || queue[0].ID != w.ID {
		t.Fatalf("queue: %+v", queue)
	}

	// Archived customers can't be reviewed or edited.
	a.do(t, "POST", "/customers/"+w.ID+"/archive", nil, owner).must(t, 204)
	a.do(t, "POST", "/customers/"+w.ID+"/approve", map[string]any{"version": w.Version + 1}, owner).code(t, 409, "ARCHIVED")
	a.do(t, "POST", "/customers/"+w.ID+"/contacts", map[string]any{"name": "X"}, owner).code(t, 409, "ARCHIVED")
}
