/**
 * List state lives in the URL (docs/03 "State split"): page, page size, sort, search and
 * filters, named exactly as the API names them, so a URL is deep-linkable, survives refresh
 * and back/forward, and doubles as the query a saved view stores.
 */

export const PAGE_SIZES = [10, 25, 50, 100] as const;
export const DEFAULT_PAGE_SIZE = 25;

export interface ListSpec {
  /** Filter parameter names, as the API names them (e.g. `status`, `category_id`). */
  filters: readonly string[];
  /** The server's default sort, e.g. `name`. */
  defaultSort: string;
}

export interface ListState {
  page: number;
  pageSize: number;
  sort: string;
  q: string;
  filters: Readonly<Record<string, string>>;
}

export interface ListPatch {
  page?: number;
  pageSize?: number;
  /** `null` goes back to the default sort. */
  sort?: string | null;
  q?: string;
  /** `undefined` or `''` removes a filter. */
  filters?: Readonly<Record<string, string | undefined>>;
}

const PAGE = 'page';
const PAGE_SIZE = 'page_size';
const SORT = 'sort';
const Q = 'q';

function knownKeys(spec: ListSpec): string[] {
  return [PAGE_SIZE, SORT, Q, ...spec.filters];
}

export function readListState(params: URLSearchParams, spec: ListSpec): ListState {
  const page = Number(params.get(PAGE));
  const pageSize = Number(params.get(PAGE_SIZE));
  const filters: Record<string, string> = {};
  for (const key of spec.filters) {
    const value = params.get(key);
    if (value !== null && value !== '') {
      filters[key] = value;
    }
  }
  return {
    page: Number.isInteger(page) && page > 0 ? page : 1,
    pageSize: (PAGE_SIZES as readonly number[]).includes(pageSize) ? pageSize : DEFAULT_PAGE_SIZE,
    sort: params.get(SORT) ?? spec.defaultSort,
    q: params.get(Q) ?? '',
    filters,
  };
}

/** Query parameters for the list endpoint. */
export function toApiParams(state: ListState): Record<string, string> {
  const params: Record<string, string> = {
    page: String(state.page),
    page_size: String(state.pageSize),
    sort: state.sort,
    ...state.filters,
  };
  if (state.q.trim() !== '') {
    params.q = state.q.trim();
  }
  return params;
}

function setOrDelete(params: URLSearchParams, key: string, value: string | undefined): void {
  if (value === undefined || value === '') {
    params.delete(key);
  } else {
    params.set(key, value);
  }
}

/** Applies a change to the URL. Anything but a page change goes back to page 1. */
export function applyListPatch(
  current: URLSearchParams,
  patch: ListPatch,
  spec: ListSpec,
): URLSearchParams {
  const next = new URLSearchParams(current);
  if (patch.pageSize !== undefined) {
    setOrDelete(
      next,
      PAGE_SIZE,
      patch.pageSize === DEFAULT_PAGE_SIZE ? undefined : String(patch.pageSize),
    );
  }
  if (patch.sort !== undefined) {
    setOrDelete(
      next,
      SORT,
      patch.sort === null || patch.sort === spec.defaultSort ? undefined : patch.sort,
    );
  }
  if (patch.q !== undefined) {
    setOrDelete(next, Q, patch.q);
  }
  for (const [key, value] of Object.entries(patch.filters ?? {})) {
    if (spec.filters.includes(key)) {
      setOrDelete(next, key, value);
    }
  }
  const page = patch.page ?? 1;
  setOrDelete(next, PAGE, page > 1 ? String(page) : undefined);
  return next;
}

/**
 * What a saved view keeps: the list's parameters except the page number, in a stable order
 * so two equal views compare equal.
 */
export function viewQuery(params: URLSearchParams, spec: ListSpec): string {
  const out = new URLSearchParams();
  for (const key of [...knownKeys(spec)].sort()) {
    const value = params.get(key);
    if (value !== null && value !== '') {
      out.set(key, value);
    }
  }
  return out.toString();
}

/** Replaces the list's parameters with a saved view's; unrelated parameters are kept. */
export function applyViewQuery(
  current: URLSearchParams,
  query: string,
  spec: ListSpec,
): URLSearchParams {
  const next = new URLSearchParams(current);
  const view = new URLSearchParams(query);
  next.delete(PAGE);
  for (const key of knownKeys(spec)) {
    setOrDelete(next, key, view.get(key) ?? undefined);
  }
  return next;
}

export function hasActiveFilters(state: ListState): boolean {
  return state.q.trim() !== '' || Object.keys(state.filters).length > 0;
}

export type SortOrder = 'ascend' | 'descend';

/** The order of `key` when it leads the sort, else null. */
export function sortOrderOf(sort: string, key: string): SortOrder | null {
  const first = sort.split(',')[0] ?? '';
  if (first === key) {
    return 'ascend';
  }
  return first === `-${key}` ? 'descend' : null;
}

/** The sort parameter for a column click; null clears it (back to the default). */
export function sortFor(key: string, order: SortOrder | null | undefined): string | null {
  if (order === 'ascend') {
    return key;
  }
  return order === 'descend' ? `-${key}` : null;
}

/** Comma-separated multi-value filters (`status=active,inactive`). */
export function splitFilter(value: string | undefined): string[] {
  return value === undefined || value === '' ? [] : value.split(',').filter((v) => v !== '');
}
