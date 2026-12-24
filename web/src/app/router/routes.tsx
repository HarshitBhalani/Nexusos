import type { ComponentType } from 'react';
import { Navigate, type RouteObject } from 'react-router';
import { RequirePermission } from '@/components/access/Can';
import { RouteErrorBoundary } from '@/components/feedback/RouteErrorBoundary';
import { SETTINGS_PAGES, type SettingsPageKey } from '@/constants/navigation';
import { WORKSPACE_INFO, isWorkspace } from '@/constants/workspaces';
import { BrandsPage, UnitsPage } from '@/modules/catalog/pages/BrandsUnitsPages';
import { CategoriesPage } from '@/modules/catalog/pages/CategoriesPage';
import { ProductCreatePage } from '@/modules/catalog/pages/ProductCreatePage';
import { ProductDetailPage } from '@/modules/catalog/pages/ProductDetailPage';
import { ProductsPage } from '@/modules/catalog/pages/ProductsPage';
import { TaxClassesPage } from '@/modules/catalog/pages/TaxClassesPage';
import { CustomerDetailPage } from '@/modules/customers/pages/CustomerDetailPage';
import { CustomerCreatePage, CustomerEditPage } from '@/modules/customers/pages/CustomerFormPage';
import { CustomerGroupsPage } from '@/modules/customers/pages/CustomerGroupsPage';
import { CustomersPage } from '@/modules/customers/pages/CustomersPage';
import { ExportsPage } from '@/modules/dataio/pages/ExportsPage';
import { ImportDetailPage } from '@/modules/dataio/pages/ImportDetailPage';
import { ImportsPage } from '@/modules/dataio/pages/ImportsPage';
import { PriceCheckPage } from '@/modules/pricing/pages/PriceCheckPage';
import { PriceGroupDetailPage, PriceGroupsPage } from '@/modules/pricing/pages/PriceGroupsPage';
import { PriceListDetailPage, PriceListsPage } from '@/modules/pricing/pages/PriceListsPage';
import { AuthLayout } from '@/modules/auth/layouts/AuthLayout';
import { ForgotPasswordPage } from '@/modules/auth/pages/ForgotPasswordPage';
import { LoginPage } from '@/modules/auth/pages/LoginPage';
import { RegisterPage } from '@/modules/auth/pages/RegisterPage';
import { ResetPasswordPage } from '@/modules/auth/pages/ResetPasswordPage';
import { VerifyRegistrationPage } from '@/modules/auth/pages/VerifyRegistrationPage';
import { InvitationPage } from '@/modules/auth/pages/InvitationPage';
import {
  DocumentCreatePage,
  DocumentDetailPage,
  DocumentEditPage,
  DocumentsPage,
  MovementsPage,
  StockPage,
} from '@/modules/inventory';
import { OnboardingPage } from '@/modules/onboarding';
import {
  DeliveryRunDetailPage,
  DeliveryRunsPage,
  DispatchCreatePage,
  DispatchDetailPage,
  DispatchesPage,
  DriversPage,
  MyDeliveriesPage,
  OrderDetailPage,
  OrderFormPage,
  OrderTypesPage,
  OrdersPage,
  QuotationDetailPage,
  QuotationFormPage,
  QuotationsPage,
  TransfersPage,
} from '@/modules/orders';
import { CounterBoardPage, PosPage, SalesPage } from '@/modules/pos';
import {
  AgeingPage,
  CreditNoteDetailPage,
  CreditNotesPage,
  InvoiceCancellationsPage,
  InvoiceDetailPage,
  InvoicesPage,
  PaymentDetailPage,
  PaymentModesPage,
  PaymentsPage,
  RecordPaymentPage,
  RefundsPage,
  TillSessionsPage,
} from '@/modules/billing';
import { FinancialYearDetailPage, FinancialYearsPage } from '@/modules/finance';
import { NotificationsPage } from '@/modules/notifications';
import {
  AuditLogsPage,
  PlatformAuditLogsPage,
  PlatformHealthPage,
  PlatformLayout,
  PlatformOnboardingPage,
  PlatformSupportAccessPage,
  PlatformTenantDetailPage,
  PlatformTenantsPage,
  RequirePlatformAdmin,
  SupportAccessPage,
} from '@/modules/platform';
import { PrintTemplatesPage } from '@/modules/printing';
import { ReportViewerPage, ReportsPage } from '@/modules/reports';
import { TeamPage } from '@/modules/team';
import { ErrorCodePage, NotFoundPage } from '@/modules/errors/pages/ErrorCodePage';
import { BranchesPage } from '@/modules/settings/pages/BranchesPage';
import { BusinessEntitiesPage } from '@/modules/settings/pages/BusinessEntitiesPage';
import { ChangePasswordPage } from '@/modules/settings/pages/ChangePasswordPage';
import { RolesPage } from '@/modules/settings/pages/RolesPage';
import { SessionsPage } from '@/modules/settings/pages/SessionsPage';
import { SettingsLayout } from '@/modules/settings/SettingsLayout';
import { SystemStatusPage } from '@/modules/system/pages/SystemStatusPage';
import { WorkspaceOverviewPage } from '@/modules/workspace/pages/WorkspaceOverviewPage';
import { HomeRedirect } from '../guards/HomeRedirect';
import { RequireAuth } from '../guards/RequireAuth';
import { requireWorkspace } from '../guards/requireWorkspace';
import { TenantGate } from '../guards/TenantGate';
import { WorkspaceGate } from '../guards/WorkspaceGate';
import { RootLayout } from '../layouts/RootLayout';
import type { RouteHandle } from './routeHandle';

