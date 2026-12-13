import { Navigate } from 'react-router';
import { NoOrganisationPage } from '@/modules/tenant/pages/NoOrganisationPage';
import { homePathFor } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';

/** `/`: the active tenant's management dashboard, platform console (if admin with no org), or no-organisation page. */
export function HomeRedirect() {
  const user = useAuthStore((state) => state.user);
  const tenant = useAuthStore((state) => state.tenant);
  const memberships = useAuthStore((state) => state.memberships);
  if (tenant === null && memberships.length === 0) {
    if (user?.is_platform_admin) {
      return <Navigate to="/platform/tenants" replace />;
    }
    return <NoOrganisationPage />;
  }
  return <Navigate to={homePathFor({ tenant, memberships })} replace />;
}
