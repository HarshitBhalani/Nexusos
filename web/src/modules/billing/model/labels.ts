import { add, cmp, isNegative, isZero, min, sub } from '@/utils/decimal';

/** Display labels and small helpers shared by the billing screens. */

export type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';
export interface Label {
  label: string;
  tone: Tone;
}

export const PAYMENT_STATUS: Readonly<Record<string, Label>> = {
  paid: { label: 'Paid', tone: 'success' },
  partial: { label: 'Part paid', tone: 'warning' },
  unpaid: { label: 'Unpaid', tone: 'danger' },
};

export const INVOICE_STATUS: Readonly<Record<string, Label>> = {
  draft: { label: 'Draft', tone: 'neutral' },
  discarded: { label: 'Discarded', tone: 'neutral' },
  finalised: { label: 'Issued', tone: 'info' },
  cancelled: { label: 'Cancelled', tone: 'danger' },
};

export const DOC_KIND_LABELS: Readonly<Record<string, string>> = {
  tax_invoice: 'Tax invoice',
  bill_of_supply: 'Bill of supply',
};

export const CHANNEL_LABELS: Readonly<Record<string, string>> = {
  retail: 'Retail',
  bulk: 'Bulk',
};

export const PAYMENT_SOURCE_LABELS: Readonly<Record<string, string>> = {
  pos_sale: 'Till sale',
  receipt: 'Receipt',
};

export const LEDGER_DOC_LABELS: Readonly<Record<string, string>> = {
  invoice: 'Invoice',
  payment: 'Payment',
  credit_note: 'Credit note',
  refund: 'Refund',
  invoice_reversal: 'Invoice reversal',
  payment_reversal: 'Payment reversal',
};

export const PAYMENT_RECORD_STATUS: Readonly<Record<string, Label>> = {
  recorded: { label: 'Recorded', tone: 'info' },
  reconciled: { label: 'Reconciled', tone: 'success' },
  cancelled: { label: 'Cancelled', tone: 'danger' },
};

export const CANCELLATION_STATUS: Readonly<Record<string, Label>> = {
  requested: { label: 'Ready to approve', tone: 'info' },
  review_required: { label: 'Supply review needed', tone: 'warning' },
  approved: { label: 'Approved', tone: 'info' },
  rejected: { label: 'Rejected', tone: 'danger' },
  completed: { label: 'Cancelled', tone: 'success' },
};

export const AGEING_BUCKET_LABELS: Readonly<Record<string, string>> = {
  current: 'Current',
  days_1_30: '1–30 days',
  days_31_60: '31–60 days',
  days_61_90: '61–90 days',
  days_90_plus: '90+ days',
};

export const MODE_TYPE_LABELS: Readonly<Record<string, string>> = {
  cash: 'Cash',
  upi: 'UPI',
  card: 'Card',
  bank: 'Bank transfer',
  cheque: 'Cheque',
  other: 'Other',
};

export function labelOf(map: Readonly<Record<string, Label>>, key: string): Label {
  return map[key] ?? { label: key, tone: 'neutral' };
}

/** The customer on a document: the account, the typed name, or walk-in. */
export function customerOf(doc: {
  customer: { name: string } | null;
  customer_name?: string;
}): string {
  if (doc.customer !== null) {
    return doc.customer.name;
  }
  return doc.customer_name === undefined || doc.customer_name === ''
    ? 'Walk-in'
    : doc.customer_name;
}

/** True when an issued invoice still has money due after its due date. */
export function isOverdue(
  inv: { status: string; amount_due: string; due_date: string | null },
  today: string,
): boolean {
  return (
    inv.status === 'finalised' &&
    !isZero(inv.amount_due) &&
    !isNegative(inv.amount_due) &&
    inv.due_date !== null &&
    inv.due_date < today
  );
}

/**
 * Spreads `amount` over invoices in the given order (oldest first), never more than is due
 * on each. Returns the amount per invoice id; invoices that get nothing are left out.
 */
export function allocateOldestFirst(
  amount: string,
  invoices: readonly { id: string; amount_due: string }[],
): Record<string, string> {
  const out: Record<string, string> = {};
  let left = amount;
  for (const inv of invoices) {
    if (cmp(left, '0') <= 0) {
      break;
    }
    if (cmp(inv.amount_due, '0') <= 0) {
      continue;
    }
    const take = min(left, inv.amount_due);
    out[inv.id] = take;
    left = sub(left, take);
  }
  return out;
}

/** Sum of the allocation amounts that are valid decimals; invalid entries count as zero. */
export function allocatedTotal(
  amounts: Readonly<Record<string, string | undefined>>,
  valid: (s: string) => boolean,
): string {
  let total = '0';
  for (const v of Object.values(amounts)) {
    if (v !== undefined && v.trim() !== '' && valid(v.trim())) {
      total = add(total, v.trim());
    }
  }
  return total;
}
