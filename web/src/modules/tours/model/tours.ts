import type { Workspace } from '@/constants/workspaces';
import { hasPermission } from '@/hooks/usePermission';
import type { MyPermissions } from '@/services/auth/schemas';

/**
 * Tour content (Phase 4E + Phase 10B role guides). Steps point at `data-tour` anchors
 * in the app shell; missing anchors are skipped, and steps whose permission the role
 * lacks are omitted.
 */

export type TourKey =
  | 'management_basics'
  | 'workspace_basics'
  | 'cashier_retail'
  | 'sales_bulk'
  | 'inventory_ops'
  | 'accountant_finance'
  | 'delivery_ops';

/** Anchors placed in the app shell with `data-tour`. */
export type TourAnchor = 'nav' | 'workspace-switcher' | 'tenant-switcher' | 'user-menu';

export interface TourStepDefinition {
  /** Highlighted element; omitted steps show in the middle of the screen. */
  anchor?: TourAnchor;
  title: string;
  description: string;
  /** Only shown to people who hold this permission. */
  permission?: string;
}

export interface TourDefinition {
  key: TourKey;
  steps: readonly TourStepDefinition[];
}

export interface RoleTourMeta {
  key: Exclude<TourKey, 'management_basics' | 'workspace_basics'>;
  label: string;
  permission: string;
}

const ACCOUNT_STEP: TourStepDefinition = {
  anchor: 'user-menu',
  title: 'Your account',
  description:
    "Change your password, see where you're signed in, take this tour again or sign out.",
};

export const ROLE_TOURS: readonly RoleTourMeta[] = [
  { key: 'cashier_retail', label: 'Cashier & POS guide', permission: 'pos.sale.create' },
  { key: 'sales_bulk', label: 'Bulk sales & orders guide', permission: 'orders.order.view' },
  { key: 'inventory_ops', label: 'Inventory & stock guide', permission: 'inventory.stock.view' },
  {
    key: 'accountant_finance',
    label: 'Finance & GST reports guide',
    permission: 'reports.gst.view',
  },
  {
    key: 'delivery_ops',
    label: 'Delivery runs & COD guide',
    permission: 'orders.delivery.execute',
  },
];