const workspaceHandle: RouteHandle = {
  workspace: true,
  breadcrumb: (params) =>
    isWorkspace(params.workspace) ? WORKSPACE_INFO[params.workspace].label : 'Workspace',
};

/** A workspace page gated by a permission (UI only; the server checks every request). */
function page(
  path: string,
  Page: ComponentType,
  breadcrumb: string,
  permission?: string,
  children?: RouteObject[],
): RouteObject {
  const gated = (
    <RequirePermission permission={permission}>
      <Page />
    </RequirePermission>
  );
  const handle = { breadcrumb, workspace: true, permission } satisfies RouteHandle;
  if (children === undefined) {
    return { path, element: gated, handle };
  }
  // A list page with child pages: the list is the index route, so its breadcrumb links back.
  return { path, handle, children: [{ index: true, element: gated }, ...children] };
}

const PRODUCT_VIEW = 'products.product.view';
const CUSTOMER_VIEW = 'customers.customer.view';
const PRICE_VIEW = 'pricing.price.view';

/** Catalogue, customers and import/export pages (docs/12-roadmap.md, Phase 3). */
const masterDataRoutes: RouteObject[] = [
  {
    path: 'catalog',
    handle: { breadcrumb: 'Catalogue', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="products" replace /> },
      page('products', ProductsPage, 'Products', PRODUCT_VIEW, [
        page('new', ProductCreatePage, 'New product', 'products.product.manage'),
        page(':productId', ProductDetailPage, 'Product', PRODUCT_VIEW),
      ]),
      page('categories', CategoriesPage, 'Categories', PRODUCT_VIEW),
      page('brands', BrandsPage, 'Brands', PRODUCT_VIEW),
      page('units', UnitsPage, 'Units', PRODUCT_VIEW),
      page('tax-classes', TaxClassesPage, 'Tax classes', PRODUCT_VIEW),
    ],
  },
  page('customers', CustomersPage, 'Customers', CUSTOMER_VIEW, [
    page('new', CustomerCreatePage, 'New customer', 'customers.customer.create'),
    page(':customerId', CustomerDetailPage, 'Customer', CUSTOMER_VIEW),
    page(':customerId/edit', CustomerEditPage, 'Edit customer', 'customers.customer.edit'),
  ]),
  page('customer-groups', CustomerGroupsPage, 'Customer groups', CUSTOMER_VIEW),
  {
    path: 'pricing',
    handle: { breadcrumb: 'Pricing', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="price-lists" replace /> },
      page('price-lists', PriceListsPage, 'Price lists', PRICE_VIEW, [
        page(':listId', PriceListDetailPage, 'Price list', PRICE_VIEW),
      ]),
      page('price-groups', PriceGroupsPage, 'Price groups', PRICE_VIEW, [
        page(':groupId', PriceGroupDetailPage, 'Price group', PRICE_VIEW),
      ]),
      page('check', PriceCheckPage, 'Price check', PRICE_VIEW),
    ],
  },
  {
    path: 'data',
    handle: { breadcrumb: 'Import & export', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="imports" replace /> },
      page('imports', ImportsPage, 'Imports', undefined, [
        page(':importId', ImportDetailPage, 'Import'),
      ]),
      page('exports', ExportsPage, 'Exports'),
    ],
  },
];

const STOCK_VIEW = 'inventory.stock.view';

/** Stock levels, movements and stock documents (docs/12-roadmap.md, Phase 5D). */
const inventoryRoutes: RouteObject[] = [
  {
    path: 'inventory',
    handle: { breadcrumb: 'Inventory', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="stock" replace /> },
      page('stock', StockPage, 'Stock', STOCK_VIEW),
      page('movements', MovementsPage, 'Movements', STOCK_VIEW),
      page('documents', DocumentsPage, 'Stock documents', STOCK_VIEW, [
        page('new', DocumentCreatePage, 'New document', 'inventory.document.manage'),
        page(':documentId', DocumentDetailPage, 'Document', STOCK_VIEW),
        page(':documentId/edit', DocumentEditPage, 'Edit', 'inventory.document.manage'),
      ]),
    ],
  },
];

