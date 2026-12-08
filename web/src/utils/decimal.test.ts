import { describe, expect, it } from 'vitest';
import { add, cmp, fromUnits, isDecimal, sub, toMoney2, toUnits } from './decimal';

describe('decimal', () => {
  it('parses and prints without floating-point error', () => {
    expect(add('0.1', '0.2')).toBe('0.3');
    expect(add('1,234.50', '0.05')).toBe('1234.55');
    expect(sub('100', '99.99')).toBe('0.01');
    expect(sub('5', '12.5')).toBe('-7.5');
    expect(add('99999999999999.9999', '0.0001')).toBe('100000000000000');
    expect(fromUnits(0n)).toBe('0');
  });

  it('rejects what is not a decimal', () => {
    expect(isDecimal('')).toBe(false);
    expect(isDecimal('.')).toBe(false);
    expect(isDecimal('1.23456')).toBe(false);
    expect(isDecimal('1e3')).toBe(false);
    expect(toUnits('.5')).toBe(5000n);
  });

  it('compares and rounds money', () => {
    expect(cmp('10.50', '10.5')).toBe(0);
    expect(cmp('-1', '0')).toBe(-1);
    expect(toMoney2('12.345')).toBe('12.35');
    expect(toMoney2('12.3449')).toBe('12.34');
    expect(toMoney2('-0.005')).toBe('-0.01');
    expect(toMoney2('7')).toBe('7.00');
  });
});
