import type { Params } from 'react-router';

/** Metadata attached to routes via `handle`, used by breadcrumbs and the shell. */
export interface RouteHandle {
  breadcrumb?: string | ((params: Params) => string);
  /** True for routes rendered inside a workspace. */
  workspace?: boolean;
  /** Permission the page needs; mirrors the sidebar item (UI visibility only). */
  permission?: string | undefined;
}

export function isRouteHandle(value: unknown): value is RouteHandle {
  return typeof value === 'object' && value !== null;
}

export function breadcrumbLabel(handle: unknown, params: Params): string | undefined {
  if (!isRouteHandle(handle) || handle.breadcrumb === undefined) {
    return undefined;
  }
  return typeof handle.breadcrumb === 'function' ? handle.breadcrumb(params) : handle.breadcrumb;
}
