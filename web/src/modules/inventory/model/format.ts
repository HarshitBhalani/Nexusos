import { formatMoney } from '@/utils/money';
import type { VariantRef } from '../api/inventoryApi';

/** "12.5 KG"; quantities keep their decimals and never round. */
export function formatQty(value: string, unitCode?: string): string {
  const n = formatMoney(value, { currency: false, minDecimals: 0 });
  return unitCode === undefined ? n : `${n} ${unitCode}`;
}

/** A movement quantity with its sign: "+12 PCS", "−3 PCS". */
export function formatSignedQty(value: string, unitCode: string): string {
  return value.startsWith('-')
    ? `−${formatQty(value.slice(1), unitCode)}`
    : `+${formatQty(value, unitCode)}`;
}

/** "Masala Chai 250g" or "T-shirt — Red / M". */
export function itemName(v: Pick<VariantRef, 'name' | 'product_name'>): string {
  return v.name === '' ? v.product_name : `${v.product_name} — ${v.name}`;
}