export const TOURS: Readonly<Record<TourKey, TourDefinition>> = {
  management_basics: {
    key: 'management_basics',
    steps: [
      {
        title: 'Welcome to NexusOS',
        description:
          'A one-minute look around. You can leave at any time and take the tour again from your account menu.',
      },
      {
        anchor: 'nav',
        title: 'Your pages',
        description:
          'Everything in this workspace is in the sidebar. You only see the pages your role allows.',
      },
      {
        anchor: 'workspace-switcher',
        title: 'Workspaces',
        description:
          'Management is for running the business. Selling happens in the Retail or Bulk workspace; switch here.',
      },
      {
        anchor: 'tenant-switcher',
        title: 'Your businesses',
        description: 'You work in more than one business. Switch between them here.',
      },
      {
        title: 'Products and customers',
        description:
          'Add products under Catalogue and customers under Customers, or bring them in from a spreadsheet with Import & export.',
        permission: 'products.product.view',
      },
      {
        title: 'Your team',
        description:
          'Invite people and choose what they can do and in which branches under Settings → Team.',
        permission: 'team.member.view',
      },
      ACCOUNT_STEP,
    ],
  },
  workspace_basics: {
    key: 'workspace_basics',
    steps: [
      {
        title: 'Welcome to your workspace',
        description:
          'A quick look at where things are. You can take the tour again from your account menu.',
      },
      {
        anchor: 'nav',
        title: 'Your pages',
        description: 'The pages you can use here are in the sidebar.',
      },
      {
        anchor: 'workspace-switcher',
        title: 'Workspaces',
        description: 'Switch to another workspace your business uses here.',
      },
      ACCOUNT_STEP,
    ],
  },
  cashier_retail: {
    key: 'cashier_retail',
    steps: [
      {
        title: 'Retail POS till',
        description:
          'Open a till session before scanning items or taking payments, then reconcile cash and UPI totals on close.',
        permission: 'pos.session.manage',
      },
      {
        title: 'Counter billing',
        description:
          'Use Point of sale to scan SKUs/barcodes, apply discounts within your role limits, and print thermal receipts.',
        permission: 'pos.sale.create',
      },
      {
        title: 'Returns and credit notes',
        description:
          'Issue credit notes directly from an invoice in Billing → Credit notes to restore stock and customer balance.',
        permission: 'billing.credit_note.create',
      },
      ACCOUNT_STEP,
    ],
  },
  sales_bulk: {
    key: 'sales_bulk',
    steps: [
      {
        title: 'Quotations to orders',
        description:
          'Prepare wholesale quotations in Bulk → Quotations, get approval if required, and convert them cleanly into orders.',
        permission: 'orders.quotation.view',
      },
      {
        anchor: 'nav',
        title: 'Stock reservations and dispatch',
        description:
          'Confirmed orders reserve branch stock automatically. Track preparation, partial dispatches, and invoicing from Orders.',
        permission: 'orders.order.view',
      },
      {
        title: 'Saved table views',
        description:
          'Filter orders or customers by status, branch, or credit limit and save your favourite views in any list table.',
      },
      ACCOUNT_STEP,
    ],
  },
  inventory_ops: {
    key: 'inventory_ops',
    steps: [
      {
        anchor: 'nav',
        title: 'Live stock and reorder alerts',
        description:
          'Monitor on-hand vs soft-reserved stock per branch in Inventory → Stock, and spot low-stock lines immediately.',
        permission: 'inventory.stock.view',
      },
      {
        title: 'Stock documents and transfers',
        description:
          'Record opening stock, adjustments, damage, and inter-branch transfers using posted stock documents.',
        permission: 'inventory.document.manage',
      },
      {
        title: 'Customise your sidebar',
        description:
          'Use Customize menu at the bottom of the sidebar to reorder or hide sections you rarely open.',
      },
      ACCOUNT_STEP,
    ],
  },
  accountant_finance: {
    key: 'accountant_finance',
    steps: [
      {
        anchor: 'nav',
        title: 'Financial years and period locks',
        description:
          'Manage accounting periods and close financial years under Accounting → Financial years to protect finalised books.',
        permission: 'finance.period.view',
      },
      {
        title: 'GST & receivables reports',
        description:
          'Run GST sales, HSN summary, ageing, and collections reports and export them to Excel or CSV from Reports.',
        permission: 'reports.gst.view',
      },
      {
        title: 'Audit trail and reconciliations',
        description:
          'Inspect every posting, cancellation, and support action under Settings → Audit logs.',
        permission: 'audit.log.view',
      },
      ACCOUNT_STEP,
    ],
  },
  delivery_ops: {
    key: 'delivery_ops',
    steps: [
      {
        anchor: 'nav',
        title: 'Daily delivery runs',
        description: 'View your assigned stops in route sequence under Delivery → My deliveries.',
        permission: 'orders.delivery.execute',
      },
      {
        title: 'Proof and COD settlement',
        description:
          'Mark each stop delivered or failed, capture signature/photo proof, and record COD cash collected cleanly.',
        permission: 'orders.delivery.execute',
      },
      ACCOUNT_STEP,
    ],
  },
};

export function tourKeyFor(workspace: Workspace): TourKey {
  return workspace === 'management' ? 'management_basics' : 'workspace_basics';
}

export function availableRoleTours(permissions: MyPermissions | undefined): RoleTourMeta[] {
  return ROLE_TOURS.filter((tour) => hasPermission(permissions, tour.permission));
}

export function anchorSelector(anchor: TourAnchor): string {
  return `[data-tour="${anchor}"]`;
}

/** The anchor element, if it is on screen and has content. */
export function findAnchor(anchor: TourAnchor): HTMLElement | null {
  const element = document.querySelector<HTMLElement>(anchorSelector(anchor));
  return element !== null && element.childElementCount > 0 ? element : null;
}

/** Steps this user should see right now. */
export function stepsFor(
  tour: TourDefinition,
  permissions: MyPermissions | undefined,
  isPresent: (anchor: TourAnchor) => boolean,
): TourStepDefinition[] {
  return tour.steps.filter(
    (step) =>
      (step.permission === undefined || hasPermission(permissions, step.permission)) &&
      (step.anchor === undefined || isPresent(step.anchor)),
  );
}
