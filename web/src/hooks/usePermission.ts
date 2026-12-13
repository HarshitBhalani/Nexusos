import { useQuery } from '@tanstack/react-query';
import { meApi } from '@/services/auth/authApi';
import type { MyPermissions } from '@/services/auth/schemas';
import { useAuthStore } from '@/stores/authStore';
import { useSupportStore } from '@/stores/supportStore';

export const permissionsQueryKey = (tenantId: string | undefined, grantId?: string) =>
  ['me', 'permissions', tenantId ?? 'none', grantId ?? 'member'] as const;

/** GET /me/permissions for the active tenant. Disabled until a tenant is active. */
export function useMyPermissions() {
  const tenantId = useAuthStore((state) => state.tenant?.id);
  const support = useSupportStore((state) => state.active);
  const effectiveTenantId = support?.tenantId ?? tenantId;
  return useQuery({
    queryKey: permissionsQueryKey(effectiveTenantId, support?.grantId),
    queryFn: meApi.permissions,
    enabled: effectiveTenantId !== undefined,
    staleTime: 5 * 60_000,
  });
}

/** Whether a permission set grants `key`. Owners hold every permission. */
export function hasPermission(permissions: MyPermissions | undefined, key: string): boolean {
  if (permissions === undefined) {
    return false;
  }
  return permissions.is_owner || permissions.permissions.includes(key);
}

/**
 * True when the user holds `key` in the active tenant.
 * For showing and hiding UI only: the server checks every request.
 */
export function usePermission(key: string | undefined): boolean {
  const { data } = useMyPermissions();
  return key === undefined || hasPermission(data, key);
}

/** Whether a permission set grants `key` in one branch (all-branch members hold it everywhere). */
export function hasPermissionIn(
  permissions: MyPermissions | undefined,
  key: string,
  branchId: string,
): boolean {
  if (!hasPermission(permissions, key)) {
    return false;
  }
  return (
    permissions?.is_owner === true ||
    permissions?.all_branches === true ||
    (permissions?.branch_ids ?? []).includes(branchId)
  );
}

/** `can(key, branchId)` for the active tenant. UI only: the server checks every request. */
export function usePermissionIn(): (key: string, branchId: string) => boolean {
  const { data } = useMyPermissions();
  return (key, branchId) => hasPermissionIn(data, key, branchId);
}
