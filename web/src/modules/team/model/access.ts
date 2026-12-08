import type { MyPermissions } from '@/services/auth/schemas';
import type { Branch, Role } from '@/services/tenant/tenantApi';

/**
 * Whether the signed-in user may hand out `role`: they must hold every permission in it, and
 * only owners may give the owner role. Mirrors the server rule (which is what enforces it).
 */
export function canGrantRole(role: Role, me: MyPermissions | undefined): boolean {
  if (me === undefined) {
    return false;
  }
  if (me.is_owner) {
    return true;
  }
  return !role.is_owner && role.permissions.every((key) => me.permissions.includes(key));
}

/** "All branches", the branch names, or a count when names aren't visible. */
export function describeBranches(
  allBranches: boolean,
  branchIds: readonly string[],
  branches: readonly Branch[] | undefined,
): string {
  if (allBranches) {
    return 'All branches';
  }
  if (branchIds.length === 0) {
    return 'No branches';
  }
  if (branches === undefined) {
    return `${String(branchIds.length)} branch${branchIds.length === 1 ? '' : 'es'}`;
  }
  const byId = new Map(branches.map((branch) => [branch.id, branch.name]));
  return branchIds.map((id) => byId.get(id) ?? 'Archived branch').join(', ');
}

/** Form values shared by inviting and editing access. */
export interface AccessFormValues {
  role_ids: string[];
  all_branches: boolean;
  branch_ids?: string[];
}

export const ACCESS_FIELDS = ['role_ids', 'all_branches', 'branch_ids'] as const;
