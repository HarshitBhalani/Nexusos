import { describe, expect, it } from 'vitest';
import { gstinStateCode } from './gstin';

describe('gstinStateCode', () => {
  it('accepts the vectors the server accepts', () => {
    expect(gstinStateCode('27AAPFU0939F1ZV')).toBe('27');
    expect(gstinStateCode('29AAGCB7383J1Z4')).toBe('29');
  });

  it('rejects what the server rejects', () => {
    for (const bad of [
      '27AAPFU0939F1ZW',
      '27aapfu0939f1zv',
      '99AAPFU0939F1ZV',
      '27AAPFU0939F1Z',
      '',
    ]) {
      expect(gstinStateCode(bad)).toBeNull();
    }
  });
});
