import {
  BarChartOutlined,
  CalendarOutlined,
  DashboardOutlined,
  DatabaseOutlined,
  FileTextOutlined,
  ShopOutlined,
  InboxOutlined,
  PercentageOutlined,
  SettingOutlined,
  ShoppingOutlined,
  TeamOutlined,
  ToolOutlined,
} from '@ant-design/icons';
import type { ReactNode } from 'react';
import type { Workspace } from './workspaces';

export interface NavItem {
  /** Path relative to the workspace root, e.g. "dashboard". Groups have no path. */
  key: string;
  label: string;
  icon?: ReactNode;
  path?: string;
  /** Permission needed to see the item (UI only; the server checks every request). */
  permission?: string;
  /** Shows the item when the user holds any one of these permissions. */
  anyPermission?: readonly string[];
  children?: readonly NavItem[];
}

/** Settings pages under /t/:tenantSlug/management/settings/. Also drives the route table. */
export const SETTINGS_PAGES = [
  { key: 'settings/sessions', label: 'Sessions', path: 'settings/sessions' },
  { key: 'settings/password', label: 'Change password', path: 'settings/password' },
  {
    key: 'settings/branches',
    label: 'Branches',
    path: 'settings/branches',
    permission: 'org.branch.view',
  },
  {
    key: 'settings/business-entities',
    label: 'Business entities',
    path: 'settings/business-entities',
    permission: 'org.entity.view',
  },
  { key: 'settings/team', label: 'Team', path: 'settings/team', permission: 'team.member.view' },
  { key: 'settings/roles', label: 'Roles', path: 'settings/roles', permission: 'team.role.view' },
  {
    key: 'settings/order-types',
    label: 'Order types',
    path: 'settings/order-types',
    permission: 'orders.type.manage',
  },
  {
    key: 'settings/print-templates',
    label: 'Print templates',
    path: 'settings/print-templates',
    permission: 'printing.template.view',
  },
  {
    key: 'settings/audit-logs',
    label: 'Audit logs',
    path: 'settings/audit-logs',
    permission: 'audit.log.view',
  },
  {
    key: 'settings/support-access',
    label: 'Support access',
    path: 'settings/support-access',
    permission: 'tenant.settings.view',
  },
] as const satisfies readonly NavItem[];

export type SettingsPageKey = (typeof SETTINGS_PAGES)[number]['key'];

/**
 * Sidebar menu per workspace. Only pages that exist are listed; modules are added here
 * as they are built (docs/12-roadmap.md).
 */
const OVERVIEW: NavItem = {
  key: 'dashboard',
  label: 'Overview',
  icon: <DashboardOutlined />,
  path: 'dashboard',
};

const SYSTEM: NavItem = {
  key: 'system',
  label: 'System',
  icon: <ToolOutlined />,
  children: [{ key: 'system/status', label: 'Status', path: 'system/status' }],
};

const SETTINGS: NavItem = {
  key: 'settings',
  label: 'Settings',
  icon: <SettingOutlined />,
  children: SETTINGS_PAGES,
};

const CATALOGUE: NavItem = {
  key: 'catalog',
  label: 'Catalogue',
  icon: <ShoppingOutlined />,
  children: [
    {
      key: 'catalog/products',
      label: 'Products',
      path: 'catalog/products',
      permission: 'products.product.view',
    },
    {
      key: 'catalog/categories',
      label: 'Categories',
      path: 'catalog/categories',
      permission: 'products.product.view',
    },
    {
      key: 'catalog/brands',
      label: 'Brands',
      path: 'catalog/brands',
      permission: 'products.product.view',
    },
    {
      key: 'catalog/units',
      label: 'Units',
      path: 'catalog/units',
      permission: 'products.product.view',
    },
    {
      key: 'catalog/tax-classes',
      label: 'Tax classes',
      path: 'catalog/tax-classes',
      permission: 'products.product.view',
    },
  ],
};

const CUSTOMERS: NavItem = {
  key: 'customers-section',
  label: 'Customers',
  icon: <TeamOutlined />,
  children: [
    {
      key: 'customers',
      label: 'Customers',
      path: 'customers',
      permission: 'customers.customer.view',
    },
    {
      key: 'customer-groups',
      label: 'Groups',
      path: 'customer-groups',
      permission: 'customers.customer.view',
    },
  ],
};

const PRICING: NavItem = {
  key: 'pricing',
  label: 'Pricing',
  icon: <PercentageOutlined />,
  children: [
    {
      key: 'pricing/price-lists',
      label: 'Price lists',
      path: 'pricing/price-lists',
      permission: 'pricing.price.view',
    },
    {
      key: 'pricing/price-groups',
      label: 'Price groups',
      path: 'pricing/price-groups',
      permission: 'pricing.price.view',
    },
    {
      key: 'pricing/check',
      label: 'Price check',
      path: 'pricing/check',
      permission: 'pricing.price.view',
    },
  ],
};

const INVENTORY: NavItem = {
  key: 'inventory',
  label: 'Inventory',
  icon: <InboxOutlined />,
  children: [
    {
      key: 'inventory/stock',
      label: 'Stock',
      path: 'inventory/stock',
      permission: 'inventory.stock.view',
    },
    {
      key: 'inventory/documents',
      label: 'Stock documents',
      path: 'inventory/documents',
      permission: 'inventory.stock.view',
    },
    {
      key: 'inventory/movements',
      label: 'Movements',
      path: 'inventory/movements',
      permission: 'inventory.stock.view',
    },
  ],
};

