import { describe, expect, it } from 'vitest';
import { isDecimal } from '@/utils/decimal';
import { allocatedTotal, allocateOldestFirst, customerOf, isOverdue } from './labels';

describe('allocateOldestFirst', () => {
  const invoices = [
    { id: 'a', amount_due: '300.00' },
    { id: 'b', amount_due: '0.00' },
    { id: 'c', amount_due: '250.50' },
    { id: 'd', amount_due: '100.00' },
  ];

  it('fills the oldest invoices first and never more than is due', () => {
    expect(allocateOldestFirst('400', invoices)).toEqual({ a: '300.00', c: '100' });
  });

  it('stops when the money runs out and leaves the rest untouched', () => {
    expect(allocateOldestFirst('300', invoices)).toEqual({ a: '300' });
  });

  it('covers everything when the amount exceeds the total due', () => {
    expect(allocateOldestFirst('1000', invoices)).toEqual({
      a: '300.00',
      c: '250.50',
      d: '100.00',
    });
  });

  it('allocates nothing for zero', () => {
    expect(allocateOldestFirst('0', invoices)).toEqual({});
  });
});

describe('allocatedTotal', () => {
  it('adds valid amounts and ignores blanks and junk', () => {
    expect(
      allocatedTotal({ a: '100.50', b: ' 49.50 ', c: '', d: 'abc', e: undefined }, isDecimal),
    ).toBe('150');
  });
});

describe('isOverdue', () => {
  const base = { status: 'finalised', amount_due: '10.00', due_date: '2026-12-01' };
  it('is overdue only when issued, money is due and the date has passed', () => {
    expect(isOverdue(base, '2026-12-02')).toBe(true);
    expect(isOverdue(base, '2026-12-01')).toBe(false);
    expect(isOverdue({ ...base, amount_due: '0.00' }, '2026-12-09')).toBe(false);
    expect(isOverdue({ ...base, status: 'draft' }, '2026-12-09')).toBe(false);
    expect(isOverdue({ ...base, due_date: null }, '2026-12-09')).toBe(false);
  });
});

describe('customerOf', () => {
  it('prefers the account, then the typed name, then walk-in', () => {
    expect(customerOf({ customer: { name: 'Sharma Stores' }, customer_name: 'x' })).toBe(
      'Sharma Stores',
    );
    expect(customerOf({ customer: null, customer_name: 'Ravi' })).toBe('Ravi');
    expect(customerOf({ customer: null, customer_name: '' })).toBe('Walk-in');
  });
});
