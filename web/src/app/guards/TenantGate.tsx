import { useEffect, useRef } from 'react';
import { Outlet, useParams } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { useMyPermissions } from '@/hooks/usePermission';
import { useSwitchTenant } from '@/hooks/useSwitchTenant';
import { NotFoundPage } from '@/modules/errors/pages/ErrorCodePage';
import { NoOrganisationPage } from '@/modules/tenant/pages/NoOrganisationPage';
import { useAuthStore } from '@/stores/authStore';
import { useSupportStore } from '@/stores/supportStore';

/** Loads /me/permissions for the active tenant before rendering the workspace. */
function PermissionsGate() {
  const permissions = useMyPermissions();
  if (permissions.isPending) {
    return <FullPageLoader label="Loading your workspace…" />;
  }
  if (permissions.isError) {
    return (
      <main>
        <ApiErrorState
          error={permissions.error}
          onRetry={() => {
            void permissions.refetch();
          }}
        />
      </main>
    );
  }
  return <Outlet />;
}

/** Makes the tenant named in the URL the active one (POST /auth/switch-tenant). */
function SwitchToTenant({ tenantId }: { tenantId: string }) {
  const switchTenant = useSwitchTenant();
  const requested = useRef<string | null>(null);
  const { mutate } = switchTenant;

  useEffect(() => {
    if (requested.current !== tenantId) {
      requested.current = tenantId;
      mutate(tenantId);
    }
  }, [tenantId, mutate]);

  if (switchTenant.isError) {
    return (
      <main>
        <ApiErrorState
          error={switchTenant.error}
          onRetry={() => {
            mutate(tenantId);
          }}
        />
      </main>
    );
  }
  return <FullPageLoader label="Switching organisation…" />;
}

/**
 * Route guard for /t/:tenantSlug.
 * - No memberships: explain that the user has no organisation (RequireTenant).
 * - Slug is the active tenant: load permissions and render.
 * - Slug is another of the user's tenants: switch to it.
 * - Slug is not one of the user's tenants: 404 (don't reveal whether it exists).
 */
export function TenantGate() {
  const { tenantSlug } = useParams();
  const activeTenant = useAuthStore((state) => state.tenant);
  const memberships = useAuthStore((state) => state.memberships);
  const support = useSupportStore((state) => state.active);

  if (support !== null && support.tenantSlug === tenantSlug) {
    return <PermissionsGate />;
  }
  if (memberships.length === 0) {
    return <NoOrganisationPage />;
  }
  if (activeTenant !== null && activeTenant.slug === tenantSlug) {
    return <PermissionsGate />;
  }
  const target = memberships.find((membership) => membership.tenant.slug === tenantSlug);
  if (target === undefined) {
    return <NotFoundPage />;
  }
  return <SwitchToTenant tenantId={target.tenant.id} />;
}
