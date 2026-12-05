import { Select } from 'antd';
import { useNavigate } from 'react-router';
import { workspaceHomePath } from '@/constants/workspaces';
import { useWorkspaceParams } from '@/hooks/useWorkspaceParams';
import { useAuthStore } from '@/stores/authStore';

/**
 * Organisation switcher, shown only with two or more memberships.
 * It navigates to the chosen tenant's URL; TenantGate then calls POST /auth/switch-tenant and
 * clears the query cache. One code path serves this, deep links and browser back/forward, and
 * the URL never disagrees with the active tenant mid-switch.
 */
export function TenantSwitcher() {
  const navigate = useNavigate();
  const { workspace } = useWorkspaceParams();
  const tenant = useAuthStore((state) => state.tenant);
  const memberships = useAuthStore((state) => state.memberships);

  if (memberships.length < 2) {
    return null;
  }

  return (
    <Select<string>
      aria-label="Organisation"
      value={tenant?.id}
      style={{ minWidth: 160, maxWidth: 240 }}
      popupMatchSelectWidth={false}
      onChange={(tenantId) => {
        const target = memberships.find((membership) => membership.tenant.id === tenantId);
        if (target !== undefined && tenantId !== tenant?.id) {
          void navigate(workspaceHomePath(target.tenant.slug, workspace));
        }
      }}
      options={memberships.map((membership) => ({
        value: membership.tenant.id,
        label: membership.tenant.name,
      }))}
    />
  );
}
