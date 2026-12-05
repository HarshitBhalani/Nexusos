import { useCallback, useMemo } from 'react';
import { useSearchParams } from 'react-router';
import {
  applyListPatch,
  applyViewQuery,
  readListState,
  toApiParams,
  viewQuery,
  type ListPatch,
  type ListSpec,
  type ListState,
} from './listState';

export interface ListController {
  state: ListState;
  /** Parameters for the list endpoint (part of the query key). */
  apiParams: Record<string, string>;
  /** The current view as a saved-view query (no page number). */
  query: string;
  /** `replace` avoids a history entry per keystroke (search box). */
  update: (patch: ListPatch, options?: { replace?: boolean }) => void;
  applyView: (query: string) => void;
  reset: () => void;
}

/** List state bound to the URL search params. `spec` must be a stable (module-level) object. */
export function useListState(spec: ListSpec): ListController {
  const [params, setParams] = useSearchParams();
  const state = useMemo(() => readListState(params, spec), [params, spec]);
  const apiParams = useMemo(() => toApiParams(state), [state]);
  const query = useMemo(() => viewQuery(params, spec), [params, spec]);

  const update = useCallback(
    (patch: ListPatch, options?: { replace?: boolean }) => {
      setParams((prev) => applyListPatch(prev, patch, spec), { replace: options?.replace });
    },
    [setParams, spec],
  );
  const applyView = useCallback(
    (viewQueryString: string) => {
      setParams((prev) => applyViewQuery(prev, viewQueryString, spec));
    },
    [setParams, spec],
  );
  const reset = useCallback(() => {
    applyView('');
  }, [applyView]);

  return { state, apiParams, query, update, applyView, reset };
}
