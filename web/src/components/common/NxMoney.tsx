import { formatMoney } from '@/utils/money';

/** Money as tabular numerals; the value stays a decimal string. */
export function NxMoney({ value }: { value: string | null | undefined }) {
  return <span className="nx-numeric">{formatMoney(value)}</span>;
}
