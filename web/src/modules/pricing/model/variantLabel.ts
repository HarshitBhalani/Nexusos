import type { PricedVariant } from '../api/pricingApi';

/** "Masala Chai 250g" or "T-shirt — Red / M". */
export function variantLabel(v: PricedVariant): string {
  return v.name === '' ? v.product_name : `${v.product_name} — ${v.name}`;
}
