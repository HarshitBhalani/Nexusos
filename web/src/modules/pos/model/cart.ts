import { add, isDecimal, isZero } from '@/utils/decimal';
import type { SaleLineInput } from '@/modules/billing/api/billingApi';

/** One line of the till's cart. Prices and tax come from the server's quote. */
export interface CartLine {
  variantId: string;
  sku: string;
  name: string;
  unitCode: string;
  /** Decimals the unit allows (0 = whole units). */
  decimals: number;
  qty: string;
  /** A manual price (needs pos.price.override); undefined = the resolved price. */
  unitPrice?: string | undefined;
  discount?: { kind: 'amount' | 'percent'; value: string } | undefined;
}

export type CartItem = Omit<CartLine, 'qty' | 'unitPrice' | 'discount'>;

/** Adds an item, or one more of it when it is already in the cart (scanning twice = 2). */
export function addItem(cart: readonly CartLine[], item: CartItem, qty = '1'): CartLine[] {
  const existing = cart.find((l) => l.variantId === item.variantId);
  if (existing === undefined) {
    return [...cart, { ...item, qty }];
  }
  return cart.map((l) => (l.variantId === item.variantId ? { ...l, qty: add(l.qty, qty) } : l));
}

export function updateLine(
  cart: readonly CartLine[],
  variantId: string,
  patch: Partial<Pick<CartLine, 'qty' | 'unitPrice' | 'discount'>>,
): CartLine[] {
  return cart.map((l) => (l.variantId === variantId ? { ...l, ...patch } : l));
}

export function removeLine(cart: readonly CartLine[], variantId: string): CartLine[] {
  return cart.filter((l) => l.variantId !== variantId);
}

/** A quantity the unit accepts: positive, within its decimals. */
export function validQty(qty: string, decimals: number): boolean {
  const m = /^([0-9]{1,10})(?:\.([0-9]+))?$/.exec(qty.trim());
  if (m === null || !isDecimal(qty) || isZero(qty)) {
    return false;
  }
  return (m[2] ?? '').replace(/0+$/, '').length <= decimals;
}

/** Lines for /pos/quote and /pos/checkout. Lines with an invalid quantity are left out. */
export function toSaleLines(cart: readonly CartLine[]): SaleLineInput[] {
  return cart
    .filter((l) => validQty(l.qty, l.decimals))
    .map((l) => {
      const line: SaleLineInput = { variant_id: l.variantId, qty: l.qty.trim() };
      if (l.unitPrice !== undefined) {
        line.unit_price = l.unitPrice;
      }
      if (l.discount !== undefined && !isZero(l.discount.value)) {
        if (l.discount.kind === 'amount') {
          line.discount_amount = l.discount.value;
        } else {
          line.discount_percent = l.discount.value;
        }
      }
      return line;
    });
}
