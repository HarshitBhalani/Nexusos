import type { FormInstance } from 'antd';
import { describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/services/api';
import { applyServerFieldErrors, fieldPath } from './formErrors';

describe('fieldPath', () => {
  it('splits server paths into form name paths', () => {
    expect(fieldPath('name')).toEqual(['name']);
    expect(fieldPath('variants[2].sku')).toEqual(['variants', 2, 'sku']);
    expect(fieldPath('a.b[0][1].c')).toEqual(['a', 'b', 0, 1, 'c']);
  });
});

describe('applyServerFieldErrors', () => {
  it('sets known fields (including list items) and returns the rest', () => {
    const setFields = vi.fn();
    const form = { setFields } as unknown as FormInstance;
    const error = new ApiError({
      kind: 'http',
      status: 422,
      code: 'VALIDATION_FAILED',
      message: 'Check the form.',
      details: {
        fields: {
          name: 'Enter a name.',
          'variants[1].sku': 'This SKU is already used.',
          'attributes.colour': 'Unknown attribute.',
        },
      },
    });

    const unknown = applyServerFieldErrors(form, error, ['name', 'variants[].sku']);

    expect(setFields).toHaveBeenCalledWith([
      { name: ['name'], errors: ['Enter a name.'] },
      { name: ['variants', 1, 'sku'], errors: ['This SKU is already used.'] },
    ]);
    expect(unknown).toEqual(['Unknown attribute.']);
  });

  it('ignores errors that are not API errors', () => {
    const setFields = vi.fn();
    expect(
      applyServerFieldErrors({ setFields } as unknown as FormInstance, new Error('x'), ['name']),
    ).toEqual([]);
    expect(setFields).not.toHaveBeenCalled();
  });
});
