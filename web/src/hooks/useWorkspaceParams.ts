import { useParams } from 'react-router';
import { isWorkspace, type Workspace } from '@/constants/workspaces';

export interface WorkspaceParams {
  tenantSlug: string;
  workspace: Workspace;
}

/** Tenant slug and workspace from the URL. Routes using this are guarded by TenantGate and requireWorkspace. */
export function useWorkspaceParams(): WorkspaceParams {
  const params = useParams();
  const workspace = isWorkspace(params.workspace) ? params.workspace : 'management';
  return { tenantSlug: params.tenantSlug ?? '', workspace };
}

/** Builds absolute links inside the current tenant and workspace, e.g. `catalog/products/1`. */
export function useWorkspacePath(): (path: string) => string {
  const { tenantSlug, workspace } = useWorkspaceParams();
  return (path: string) =>
    `/t/${encodeURIComponent(tenantSlug)}/${workspace}/${path.replace(/^\//, '')}`;
}