const POS: NavItem = {
  key: 'pos-section',
  label: 'Till',
  icon: <ShopOutlined />,
  children: [
    { key: 'pos', label: 'Till', path: 'pos', permission: 'pos.sale.create' },
    { key: 'pos/sales', label: 'Sales', path: 'pos/sales', permission: 'billing.invoice.view' },
    {
      key: 'pos/counter',
      label: 'Counter board',
      path: 'pos/counter',
      permission: 'pos.sale.create',
    },
  ],
};

const BILLING: NavItem = {
  key: 'billing',
  label: 'Billing',
  icon: <FileTextOutlined />,
  children: [
    {
      key: 'billing/invoices',
      label: 'Invoices',
      path: 'billing/invoices',
      permission: 'billing.invoice.view',
    },
    {
      key: 'billing/cancellations',
      label: 'Cancellations',
      path: 'billing/cancellations',
      permission: 'billing.invoice.view',
    },
    {
      key: 'billing/payments',
      label: 'Payments',
      path: 'billing/payments',
      permission: 'billing.payment.view',
    },
    {
      key: 'billing/refunds',
      label: 'Refunds',
      path: 'billing/refunds',
      permission: 'billing.payment.view',
    },
    {
      key: 'billing/ageing',
      label: 'AR ageing',
      path: 'billing/ageing',
      permission: 'receivables.ledger.view',
    },
    {
      key: 'billing/credit-notes',
      label: 'Credit notes',
      path: 'billing/credit-notes',
      permission: 'billing.invoice.view',
    },
    {
      key: 'billing/till-sessions',
      label: 'Till sessions',
      path: 'billing/till-sessions',
      permission: 'pos.session.manage',
    },
    { key: 'billing/payment-modes', label: 'Payment modes', path: 'billing/payment-modes' },
  ],
};

/** Imports and exports are private to the user; each page checks per-kind permissions. */
const DATA: NavItem = {
  key: 'data',
  label: 'Import & export',
  icon: <DatabaseOutlined />,
  children: [
    { key: 'data/imports', label: 'Imports', path: 'data/imports' },
    { key: 'data/exports', label: 'Exports', path: 'data/exports' },
  ],
};

const ORDERS: NavItem = {
  key: 'orders-section',
  label: 'Orders',
  icon: <FileTextOutlined />,
  children: [
    { key: 'orders', label: 'Orders', path: 'orders', permission: 'orders.order.view' },
    {
      key: 'orders/new',
      label: 'New order',
      path: 'orders/new',
      permission: 'orders.order.manage',
    },
    {
      key: 'quotations',
      label: 'Quotations',
      path: 'quotations',
      permission: 'orders.quotation.view',
    },
    {
      key: 'transfers',
      label: 'Transfers',
      path: 'transfers',
      permission: 'orders.order.view',
    },
  ],
};

const DELIVERY: NavItem = {
  key: 'delivery-section',
  label: 'Dispatch & delivery',
  icon: <InboxOutlined />,
  children: [
    {
      key: 'dispatches',
      label: 'Dispatches',
      path: 'dispatches',
      permission: 'orders.order.view',
    },
    {
      key: 'delivery-runs',
      label: 'Delivery runs',
      path: 'delivery-runs',
      permission: 'orders.delivery.manage',
    },
    {
      key: 'drivers',
      label: 'Drivers',
      path: 'drivers',
      permission: 'orders.driver.manage',
    },
    {
      key: 'deliveries/mine',
      label: 'My deliveries',
      path: 'deliveries/mine',
      permission: 'orders.delivery.execute',
    },
  ],
};

const REPORT_VIEW_PERMISSIONS = [
  'reports.sales.view',
  'reports.gst.view',
  'reports.receivables.view',
  'reports.inventory.view',
] as const;

const FINANCE: NavItem = {
  key: 'finance',
  label: 'Accounting',
  icon: <CalendarOutlined />,
  children: [
    {
      key: 'finance/financial-years',
      label: 'Financial years',
      path: 'finance/financial-years',
      permission: 'finance.period.view',
    },
  ],
};

const REPORTS: NavItem = {
  key: 'reports',
  label: 'Reports',
  icon: <BarChartOutlined />,
  path: 'reports',
  anyPermission: REPORT_VIEW_PERMISSIONS,
};

/** Bulk counters collect payments against accounts; setup stays in management. */
const BILLING_DESK: NavItem = { ...BILLING, children: BILLING.children?.slice(0, 3) };

/** Retail and bulk counters look things up; setup lives in management. */
const LOOKUPS: readonly NavItem[] = [
  { ...CATALOGUE, children: CATALOGUE.children?.slice(0, 1) },
  { ...CUSTOMERS, children: CUSTOMERS.children?.slice(0, 1) },
];

export const NAVIGATION: Readonly<Record<Workspace, readonly NavItem[]>> = {
  retail: [OVERVIEW, POS, ...LOOKUPS, INVENTORY, SYSTEM],
  bulk: [OVERVIEW, ORDERS, DELIVERY, ...LOOKUPS, BILLING_DESK, INVENTORY, REPORTS, SYSTEM],
  management: [
    OVERVIEW,
    CATALOGUE,
    CUSTOMERS,
    PRICING,
    BILLING,
    FINANCE,
    INVENTORY,
    REPORTS,
    DATA,
    SETTINGS,
    SYSTEM,
  ],
};

/** Removes items the user may not see, and groups left without children. */
export function visibleNavItems(
  items: readonly NavItem[],
  can: (permission: string) => boolean,
): NavItem[] {
  return items.flatMap((item): NavItem[] => {
    if (item.permission !== undefined && !can(item.permission)) {
      return [];
    }
    if (item.anyPermission !== undefined && !item.anyPermission.some(can)) {
      return [];
    }
    if (item.children === undefined) {
      return [item];
    }
    const children = visibleNavItems(item.children, can);
    return children.length === 0 ? [] : [{ ...item, children }];
  });
}
