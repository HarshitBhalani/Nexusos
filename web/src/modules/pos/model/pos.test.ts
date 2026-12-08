import { describe, expect, it } from 'vitest';
import { addItem, removeLine, toSaleLines, updateLine, validQty, type CartItem } from './cart';
import { settle } from './payments';

const TEA: CartItem = { variantId: 'v-tea', sku: 'TEA', name: 'Tea', unitCode: 'PCS', decimals: 0 };
const SUGAR: CartItem = {
  variantId: 'v-sug',
  sku: 'SUG',
  name: 'Sugar',
  unitCode: 'KG',
  decimals: 3,
};

describe('cart', () => {
  it('adds, merges repeat scans, edits and removes lines', () => {
    let cart = addItem([], TEA);
    cart = addItem(cart, TEA);
    cart = addItem(cart, SUGAR, '0.5');
    expect(cart.map((l) => [l.sku, l.qty])).toEqual([
      ['TEA', '2'],
      ['SUG', '0.5'],
    ]);
    cart = updateLine(cart, 'v-tea', { discount: { kind: 'percent', value: '10' } });
    cart = updateLine(cart, 'v-sug', { unitPrice: '42' });
    expect(toSaleLines(cart)).toEqual([
      { variant_id: 'v-tea', qty: '2', discount_percent: '10' },
      { variant_id: 'v-sug', qty: '0.5', unit_price: '42' },
    ]);
    expect(removeLine(cart, 'v-tea').map((l) => l.sku)).toEqual(['SUG']);
  });

  it('checks quantities against the unit and leaves invalid lines out of the quote', () => {
    expect(validQty('1.5', 0)).toBe(false);
    expect(validQty('1.000', 0)).toBe(true);
    expect(validQty('1.500', 0)).toBe(false);
    expect(validQty('0', 3)).toBe(false);
    expect(validQty('0.125', 3)).toBe(true);
    expect(toSaleLines(updateLine(addItem([], TEA), 'v-tea', { qty: '' }))).toEqual([]);
  });

  it('drops a zero discount', () => {
    const cart = updateLine(addItem([], TEA), 'v-tea', {
      discount: { kind: 'amount', value: '0' },
    });
    expect(toSaleLines(cart)).toEqual([{ variant_id: 'v-tea', qty: '1' }]);
  });
});

describe('settle', () => {
  it('gives change from cash and records what was tendered', () => {
    const s = settle('212', [{ modeId: 'cash', type: 'cash', amount: '500' }]);
    expect(s).toMatchObject({ paid: '500', remaining: '0', change: '288', error: null });
    expect(s.payments).toEqual([{ payment_mode_id: 'cash', amount: '212.00', tendered: '500.00' }]);
  });

  it('splits between UPI and cash', () => {
    const s = settle('1000', [
      { modeId: 'upi', type: 'upi', amount: '600', reference: ' UTR123 ' },
      { modeId: 'cash', type: 'cash', amount: '500' },
    ]);
    expect(s.change).toBe('100');
    expect(s.payments).toEqual([
      { payment_mode_id: 'upi', amount: '600.00', reference: 'UTR123' },
      { payment_mode_id: 'cash', amount: '400.00', tendered: '500.00' },
    ]);
  });

  it('reports what is still due, and refuses overpaying by card', () => {
    expect(settle('100', [{ modeId: 'cash', type: 'cash', amount: '40' }])).toMatchObject({
      remaining: '60',
      change: '0',
    });
    expect(settle('100', [{ modeId: 'card', type: 'card', amount: '120' }]).error).toMatch(
      /Only cash/,
    );
    expect(settle('100', [{ modeId: 'cash', type: 'cash', amount: 'abc' }]).error).not.toBeNull();
  });

  it('leaves out a cash entry used up entirely as change', () => {
    const s = settle('100', [
      { modeId: 'card', type: 'card', amount: '100' },
      { modeId: 'cash', type: 'cash', amount: '' },
    ]);
    expect(s.payments).toEqual([{ payment_mode_id: 'card', amount: '100.00' }]);
  });
});
