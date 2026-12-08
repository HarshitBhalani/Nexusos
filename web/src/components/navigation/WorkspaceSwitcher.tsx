import { Select } from 'antd';
import { useNavigate } from 'react-router';
import {
  availableWorkspaces,
  WORKSPACE_INFO,
  workspaceHomePath,
  type Workspace,
} from '@/constants/workspaces';
import { useMyPermissions } from '@/hooks/usePermission';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';

/** Switches workspace by navigating, so browser back/forward and deep links work. */
export function WorkspaceSwitcher() {
  const navigate = useNavigate();
  const { tenantSlug, workspace } = useWorkspaceParams();
  const { data } = useMyPermissions();
  const workspaces = availableWorkspaces(data?.enabled_modules ?? []);

  return (
    <Select<Workspace>
      aria-label="Workspace"
      value={workspace}
      style={{ minWidth: 140 }}
      onChange={(next) => {
        void navigate(workspaceHomePath(tenantSlug, next));
      }}
      options={workspaces.map((key) => ({ value: key, label: WORKSPACE_INFO[key].label }))}
    />
  );
}
