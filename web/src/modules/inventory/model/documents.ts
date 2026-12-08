import type { DocStatus, DocType, MovementType, StockDocument } from '../api/inventoryApi';

export const PERM = {
  view: 'inventory.stock.view',
  manage: 'inventory.document.manage',
  post: 'inventory.document.post',
  receive: 'inventory.transfer.receive',
  reorder: 'inventory.reorder.manage',
} as const;

export const DOC_TYPE_INFO: Readonly<
  Record<DocType, { label: string; description: string; direction: 'in' | 'out' | null }>
> = {
  opening: {
    label: 'Opening stock',
    description: 'Stock you already have when you start, for items with no history in the branch.',
    direction: 'in',
  },
  adjustment: {
    label: 'Adjustment',
    description: 'Correct counts up or down after a stock check. Needs a reason.',
    direction: null,
  },
  damage: {
    label: 'Damage / wastage',
    description: 'Write off spoilt, expired or broken stock. Needs a reason.',
    direction: 'out',
  },
  production: {
    label: 'Production',
    description: 'Ingredients used (out) and goods made (in), e.g. a batch of sweets.',
    direction: null,
  },
  transfer: {
    label: 'Transfer',
    description: 'Send stock to another branch. It is in transit until that branch receives it.',
    direction: 'out',
  },
  request: {
    label: 'Stock request',
    description: 'Ask another branch to send you stock. They answer with a transfer or decline.',
    direction: 'in',
  },
};

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';

export const DOC_STATUS_INFO: Readonly<Record<DocStatus, { label: string; tone: Tone }>> = {
  draft: { label: 'Draft', tone: 'neutral' },
  posted: { label: 'Posted', tone: 'success' },
  in_transit: { label: 'In transit', tone: 'info' },
  received: { label: 'Received', tone: 'success' },
  submitted: { label: 'Waiting for reply', tone: 'warning' },
  fulfilled: { label: 'Answered', tone: 'success' },
  rejected: { label: 'Declined', tone: 'danger' },
  cancelled: { label: 'Cancelled', tone: 'neutral' },
};

export const MOVEMENT_LABELS: Readonly<Record<MovementType, string>> = {
  opening: 'Opening stock',
  sale: 'Sale',
  sale_return: 'Sale return',
  dispatch: 'Dispatch',
  delivery: 'Delivery',
  handover: 'Handover',
  adjustment: 'Adjustment',
  transfer_out: 'Transfer out',
  transfer_in: 'Transfer in',
  damage: 'Damage',
  production_in: 'Produced',
  production_out: 'Used in production',
};

export function movementLabel(type: string): string {
  return (MOVEMENT_LABELS as Readonly<Record<string, string>>)[type] ?? type;
}

/** The number once issued, else the draft reference. */
export function docReference(d: Pick<StockDocument, 'number' | 'draft_ref'>): string {
  return d.number ?? d.draft_ref;
}

/** Lines can be in either direction only for adjustments and production. */
export function chooseDirection(type: DocType): boolean {
  return DOC_TYPE_INFO[type].direction === null;
}

export function needsSecondBranch(type: DocType): boolean {
  return type === 'transfer' || type === 'request';
}

export function needsReason(type: DocType): boolean {
  return type === 'adjustment' || type === 'damage';
}

export type DocAction =
  'edit' | 'delete' | 'post' | 'dispatch' | 'submit' | 'receive' | 'fulfil' | 'reject' | 'cancel';

/**
 * Actions the document's state allows, each with the permission it needs and the branch
 * that permission is checked in (UI only; the server checks every request).
 */
export function availableActions(
  d: Pick<StockDocument, 'type' | 'status' | 'branch' | 'to_branch'>,
): { action: DocAction; permission: string; branchId: string }[] {
  const own = d.branch.id;
  const other = d.to_branch?.id ?? '';
  const out: { action: DocAction; permission: string; branchId: string }[] = [];
  if (d.status === 'draft') {
    out.push({ action: 'edit', permission: PERM.manage, branchId: own });
    if (d.type === 'transfer') {
      out.push({ action: 'dispatch', permission: PERM.post, branchId: own });
    } else if (d.type === 'request') {
      out.push({ action: 'submit', permission: PERM.manage, branchId: own });
    } else {
      out.push({ action: 'post', permission: PERM.post, branchId: own });
    }
    out.push({ action: 'delete', permission: PERM.manage, branchId: own });
  }
  if (d.type === 'transfer' && d.status === 'in_transit') {
    out.push({ action: 'receive', permission: PERM.receive, branchId: other });
  }
  if (d.type === 'request' && d.status === 'submitted') {
    out.push({ action: 'fulfil', permission: PERM.post, branchId: other });
    out.push({ action: 'reject', permission: PERM.post, branchId: other });
    out.push({ action: 'cancel', permission: PERM.manage, branchId: own });
  }
  return out;
}

/**
 * Checks a quantity typed for a unit: a positive decimal with at most `decimals` places.
 * Returns an error message, or null when valid.
 */
export function qtyError(value: string, decimals: number): string | null {
  const v = value.trim();
  if (v === '') {
    return 'Enter a quantity.';
  }
  const match = /^([0-9]{1,10})(?:\.([0-9]+))?$/.exec(v);
  if (match === null) {
    return 'Enter a number like 12 or 2.5.';
  }
  const fraction = (match[2] ?? '').replace(/0+$/, '');
  if (/^0*$/.test(match[1] ?? '') && fraction === '') {
    return 'Enter a quantity above zero.';
  }
  if (fraction.length > decimals) {
    return decimals === 0
      ? 'This item is counted in whole units.'
      : `Use at most ${String(decimals)} decimals for this unit.`;
  }
  return null;
}
