export const WORKSPACES = ['retail', 'bulk', 'management'] as const;
export type Workspace = (typeof WORKSPACES)[number];

export interface WorkspaceInfo {
  key: Workspace;
  label: string;
  summary: string;
  /** Modules planned for this workspace, shown as information only (see docs/12-roadmap.md). */
  planned: readonly string[];
}

export const WORKSPACE_INFO: Readonly<Record<Workspace, WorkspaceInfo>> = {
  retail: {
    key: 'retail',
    label: 'Retail',
    summary: 'Counter sales: fast checkout, receipts and the counter board.',
    planned: ['POS counter and checkout', 'Counter board', 'Sales history and day close'],
  },
  bulk: {
    key: 'bulk',
    label: 'Bulk',
    summary: 'Orders for business customers, from quotation to delivery.',
    planned: ['Orders board and list', 'Quotations', 'Branch transfers', 'Dispatch and deliveries'],
  },
  management: {
    key: 'management',
    label: 'Management',
    summary: 'Running the business: master data, billing, stock, reports and settings.',
    planned: [
      'Customers, products and pricing',
      'Inventory',
      'Invoices and payments',
      'Reports and period closing',
      'Team, roles and settings',
    ],
  },
};

export function isWorkspace(value: string | undefined): value is Workspace {
  return value !== undefined && (WORKSPACES as readonly string[]).includes(value);
}

export function workspaceHomePath(tenantSlug: string, workspace: Workspace): string {
  return `/t/${tenantSlug}/${workspace}/dashboard`;
}

/** `/` resolves to the active tenant's management dashboard (see HomeRedirect). */
export const DEFAULT_HOME_PATH = '/';
