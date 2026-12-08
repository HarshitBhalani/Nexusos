/**
 * Exact decimal arithmetic on strings (docs/04 "Money & quantity"). Values are held as BigInt
 * in units of 10^-SCALE, so adding, subtracting and comparing never lose a paisa. Results are
 * plain decimal strings ("12.5", "-3"); format them with formatMoney for display.
 */

const SCALE = 4;
const FACTOR = 10n ** BigInt(SCALE);

/** Parses "12", "-0.5", "1,234.50"; null when it isn't a number or has more than 4 decimals. */
export function toUnits(value: string): bigint | null {
  const match = /^(-?)([0-9]*)(?:\.([0-9]*))?$/.exec(value.trim().replace(/,/g, ''));
  if (match === null) {
    return null;
  }
  const [, sign = '', whole = '', fraction = ''] = match;
  if ((whole === '' && fraction === '') || fraction.length > SCALE) {
    return null;
  }
  const units =
    BigInt(whole === '' ? '0' : whole) * FACTOR + BigInt(fraction.padEnd(SCALE, '0') || '0');
  return sign === '-' ? -units : units;
}

/** The canonical decimal string of a unit count ("12.5", "0", "-3.25"). */
export function fromUnits(units: bigint): string {
  const negative = units < 0n;
  const abs = negative ? -units : units;
  const whole = abs / FACTOR;
  const fraction = (abs % FACTOR).toString().padStart(SCALE, '0').replace(/0+$/, '');
  const body = fraction === '' ? whole.toString() : `${whole.toString()}.${fraction}`;
  return negative && abs !== 0n ? `-${body}` : body;
}

function units(value: string): bigint {
  const u = toUnits(value);
  if (u === null) {
    throw new Error(`Not a decimal: ${value}`);
  }
  return u;
}

export function isDecimal(value: string): boolean {
  return toUnits(value) !== null;
}

export function add(...values: string[]): string {
  return fromUnits(values.reduce((sum, v) => sum + units(v), 0n));
}

export function sub(a: string, b: string): string {
  return fromUnits(units(a) - units(b));
}

/** -1, 0 or 1. */
export function cmp(a: string, b: string): number {
  const d = units(a) - units(b);
  return d < 0n ? -1 : d > 0n ? 1 : 0;
}

export function isZero(value: string): boolean {
  return units(value) === 0n;
}

export function isNegative(value: string): boolean {
  return units(value) < 0n;
}

export function max(a: string, b: string): string {
  return cmp(a, b) >= 0 ? a : b;
}

export function min(a: string, b: string): string {
  return cmp(a, b) <= 0 ? a : b;
}

/** Money with exactly two decimals ("12.50"), for amounts sent to the API. */
export function toMoney2(value: string): string {
  const u = units(value);
  const negative = u < 0n;
  const abs = negative ? -u : u;
  // Half away from zero at the second decimal.
  const step = FACTOR / 100n;
  const rounded = ((abs + step / 2n) / step) * step;
  const whole = rounded / FACTOR;
  const cents = ((rounded % FACTOR) / step).toString().padStart(2, '0');
  return `${negative && rounded !== 0n ? '-' : ''}${whole.toString()}.${cents}`;
}
