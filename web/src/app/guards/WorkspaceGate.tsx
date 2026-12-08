import { Navigate, useLocation, useParams } from 'react-router';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { availableWorkspaces, isWorkspace, workspaceHomePath } from '@/constants/workspaces';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';
import { SetupInProgressPage } from '@/modules/onboarding';
import { AppShell } from '../layouts/AppShell';

const SETUP_PERMISSION = 'tenant.settings.manage';

/**
 * Route guard for /t/:tenantSlug/:workspace (inside TenantGate, so /me/permissions is loaded).
 * - While the business is being set up: people who can set it up land on the wizard from the
 *   dashboard, but may open other pages (the wizard links to them); everyone else waits.
 * - Workspaces the business hasn't turned on redirect to management.
 * The server enforces permissions on every request; this only shapes navigation.
 */
export function WorkspaceGate() {
  const { tenantSlug = '', workspace } = useParams();
  const { pathname } = useLocation();
  const { data } = useMyPermissions();

  if (data === undefined) {
    return <FullPageLoader label="Loading your workspace…" />;
  }
  if (data.tenant_status === 'onboarding') {
    if (!hasPermission(data, SETUP_PERMISSION)) {
      return <SetupInProgressPage />;
    }
    if (/\/dashboard\/?$/.test(pathname)) {
      return <Navigate to={`/t/${tenantSlug}/onboarding`} replace />;
    }
  }
  if (isWorkspace(workspace) && !availableWorkspaces(data.enabled_modules).includes(workspace)) {
    return <Navigate to={workspaceHomePath(tenantSlug, 'management')} replace />;
  }
  return <AppShell />;
}
