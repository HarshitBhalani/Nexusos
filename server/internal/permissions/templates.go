package permissions

// RoleTemplate is a system role cloned into every new tenant (doc 07).
type RoleTemplate struct {
	Key         string
	Name        string
	Description string
	IsOwner     bool     // implicitly holds every permission; cannot be edited
	Permissions []string // ignored when IsOwner
}

// Templates are listed in display order. Later phases extend Permissions as
// features are added; the catalogue sync grants newly introduced keys to the
// existing system roles whose template includes them.
var Templates = []RoleTemplate{
	{Key: "owner", Name: "Owner", IsOwner: true,
		Description: "Full access to everything, including ownership transfer."},
	{Key: "admin", Name: "Admin",
		Description: "Full access except ownership transfer.",
		Permissions: []string{TenantSettingsView, TenantSettingsManage, OrgEntityView, OrgEntityManage,
			OrgBranchView, OrgBranchManage, TeamRoleView, TeamMemberView, AuditLogView,
			TeamMemberManage, TeamInvitationManage, TeamRoleManage,
			ProductView, ProductManage, ProductCostView, ProductMasterManage, TaxClassManage,
			CustomerView, CustomerCreate, CustomerEdit, CustomerApprove, CustomerGroupManage,
			PricingView, PricingManage,
			StockView, StockDocManage, StockDocPost, StockReceive, StockReorderEdit,
			PosSell, InvoiceView, InvoiceManage, InvoiceCancel, InvoiceReview, PaymentView, PaymentRecord, PaymentCancel, PaymentReconcile, PaymentModeManage, CreditOverride, RefundCreate, LedgerView,
			PosSessionManage, PosDiscount, PosPriceOverride, CreditNoteCreate,
			OrderView, OrderManage, OrderCancel, OrderDiscount, OrderPriceOverride, OrderTypeManage,
			QuotationView, QuotationManage, QuotationApprove, OrderTransfer, OrderDispatch, OrderSupplyUncertain, InvoiceCreateEarly,
			DriverManage, DeliveryManage, DeliveryExecute,
			FinanceView, FinancePeriodLock, FinancePeriodReopen, FinanceFYClose,
			ReportViewSales, ReportViewGST, ReportViewReceivables, ReportViewInventory, ReportExport,
			PrintingView, PrintingManage}},
	{Key: "manager", Name: "Manager",
		Description: "Runs operations in assigned branches, approves, sees reports.",
		Permissions: []string{TenantSettingsView, OrgEntityView, OrgBranchView, TeamRoleView, TeamMemberView,
			ProductView, ProductManage, ProductMasterManage,
			CustomerView, CustomerCreate, CustomerEdit, CustomerApprove, CustomerGroupManage,
			PricingView, PricingManage,
			StockView, StockDocManage, StockDocPost, StockReceive, StockReorderEdit,
			PosSell, InvoiceView, InvoiceManage, InvoiceCancel, InvoiceReview, PaymentView, PaymentRecord, PaymentCancel, PaymentReconcile, PaymentModeManage, CreditOverride, RefundCreate, LedgerView,
			PosSessionManage, PosDiscount, PosPriceOverride, CreditNoteCreate,
			OrderView, OrderManage, OrderCancel, OrderDiscount, OrderPriceOverride, OrderTypeManage,
			QuotationView, QuotationManage, QuotationApprove, OrderTransfer, OrderDispatch, OrderSupplyUncertain, InvoiceCreateEarly,
			DriverManage, DeliveryManage, DeliveryExecute,
			FinanceView, FinancePeriodLock,
			ReportViewSales, ReportViewGST, ReportViewReceivables, ReportViewInventory, ReportExport,
			PrintingView, PrintingManage}},
	{Key: "accountant", Name: "Accountant",
		Description: "Invoices, payments, balances, reports and period closing.",
		Permissions: []string{TenantSettingsView, OrgEntityView, OrgBranchView,
			ProductView, ProductCostView, TaxClassManage,
			CustomerView, CustomerEdit, CustomerApprove, CustomerGroupManage, PricingView, StockView,
			InvoiceView, InvoiceManage, InvoiceCancel, InvoiceReview, PaymentView, PaymentRecord, PaymentCancel, PaymentReconcile, PaymentModeManage, RefundCreate, LedgerView, PosSessionManage, CreditNoteCreate,
			OrderView, QuotationView, InvoiceCreateEarly,
			FinanceView, FinancePeriodLock, FinancePeriodReopen, FinanceFYClose,
			ReportViewSales, ReportViewGST, ReportViewReceivables, ReportViewInventory, ReportExport,
			PrintingView}},
	{Key: "cashier", Name: "Cashier",
		Description: "Point of sale, counter board and own sales history.",
		Permissions: []string{OrgBranchView, ProductView, CustomerView, CustomerCreate, PricingView, StockView,
			PosSell, InvoiceView, PaymentView, PosDiscount, PrintingView}},
	{Key: "salesperson", Name: "Salesperson",
		Description: "Customers, quotations and orders.",
		Permissions: []string{OrgBranchView, ProductView, CustomerView, CustomerCreate, CustomerEdit, PricingView, StockView,
			InvoiceView, LedgerView, OrderView, OrderManage, OrderDiscount,
			QuotationView, QuotationManage, ReportViewSales, PrintingView}},
	{Key: "delivery", Name: "Delivery Staff",
		Description: "Own deliveries, delivery proof and cash collection.",
		Permissions: []string{OrgBranchView, DeliveryExecute}},
	{Key: "inventory_manager", Name: "Inventory Manager",
		Description: "Products, stock documents, production and stock reports.",
		Permissions: []string{OrgBranchView, ProductView, ProductManage, ProductMasterManage,
			StockView, StockDocManage, StockDocPost, StockReceive, StockReorderEdit, OrderView,
			ReportViewInventory, ReportExport, PrintingView}},
}
