import { useEffect } from 'react';
import type { ListController } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';

/** Keeps `branch_id` in the URL, defaulting to the user's first branch. */
export function useBranchParam(list: ListController): string | undefined {
  const branches = useMyBranches();
  const current = list.state.filters.branch_id;
  const first = branches.data?.[0]?.id;
  const { update } = list;
  useEffect(() => {
    if (current === undefined && first !== undefined) {
      update({ filters: { branch_id: first } }, { replace: true });
    }
  }, [current, first, update]);
  return current;
}
