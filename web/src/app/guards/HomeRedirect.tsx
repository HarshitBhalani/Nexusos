import { Navigate } from 'react-router';
import { NoOrganisationPage } from '@/modules/tenant/pages/NoOrganisationPage';
import { homePathFor } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';

/** `/`: the active tenant's management dashboard, or the no-organisation page. */
export function HomeRedirect() {
  const tenant = useAuthStore((state) => state.tenant);
  const memberships = useAuthStore((state) => state.memberships);
  if (tenant === null && memberships.length === 0) {
    return <NoOrganisationPage />;
  }
  return <Navigate to={homePathFor({ tenant, memberships })} replace />;
}
