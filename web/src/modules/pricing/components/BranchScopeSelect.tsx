import { useQuery } from '@tanstack/react-query';
import { Select } from 'antd';
import { usePermission } from '@/hooks/usePermission';
import { branchesQueryKey, tenantApi } from '@/services/tenant/tenantApi';
import { ALL_BRANCHES } from '../model/branchScope';

/**
 * One branch or all branches. Lists the branches the user can access; without
 * `org.branch.view` only "All branches" (and the current branch, when editing) can be chosen.
 */
export function BranchScopeSelect({
  value,
  onChange,
  current,
  id,
  disabled,
}: {
  value?: string;
  onChange?: (value: string) => void;
  /** The entry's branch when editing, so its name shows even if the list can't be loaded. */
  current?: { id: string; name: string } | null;
  id?: string;
  disabled?: boolean;
}) {
  const canList = usePermission('org.branch.view');
  const branches = useQuery({
    queryKey: branchesQueryKey,
    queryFn: tenantApi.branches,
    enabled: canList,
    staleTime: 60_000,
  });
  const listed = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const extra =
    current !== null && current !== undefined && !listed.some((o) => o.value === current.id)
      ? [{ value: current.id, label: current.name }]
      : [];
  return (
    <Select
      id={id}
      value={value ?? ALL_BRANCHES}
      onChange={onChange}
      disabled={disabled}
      loading={canList && branches.isPending}
      showSearch={{ optionFilterProp: 'label' }}
      options={[{ value: ALL_BRANCHES, label: 'All branches' }, ...listed, ...extra]}
    />
  );
}

/** Several branches; empty means all branches (price lists). */
export function BranchesSelect({
  value,
  onChange,
  current = [],
  id,
}: {
  value?: string[];
  onChange?: (value: string[]) => void;
  /** The list's branches, so their names show even if the branch list can't be loaded. */
  current?: readonly { id: string; name: string }[];
  id?: string;
}) {
  const canList = usePermission('org.branch.view');
  const branches = useQuery({
    queryKey: branchesQueryKey,
    queryFn: tenantApi.branches,
    enabled: canList,
    staleTime: 60_000,
  });
  const listed = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const extra = current
    .filter((c) => !listed.some((o) => o.value === c.id))
    .map((c) => ({ value: c.id, label: c.name }));
  return (
    <Select
      id={id}
      mode="multiple"
      allowClear
      value={value ?? []}
      onChange={onChange}
      loading={canList && branches.isPending}
      placeholder="All branches"
      showSearch={{ optionFilterProp: 'label' }}
      options={[...listed, ...extra]}
    />
  );
}
