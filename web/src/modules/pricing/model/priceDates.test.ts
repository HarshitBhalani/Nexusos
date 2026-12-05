import { describe, expect, it } from 'vitest';
import { describeRange, endFromLastDay, lastDayFromEnd, rangeState } from './priceDates';

describe('price date ranges', () => {
  it('converts between the inclusive last day and the exclusive end', () => {
    expect(endFromLastDay('2026-06-30')).toBe('2026-07-01');
    expect(endFromLastDay('2026-12-31')).toBe('2027-01-01');
    expect(endFromLastDay('2028-02-28')).toBe('2028-02-29');
    expect(endFromLastDay(undefined)).toBeNull();
    expect(endFromLastDay('')).toBeNull();
    expect(lastDayFromEnd('2026-03-01')).toBe('2026-02-28');
    expect(lastDayFromEnd(null)).toBeNull();
  });

  it('tells scheduled, current and ended ranges apart (the end day is not included)', () => {
    const today = '2026-12-05';
    expect(rangeState('2026-12-06', null, today)).toBe('scheduled');
    expect(rangeState('2026-12-05', null, today)).toBe('current');
    expect(rangeState('2026-01-01', '2026-12-06', today)).toBe('current');
    expect(rangeState('2026-01-01', '2026-12-05', today)).toBe('ended');
  });

  it('describes a range with its last day', () => {
    expect(describeRange('2026-04-01', null)).toBe('From 1 Apr 2026');
    expect(describeRange('2026-04-01', '2026-07-01')).toBe('1 Apr 2026 – 30 Jun 2026');
  });
});
