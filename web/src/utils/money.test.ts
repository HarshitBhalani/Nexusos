import { describe, expect, it } from 'vitest';
import { cleanMoneyInput, formatMoney, MONEY_PATTERN } from './money';

describe('formatMoney', () => {
  it('groups digits the Indian way and pads to two decimals', () => {
    expect(formatMoney('1234567.5')).toBe('₹12,34,567.50');
    expect(formatMoney('0')).toBe('₹0.00');
    expect(formatMoney('120')).toBe('₹120.00');
  });

  it('keeps precision beyond two decimals without float rounding', () => {
    expect(formatMoney('0.1234')).toBe('₹0.1234');
    expect(formatMoney('99999999999999.9999')).toBe('₹9,99,99,99,99,99,999.9999');
    expect(formatMoney('10.1000')).toBe('₹10.10');
  });

  it('handles negatives, blanks and options', () => {
    expect(formatMoney('-2500')).toBe('-₹2,500.00');
    expect(formatMoney(null)).toBe('—');
    expect(formatMoney('5', { currency: false, minDecimals: 0 })).toBe('5');
  });
});

describe('money input', () => {
  it('validates the contract pattern', () => {
    expect(MONEY_PATTERN.test(cleanMoneyInput(' 1,20,000.50 '))).toBe(true);
    expect(MONEY_PATTERN.test('1.23456')).toBe(false);
    expect(MONEY_PATTERN.test('-1')).toBe(false);
  });
});

describe('canonicalDecimal', () => {
  it('compares decimal strings by value', async () => {
    const { canonicalDecimal } = await import('./money');
    expect(canonicalDecimal('50000')).toBe('50000');
    expect(canonicalDecimal('50000.00')).toBe('50000');
    expect(canonicalDecimal('050.10')).toBe('50.1');
    expect(canonicalDecimal('-0.00')).toBe('0');
    expect(canonicalDecimal('-12.50')).toBe('-12.5');
    expect(canonicalDecimal('0.05')).toBe('0.05');
    expect(canonicalDecimal('12a')).toBeNull();
  });
});
