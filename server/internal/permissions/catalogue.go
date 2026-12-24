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

	// Phase 4: team management.
	TeamMemberManage     = "team.member.manage"
	TeamInvitationManage = "team.invitation.manage"
	TeamRoleManage       = "team.role.manage"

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

	// Phase 5: inventory.
	StockView        = "inventory.stock.view"
	StockDocManage   = "inventory.document.manage"
	StockDocPost     = "inventory.document.post"
	StockReceive     = "inventory.transfer.receive"
	StockReorderEdit = "inventory.reorder.manage"

	// Phase 5: billing core, receivables and the point of sale.
	PosSell           = "pos.sale.create"
	InvoiceView       = "billing.invoice.view"
	PaymentView       = "billing.payment.view"
	PaymentRecord     = "billing.payment.record"
	PaymentModeManage = "billing.payment_mode.manage"
	CreditOverride    = "billing.credit.override"
	LedgerView        = "receivables.ledger.view"

	// Phase 5C: point of sale.
	PosSessionManage = "pos.session.manage"
	PosDiscount      = "pos.discount.apply"
	PosPriceOverride = "pos.price.override"
	CreditNoteCreate = "billing.credit_note.create"

	// Phase 6A: bulk orders and reservations.
	OrderView          = "orders.order.view"
	OrderManage        = "orders.order.manage"
	OrderCancel        = "orders.order.cancel"
	OrderDiscount      = "orders.discount.apply"
	OrderPriceOverride = "orders.price.override"
	OrderTypeManage    = "orders.type.manage"

	// Phase 6B: quotations.
	QuotationView    = "orders.quotation.view"
	QuotationManage  = "orders.quotation.manage"
	QuotationApprove = "orders.quotation.approve"

	// Phase 6C: order transfers.
	OrderTransfer = "orders.order.transfer"

	// Phase 6D: dispatch, handover, supply status and early invoicing.
	OrderDispatch        = "orders.dispatch.manage"
	OrderSupplyUncertain = "orders.supply_status.set_uncertain"
	InvoiceCreateEarly   = "billing.invoice.create_early"

	// Phase 6E: drivers, delivery runs, stops, proof and COD.
	DriverManage    = "orders.driver.manage"
	DeliveryManage  = "orders.delivery.manage"
	DeliveryExecute = "orders.delivery.execute"

	// Phase 7A: draft bulk invoices and invoice cancellation workflow (R2, R3).
	InvoiceManage = "billing.invoice.manage"
	InvoiceCancel = "billing.invoice.cancel"
	InvoiceReview = "billing.invoice.review"

	// Phase 7B: payment allocation, cancellation, reconciliation and standalone refunds.
	PaymentCancel    = "billing.payment.cancel"
	PaymentReconcile = "billing.payment.reconcile"
	RefundCreate     = "billing.refund.create"

	// Phase 8A: financial years, accounting periods and FY closing.
	FinanceView         = "finance.period.view"
	FinancePeriodLock   = "finance.period.lock"
	FinancePeriodReopen = "finance.period.reopen"
	FinanceFYClose      = "finance.fy.close"

	// Phase 8B: financial and operational reporting.
	ReportViewSales       = "reports.sales.view"
	ReportViewGST         = "reports.gst.view"
	ReportViewReceivables = "reports.receivables.view"
	ReportViewInventory   = "reports.inventory.view"
	ReportExport          = "reports.report.export"

	// Phase 9C: print templates and PDF rendering.
	PrintingView   = "printing.template.view"
	PrintingManage = "printing.template.manage"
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
	{Key: TeamMemberManage, Module: "team", Description: "Change members' roles and branches, suspend and remove members", Sensitive: true},
	{Key: TeamInvitationManage, Module: "team", Description: "Invite people and manage pending invitations", Sensitive: true},
	{Key: TeamRoleManage, Module: "team", Description: "Create, edit and delete roles", Sensitive: true},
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

	{Key: StockView, Module: "inventory", Description: "View stock levels, movements and stock documents", BranchScoped: true},
	{Key: StockDocManage, Module: "inventory", Description: "Prepare stock documents (opening stock, adjustments, damage, production, transfers) and request stock", BranchScoped: true},
	{Key: StockDocPost, Module: "inventory", Description: "Post stock documents, send transfers and answer stock requests", BranchScoped: true, Sensitive: true},
	{Key: StockReceive, Module: "inventory", Description: "Receive stock transferred from another branch", BranchScoped: true},
	{Key: StockReorderEdit, Module: "inventory", Description: "Set reorder levels for low-stock alerts", BranchScoped: true},

	{Key: PosSell, Module: "pos", Description: "Sell at the point of sale: issue invoices and take payment", BranchScoped: true},
	{Key: InvoiceView, Module: "billing", Description: "View invoices", BranchScoped: true},
	{Key: PaymentView, Module: "billing", Description: "View payments and receipts", BranchScoped: true},
	{Key: PaymentRecord, Module: "billing", Description: "Record payments received from customers and allocate them to invoices", BranchScoped: true, Sensitive: true},
	{Key: PaymentModeManage, Module: "billing", Description: "Add, rename and switch off payment modes", Sensitive: true},
	{Key: CreditOverride, Module: "billing", Description: "Sell on account beyond a customer's or group's credit limit", BranchScoped: true, Sensitive: true},
	{Key: LedgerView, Module: "receivables", Description: "View customer balances, credit and account statements"},

	{Key: PosSessionManage, Module: "pos", Description: "See and close other cashiers' sessions", BranchScoped: true, Sensitive: true},
	{Key: PosDiscount, Module: "pos", Description: "Give line discounts at the point of sale", BranchScoped: true},
	{Key: PosPriceOverride, Module: "pos", Description: "Change an item's selling price at the point of sale", BranchScoped: true, Sensitive: true},
	{Key: CreditNoteCreate, Module: "billing", Description: "Take returns: issue credit notes and refunds", BranchScoped: true, Sensitive: true},

	{Key: OrderView, Module: "orders", Description: "View bulk orders and their stock reservations", BranchScoped: true},
	{Key: OrderManage, Module: "orders", Description: "Create and edit bulk orders, confirm them and move them through preparation", BranchScoped: true},
	{Key: OrderCancel, Module: "orders", Description: "Cancel confirmed orders, releasing their reservations", BranchScoped: true, Sensitive: true},
	{Key: OrderDiscount, Module: "orders", Description: "Give line discounts on orders", BranchScoped: true},
	{Key: OrderPriceOverride, Module: "orders", Description: "Change an item's price on an order", BranchScoped: true, Sensitive: true},
	{Key: OrderTypeManage, Module: "orders", Description: "Add, rename and switch off order types", Sensitive: true},

	{Key: QuotationView, Module: "orders", Description: "View quotations", BranchScoped: true},
	{Key: QuotationManage, Module: "orders", Description: "Create, edit, send and convert quotations", BranchScoped: true},
	{Key: QuotationApprove, Module: "orders", Description: "Approve or reject quotations", BranchScoped: true},
	{Key: OrderTransfer, Module: "orders", Description: "Request, accept, reject and cancel branch transfers of bulk orders", BranchScoped: true, Sensitive: true},
	{Key: OrderDispatch, Module: "orders", Description: "Dispatch and deliver bulk orders and mark handover", BranchScoped: true},
	{Key: OrderSupplyUncertain, Module: "orders", Description: "Mark an order's supply status as uncertain", BranchScoped: true, Sensitive: true},
	{Key: InvoiceCreateEarly, Module: "billing", Description: "Issue a bulk invoice earlier than the order type's legal issuance point", BranchScoped: true, Sensitive: true},

	{Key: DriverManage, Module: "orders", Description: "Create and edit delivery drivers", BranchScoped: true},
	{Key: DeliveryManage, Module: "orders", Description: "Create delivery runs, assign stops and view daily sheets", BranchScoped: true},
	{Key: DeliveryExecute, Module: "orders", Description: "View own assigned deliveries, mark out/delivered/failed, upload proof and collect COD", BranchScoped: true},
	{Key: InvoiceManage, Module: "billing", Description: "Create, edit, finalise and discard draft bulk invoices", BranchScoped: true},
	{Key: InvoiceCancel, Module: "billing", Description: "Request or approve cancellation of finalised invoices", BranchScoped: true, Sensitive: true},
	{Key: InvoiceReview, Module: "billing", Description: "Verify supply facts during invoice cancellation review", BranchScoped: true, Sensitive: true},
	{Key: PaymentCancel, Module: "billing", Description: "Cancel customer payment receipts and reverse their allocations", BranchScoped: true, Sensitive: true},
	{Key: PaymentReconcile, Module: "billing", Description: "Mark recorded payments as bank/settlement reconciled", BranchScoped: true, Sensitive: true},
	{Key: RefundCreate, Module: "billing", Description: "Issue standalone customer refunds from unallocated receipts or advances", BranchScoped: true, Sensitive: true},
	{Key: FinanceView, Module: "finance", Description: "View financial years, accounting periods and closing reports"},
	{Key: FinancePeriodLock, Module: "finance", Description: "Create financial years and lock accounting periods", Sensitive: true},
	{Key: FinancePeriodReopen, Module: "finance", Description: "Reopen locked accounting periods", Sensitive: true},
	{Key: FinanceFYClose, Module: "finance", Description: "Close financial years and compute carry-forward reports", Sensitive: true},
	{Key: ReportViewSales, Module: "reports", Description: "View sales, product, customer, branch, credit note, order fulfilment and delivery reports", BranchScoped: true},
	{Key: ReportViewGST, Module: "reports", Description: "View GST sales and HSN summary reports", BranchScoped: true},
	{Key: ReportViewReceivables, Module: "reports", Description: "View collections and customer outstanding reports"},
	{Key: ReportViewInventory, Module: "reports", Description: "View stock valuation, low-stock and stock movement reports", BranchScoped: true},
	{Key: ReportExport, Module: "reports", Description: "Export reports to CSV or Excel"},
	{Key: PrintingView, Module: "printing", Description: "View print templates and layout settings"},
	{Key: PrintingManage, Module: "printing", Description: "Create, edit, duplicate and set default print templates", Sensitive: true},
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
