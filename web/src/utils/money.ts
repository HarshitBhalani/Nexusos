/**
 * Money is a decimal string end to end (docs/04 "Money & quantity"). These helpers format and
 * validate it without converting to a floating-point number.
 */

/** Matches the contract's Money: up to 14 integer digits and up to 4 decimals. */
export const MONEY_PATTERN = /^[0-9]{1,14}(\.[0-9]{1,4})?$/;

const grouping = new Intl.NumberFormat('en-IN');

/**
 * Formats a decimal string with Indian digit grouping, e.g. "1234567.5" → "₹12,34,567.50".
 * At least `minDecimals` decimals are shown; extra decimals are kept, never rounded away.
 */
export function formatMoney(
  value: string | null | undefined,
  { currency = true, minDecimals = 2 }: { currency?: boolean; minDecimals?: number } = {},
): string {
  if (value === null || value === undefined || value === '') {
    return '—';
  }
  const match = /^(-?)([0-9]+)(?:\.([0-9]+))?$/.exec(value.trim());
  if (match === null) {
    return value;
  }
  const [, sign = '', whole = '0', fraction = ''] = match;
  const decimals = fraction.replace(/0+$/, '').padEnd(minDecimals, '0');
  const grouped = grouping.format(BigInt(whole));
  const body = decimals === '' ? grouped : `${grouped}.${decimals}`;
  return `${sign}${currency ? '₹' : ''}${body}`;
}

/** Normalises user input for a Money field: trims, drops grouping commas. */
export function cleanMoneyInput(value: string): string {
  return value.trim().replace(/,/g, '');
}

/** Canonical form of a decimal string ("050.10" → "50.1", "-0.00" → "0"); null if not a decimal. */
export function canonicalDecimal(value: string): string | null {
  const match = /^(-?)0*([0-9]*?)(?:\.([0-9]*?)0*)?$/.exec(value.trim());
  if (match === null) {
    return null;
  }
  const [, sign = '', whole = '', fraction = ''] = match;
  const body = `${whole === '' ? '0' : whole}${fraction === '' ? '' : `.${fraction}`}`;
  return body === '0' ? '0' : `${sign}${body}`;
}
