import { add, cmp, isDecimal, isNegative, isZero, max, min, sub, toMoney2 } from '@/utils/decimal';
import type { PaymentInput } from '@/modules/billing/api/billingApi';

/** What the cashier typed per payment mode. For cash, `amount` is what the customer handed over. */
export interface TenderEntry {
  modeId: string;
  type: string;
  amount: string;
  reference?: string | undefined;
}

export interface Settlement {
  paid: string;
  /** Still to collect (0 when paid in full). */
  remaining: string;
  /** Cash to hand back. */
  change: string;
  payments: PaymentInput[];
  error: string | null;
}

/**
 * Splits what was tendered into the payments sent to checkout. Only cash can exceed the
 * total; the excess is change, taken off the cash entries (last first) and recorded as
 * `tendered` so the receipt shows it.
 */
export function settle(total: string, entries: readonly TenderEntry[]): Settlement {
  const filled = entries.filter((e) => e.amount.trim() !== '');
  for (const e of filled) {
    if (!isDecimal(e.amount) || isNegative(e.amount)) {
      return {
        paid: '0',
        remaining: total,
        change: '0',
        payments: [],
        error: 'Enter amounts like 500 or 249.50.',
      };
    }
  }
  const paid = add('0', ...filled.map((e) => e.amount));
  const over = max(sub(paid, total), '0');
  const cash = add('0', ...filled.filter((e) => e.type === 'cash').map((e) => e.amount));
  if (cmp(over, cash) > 0) {
    return {
      paid,
      remaining: '0',
      change: '0',
      payments: [],
      error: 'Only cash can be more than the total. Lower the other amounts.',
    };
  }
  let toReturn = over;
  const applied = [...filled].reverse().map((e) => {
    if (e.type !== 'cash' || isZero(toReturn)) {
      return { e, amount: e.amount, tendered: null as string | null };
    }
    const take = min(toReturn, e.amount);
    toReturn = sub(toReturn, take);
    return { e, amount: sub(e.amount, take), tendered: e.amount };
  });
  const payments: PaymentInput[] = applied
    .reverse()
    .filter((a) => !isZero(a.amount))
    .map((a) => {
      const p: PaymentInput = { payment_mode_id: a.e.modeId, amount: toMoney2(a.amount) };
      if (a.tendered !== null && cmp(a.tendered, a.amount) !== 0) {
        p.tendered = toMoney2(a.tendered);
      }
      const ref = (a.e.reference ?? '').trim();
      if (ref !== '') {
        p.reference = ref;
      }
      return p;
    });
  return {
    paid,
    remaining: max(sub(total, paid), '0'),
    change: over,
    payments,
    error: null,
  };
}
