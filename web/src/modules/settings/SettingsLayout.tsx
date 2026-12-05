import { Navigate, Outlet, useLocation, useParams } from 'react-router';

/** Settings live in the management workspace; the same path in another workspace redirects. */
export function SettingsLayout() {
  const { tenantSlug, workspace } = useParams();
  const { pathname } = useLocation();
  if (tenantSlug !== undefined && workspace !== undefined && workspace !== 'management') {
    const prefix = `/t/${tenantSlug}/${workspace}/`;
    const rest = pathname.startsWith(prefix) ? pathname.slice(prefix.length) : 'settings';
    return <Navigate to={`/t/${tenantSlug}/management/${rest}`} replace />;
  }
  return <Outlet />;
}
