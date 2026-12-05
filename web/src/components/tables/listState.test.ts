import { describe, expect, it } from 'vitest';
import {
  applyListPatch,
  applyViewQuery,
  hasActiveFilters,
  readListState,
  sortFor,
  sortOrderOf,
  splitFilter,
  toApiParams,
  viewQuery,
  type ListSpec,
} from './listState';

const spec: ListSpec = { filters: ['status', 'brand_id'], defaultSort: 'name' };
const url = (query: string) => new URLSearchParams(query);

describe('readListState', () => {
  it('uses defaults for missing or bad values', () => {
    expect(readListState(url('page=0&page_size=7&other=1'), spec)).toEqual({
      page: 1,
      pageSize: 25,
      sort: 'name',
      q: '',
      filters: {},
    });
  });

  it('reads page, size, sort, search and known filters only', () => {
    const state = readListState(
      url('page=3&page_size=50&sort=-updated_at&q=tea&status=active,inactive&brand_id=&x=1'),
      spec,
    );
    expect(state).toEqual({
      page: 3,
      pageSize: 50,
      sort: '-updated_at',
      q: 'tea',
      filters: { status: 'active,inactive' },
    });
    expect(toApiParams(state)).toEqual({
      page: '3',
      page_size: '50',
      sort: '-updated_at',
      q: 'tea',
      status: 'active,inactive',
    });
  });
});

describe('applyListPatch', () => {
  it('goes back to page 1 when anything but the page changes', () => {
    const next = applyListPatch(url('page=4&q=a&keep=1'), { q: 'b' }, spec);
    expect(next.toString()).toBe('q=b&keep=1');
  });

  it('keeps the URL short: defaults are removed', () => {
    const next = applyListPatch(
      url('sort=-name&page_size=50&status=active'),
      { sort: 'name', pageSize: 25, filters: { status: undefined, unknown: 'x' } },
      spec,
    );
    expect(next.toString()).toBe('');
  });

  it('sets the page', () => {
    expect(applyListPatch(url('q=a'), { page: 2 }, spec).toString()).toBe('q=a&page=2');
  });
});

describe('saved view queries', () => {
  it('drop the page, keep list parameters in a stable order', () => {
    expect(viewQuery(url('status=active&page=3&q=tea&sort=-name&other=1'), spec)).toBe(
      'q=tea&sort=-name&status=active',
    );
  });

  it('replace list parameters and keep unrelated ones', () => {
    const next = applyViewQuery(url('page=2&q=old&brand_id=b1&tab=x'), 'status=inactive', spec);
    expect(next.toString()).toBe('tab=x&status=inactive');
  });
});

describe('helpers', () => {
  it('maps sort parameters to column orders and back', () => {
    expect(sortOrderOf('-name,sku', 'name')).toBe('descend');
    expect(sortOrderOf('sku', 'name')).toBeNull();
    expect(sortFor('sku', 'ascend')).toBe('sku');
    expect(sortFor('sku', 'descend')).toBe('-sku');
    expect(sortFor('sku', null)).toBeNull();
  });

  it('detects active filters and splits multi-value filters', () => {
    expect(hasActiveFilters(readListState(url('sort=-name'), spec))).toBe(false);
    expect(hasActiveFilters(readListState(url('q=x'), spec))).toBe(true);
    expect(splitFilter('a,,b')).toEqual(['a', 'b']);
    expect(splitFilter(undefined)).toEqual([]);
  });
});
