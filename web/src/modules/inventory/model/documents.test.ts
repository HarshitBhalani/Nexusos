import { describe, expect, it } from 'vitest';
import { availableActions, qtyError } from './documents';

const A = { id: 'b-a', name: 'Andheri', code: 'AND' };
const B = { id: 'b-b', name: 'Bandra', code: 'BAN' };

describe('availableActions', () => {
  it('offers edit, post and delete on a single-branch draft', () => {
    expect(
      availableActions({ type: 'damage', status: 'draft', branch: A, to_branch: null }).map(
        (a) => a.action,
      ),
    ).toEqual(['edit', 'post', 'delete']);
  });

  it('dispatches a transfer draft from its own branch and receives it at the other', () => {
    expect(
      availableActions({ type: 'transfer', status: 'draft', branch: A, to_branch: B }).find(
        (a) => a.action === 'dispatch',
      ),
    ).toEqual({ action: 'dispatch', permission: 'inventory.document.post', branchId: 'b-a' });
    expect(
      availableActions({ type: 'transfer', status: 'in_transit', branch: A, to_branch: B }),
    ).toEqual([{ action: 'receive', permission: 'inventory.transfer.receive', branchId: 'b-b' }]);
  });

  it('lets the supplier answer a submitted request and the requester withdraw it', () => {
    expect(
      availableActions({ type: 'request', status: 'submitted', branch: A, to_branch: B }),
    ).toEqual([
      { action: 'fulfil', permission: 'inventory.document.post', branchId: 'b-b' },
      { action: 'reject', permission: 'inventory.document.post', branchId: 'b-b' },
      { action: 'cancel', permission: 'inventory.document.manage', branchId: 'b-a' },
    ]);
  });

  it('offers nothing on finished documents', () => {
    for (const status of ['posted', 'received', 'fulfilled', 'rejected', 'cancelled'] as const) {
      expect(availableActions({ type: 'request', status, branch: A, to_branch: B })).toEqual([]);
    }
  });
});

describe('qtyError', () => {
  it('accepts positive quantities within the unit decimals', () => {
    expect(qtyError('12', 0)).toBeNull();
    expect(qtyError('2.5', 3)).toBeNull();
    expect(qtyError('2.500', 1)).toBeNull();
  });

  it('explains what is wrong', () => {
    expect(qtyError('', 0)).toBe('Enter a quantity.');
    expect(qtyError('0', 2)).toBe('Enter a quantity above zero.');
    expect(qtyError('0.00', 2)).toBe('Enter a quantity above zero.');
    expect(qtyError('-1', 2)).toBe('Enter a number like 12 or 2.5.');
    expect(qtyError('1.5', 0)).toBe('This item is counted in whole units.');
    expect(qtyError('1.555', 2)).toBe('Use at most 2 decimals for this unit.');
  });
});
