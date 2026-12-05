import { Navigate, Outlet, useLocation } from 'react-router';
import { PreferencesSync } from '@/app/providers/PreferencesSync';
import { loginPathWithNext } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';

/**
 * Protected routes. Signed-out users go to /login?next=<this page>, unless they signed out
 * themselves (then plain /login, so the next person doesn't land on the previous user's page).
 */
export function RequireAuth() {
  const location = useLocation();
  const status = useAuthStore((state) => state.status);
  const reason = useAuthStore((state) => state.signOutReason);

  if (status !== 'authenticated') {
    const target =
      reason === 'user'
        ? '/login'
        : loginPathWithNext(`${location.pathname}${location.search}${location.hash}`);
    return <Navigate to={target} replace />;
  }

  return (
    <>
      <PreferencesSync />
      <Outlet />
    </>
  );
}