/** Retail till, sales history and counter board (docs/12-roadmap.md, Phase 5E). */
const posRoutes: RouteObject[] = [
  {
    path: 'pos',
    handle: { breadcrumb: 'Till', workspace: true } satisfies RouteHandle,
    children: [
      {
        index: true,
        element: (
          <RequirePermission permission="pos.sale.create">
            <PosPage />
          </RequirePermission>
        ),
      },
      page('sales', SalesPage, 'Sales', 'billing.invoice.view'),
      page('counter', CounterBoardPage, 'Counter board', 'pos.sale.create'),
    ],
  },
];

const INVOICE_VIEW = 'billing.invoice.view';
const PAYMENT_VIEW = 'billing.payment.view';

/** Invoices, payments, credit notes, till sessions and payment modes (Phase 5F). */
const billingRoutes: RouteObject[] = [
  {
    path: 'billing',
    handle: { breadcrumb: 'Billing', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="invoices" replace /> },
      page('invoices', InvoicesPage, 'Invoices', INVOICE_VIEW, [
        page(':invoiceId', InvoiceDetailPage, 'Invoice', INVOICE_VIEW),
      ]),
      page('cancellations', InvoiceCancellationsPage, 'Cancellations', INVOICE_VIEW),
      page('payments', PaymentsPage, 'Payments', PAYMENT_VIEW, [
        page('new', RecordPaymentPage, 'Record payment', 'billing.payment.record'),
        page(':paymentId', PaymentDetailPage, 'Payment', PAYMENT_VIEW),
      ]),
      page('refunds', RefundsPage, 'Refunds', PAYMENT_VIEW),
      page('ageing', AgeingPage, 'AR ageing', 'receivables.ledger.view'),
      page('credit-notes', CreditNotesPage, 'Credit notes', INVOICE_VIEW, [
        page(':creditNoteId', CreditNoteDetailPage, 'Credit note', INVOICE_VIEW),
      ]),
      page('till-sessions', TillSessionsPage, 'Till sessions', 'pos.sale.create'),
      page('payment-modes', PaymentModesPage, 'Payment modes'),
    ],
  },
];

const financeRoutes: RouteObject[] = [
  {
    path: 'finance',
    handle: { breadcrumb: 'Accounting', workspace: true } satisfies RouteHandle,
    children: [
      { index: true, element: <Navigate to="financial-years" replace /> },
      page('financial-years', FinancialYearsPage, 'Financial years', 'finance.period.view', [
        page(':fyId', FinancialYearDetailPage, 'Financial year', 'finance.period.view'),
      ]),
    ],
  },
];

const reportRoutes: RouteObject[] = [
  page('reports', ReportsPage, 'Reports', undefined, [
    page(':reportKey', ReportViewerPage, 'Report'),
  ]),
];

const orderRoutes: RouteObject[] = [
  page('orders', OrdersPage, 'Orders', 'orders.order.view', [
    page('new', OrderFormPage, 'New order', 'orders.order.manage'),
    page(':orderId', OrderDetailPage, 'Order', 'orders.order.view', [
      page('edit', OrderFormPage, 'Edit', 'orders.order.manage'),
    ]),
  ]),
  page('quotations', QuotationsPage, 'Quotations', 'orders.quotation.view', [
    page('new', QuotationFormPage, 'New quotation', 'orders.quotation.manage'),
    page(':quotationId', QuotationDetailPage, 'Quotation', 'orders.quotation.view', [
      page('edit', QuotationFormPage, 'Edit', 'orders.quotation.manage'),
    ]),
  ]),
  page('transfers', TransfersPage, 'Order transfers', 'orders.order.view'),
  page('dispatches', DispatchesPage, 'Dispatches', 'orders.order.view', [
    page('new', DispatchCreatePage, 'New dispatch', 'orders.dispatch.manage'),
    page(':dispatchId', DispatchDetailPage, 'Dispatch', 'orders.order.view'),
  ]),
  page('drivers', DriversPage, 'Drivers', 'orders.driver.manage'),
  page('delivery-runs', DeliveryRunsPage, 'Delivery runs', 'orders.delivery.manage', [
    page(':runId', DeliveryRunDetailPage, 'Delivery run', 'orders.delivery.manage'),
  ]),
  page('deliveries/mine', MyDeliveriesPage, 'My deliveries', 'orders.delivery.execute'),
];

