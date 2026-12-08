import { useQuery } from '@tanstack/react-query';
import { meApi } from '@/services/auth/authApi';
import { useAuthStore } from '@/stores/authStore';

export const myBranchesQueryKey = (tenantId: string | undefined, every = false) =>
  ['me', 'branches', tenantId ?? 'none', every] as const;

/**
 * GET /me/branches: active branches the user may work in, default first. `every` lists all
 * active branches of the business (to name a transfer's destination), marking access.
 */
export function useMyBranches(every = false) {
  const tenantId = useAuthStore((state) => state.tenant?.id);
  return useQuery({
    queryKey: myBranchesQueryKey(tenantId, every),
    queryFn: () => meApi.branches(every),
    enabled: tenantId !== undefined,
    staleTime: 5 * 60_000,
  });
}
