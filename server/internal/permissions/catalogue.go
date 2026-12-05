// Package permissions defines the permission catalogue, the system role
// templates cloned into each tenant, and permission evaluation.
//
// Keys follow <module>.<resource>.<action>. Add keys in the phase that
// introduces the feature they protect; never add keys for features that don't
// exist yet.
package permissions

import "sort"

type Permission struct {
	Key          string
	Module       string
	Description  string
	BranchScoped bool // applies only within the membership's allowed branches
	Sensitive    bool // granting it is audited and highlighted in the UI
}

// Keys used by route guards. Constants avoid typos in handlers.
const (
	TenantSettingsView   = "tenant.settings.view"
	TenantSettingsManage = "tenant.settings.manage"
	OrgEntityView        = "org.entity.view"
	OrgEntityManage      = "org.entity.manage"
	OrgBranchView        = "org.branch.view"
	OrgBranchManage      = "org.branch.manage"
	TeamRoleView         = "team.role.view"
	TeamMemberView       = "team.member.view"
	AuditLogView         = "audit.log.view"

	// Phase 3: catalogue.
	ProductView         = "products.product.view"
	ProductManage       = "products.product.manage"
	ProductCostView     = "products.cost.view"
	ProductMasterManage = "products.master.manage"
	TaxClassManage      = "tax.class.manage"

	// Phase 3: customers.
	CustomerView        = "customers.customer.view"
	CustomerCreate      = "customers.customer.create"
	CustomerEdit        = "customers.customer.edit"
	CustomerApprove     = "customers.customer.approve"
	CustomerGroupManage = "customers.group.manage"

	// Phase 3: pricing.
	PricingView   = "pricing.price.view"
	PricingManage = "pricing.price.manage"
)

var catalogue = []Permission{
	{Key: TenantSettingsView, Module: "tenant", Description: "View business profile and settings"},
	{Key: TenantSettingsManage, Module: "tenant", Description: "Change business profile and settings", Sensitive: true},
	{Key: OrgEntityView, Module: "org", Description: "View business entities and tax registrations"},
	{Key: OrgEntityManage, Module: "org", Description: "Create and edit business entities and tax registrations", Sensitive: true},
	{Key: OrgBranchView, Module: "org", Description: "View branches", BranchScoped: true},
	{Key: OrgBranchManage, Module: "org", Description: "Create and edit branches", Sensitive: true},
	{Key: TeamRoleView, Module: "team", Description: "View roles and their permissions"},
	{Key: TeamMemberView, Module: "team", Description: "View team members"},
	{Key: AuditLogView, Module: "audit", Description: "View the audit log", Sensitive: true},

	{Key: ProductView, Module: "products", Description: "View products, variants, categories, brands, units and tax classes"},
	{Key: ProductManage, Module: "products", Description: "Create, edit and archive products and variants"},
	{Key: ProductCostView, Module: "products", Description: "See and edit cost prices", Sensitive: true},
	{Key: ProductMasterManage, Module: "products", Description: "Manage categories, brands and units"},
	{Key: TaxClassManage, Module: "tax", Description: "Manage tax classes, HSN/SAC codes and tax rates", Sensitive: true},

	{Key: CustomerView, Module: "customers", Description: "View customers, groups, contacts and addresses"},
	{Key: CustomerCreate, Module: "customers", Description: "Create customers (pending approval unless also an approver)"},
	{Key: CustomerEdit, Module: "customers", Description: "Edit and archive customers, their contacts and addresses"},
	{Key: CustomerApprove, Module: "customers", Description: "Approve or reject customers and set credit terms and opening balances", Sensitive: true},
	{Key: CustomerGroupManage, Module: "customers", Description: "Manage customer groups, their billing account and group credit terms", Sensitive: true},

	{Key: PricingView, Module: "pricing", Description: "View price groups, price lists and customer prices, and resolve prices"},
	{Key: PricingManage, Module: "pricing", Description: "Manage price groups, price lists and customer-specific prices", Sensitive: true},
}

var byKey = func() map[string]Permission {
	m := make(map[string]Permission, len(catalogue))
	for _, p := range catalogue {
		if _, dup := m[p.Key]; dup {
			panic("duplicate permission key " + p.Key)
		}
		m[p.Key] = p
	}
	return m
}()

// All returns the catalogue sorted by key.
func All() []Permission {
	out := append([]Permission(nil), catalogue...)
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// Lookup returns the permission for key.
func Lookup(key string) (Permission, bool) {
	p, ok := byKey[key]
	return p, ok
}