const SETTINGS_COMPONENTS: Readonly<Record<SettingsPageKey, ComponentType>> = {
  'settings/sessions': SessionsPage,
  'settings/password': ChangePasswordPage,
  'settings/branches': BranchesPage,
  'settings/business-entities': BusinessEntitiesPage,
  'settings/roles': RolesPage,
  'settings/team': TeamPage,
  'settings/order-types': OrderTypesPage,
  'settings/print-templates': PrintTemplatesPage,
  'settings/audit-logs': AuditLogsPage,
  'settings/support-access': SupportAccessPage,
};

/** Settings routes come from SETTINGS_PAGES, so the sidebar and the page gate share one permission. */
const settingsRoutes: RouteObject[] = SETTINGS_PAGES.map((page) => {
  const Page = SETTINGS_COMPONENTS[page.key];
  const permission = 'permission' in page ? page.permission : undefined;
  return {
    path: page.path.replace(/^settings\//, ''),
    element: (
      <RequirePermission permission={permission}>
        <Page />
      </RequirePermission>
    ),
    handle: { breadcrumb: page.label, workspace: true, permission } satisfies RouteHandle,
  };
});

/**
 * Route tree. URL shape: /t/:tenantSlug/:workspace/... (docs/03-frontend-architecture.md).
 * Tenant and workspace live in the URL so back/forward, refresh and deep links work.
 */
export const appRoutes: RouteObject[] = [
  {
    path: '/',
    element: <RootLayout />,
    errorElement: <RouteErrorBoundary />,
    children: [
      { path: 'error/:code', element: <ErrorCodePage /> },
      // Works signed in or out, so it sits outside the auth-page layout.
      { path: 'invite/:token', element: <InvitationPage /> },
      {
        element: <AuthLayout />,
        children: [
          { path: 'login', element: <LoginPage /> },
          { path: 'register', element: <RegisterPage /> },
          { path: 'register/verify', element: <VerifyRegistrationPage /> },
          { path: 'forgot-password', element: <ForgotPasswordPage /> },
          { path: 'reset-password', element: <ResetPasswordPage /> },
        ],
      },
      {
        element: <RequireAuth />,
        children: [
          { index: true, element: <HomeRedirect /> },
          {
            path: 'platform',
            element: <RequirePlatformAdmin />,
            children: [
              {
                element: <PlatformLayout />,
                errorElement: <RouteErrorBoundary />,
                children: [
                  { index: true, element: <Navigate to="tenants" replace /> },
                  { path: 'tenants', element: <PlatformTenantsPage /> },
                  { path: 'tenants/:id', element: <PlatformTenantDetailPage /> },
                  { path: 'onboarding', element: <PlatformOnboardingPage /> },
                  { path: 'support-access', element: <PlatformSupportAccessPage /> },
                  { path: 'audit-logs', element: <PlatformAuditLogsPage /> },
                  { path: 'health', element: <PlatformHealthPage /> },
                  { path: '*', element: <NotFoundPage /> },
                ],
              },
            ],
          },
          {
            path: 't/:tenantSlug',
            element: <TenantGate />,
            children: [
              { index: true, element: <Navigate to="management/dashboard" replace /> },
              {
                path: 'onboarding',
                element: (
                  <RequirePermission permission="tenant.settings.manage">
                    <OnboardingPage />
                  </RequirePermission>
                ),
              },
              {
                path: ':workspace',
                loader: requireWorkspace,
                element: <WorkspaceGate />,
                handle: workspaceHandle,
                children: [
                  {
                    // Pathless route so page errors render inside the shell, keeping navigation usable.
                    errorElement: <RouteErrorBoundary />,
                    children: [
                      { index: true, element: <Navigate to="dashboard" replace /> },
                      {
                        path: 'dashboard',
                        element: <WorkspaceOverviewPage />,
                        handle: { breadcrumb: 'Overview', workspace: true } satisfies RouteHandle,
                      },
                      ...masterDataRoutes,
                      ...inventoryRoutes,
                      ...posRoutes,
                      ...billingRoutes,
                      ...financeRoutes,
                      ...reportRoutes,
                      ...orderRoutes,
                      page('notifications', NotificationsPage, 'Notifications'),
                      {
                        path: 'settings',
                        element: <SettingsLayout />,
                        handle: { breadcrumb: 'Settings', workspace: true } satisfies RouteHandle,
                        children: [
                          { index: true, element: <Navigate to="sessions" replace /> },
                          ...settingsRoutes,
                        ],
                      },
                      {
                        path: 'system/status',
                        element: <SystemStatusPage />,
                        handle: {
                          breadcrumb: 'System status',
                          workspace: true,
                        } satisfies RouteHandle,
                      },
                      { path: '*', element: <NotFoundPage /> },
                    ],
                  },
                ],
              },
            ],
          },
        ],
      },
      { path: '*', element: <NotFoundPage /> },
    ],
  },
];
