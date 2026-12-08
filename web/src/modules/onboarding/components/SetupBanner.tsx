import { Alert, Button } from 'antd';
import { useNavigate } from 'react-router';
import { hasPermission, useMyPermissions } from '@/hooks/usePermission';

/**
 * Shown across the workspace while the business is still being set up, so people who left the
 * wizard to add products or customers can get back to it.
 */
export function SetupBanner({ tenantSlug }: { tenantSlug: string }) {
  const { data } = useMyPermissions();
  const navigate = useNavigate();
  if (data?.tenant_status !== 'onboarding' || !hasPermission(data, 'tenant.settings.manage')) {
    return null;
  }
  return (
    <Alert
      type="info"
      showIcon
      style={{ marginBottom: 16 }}
      title="Your business isn't live yet. Finish setting it up to launch it for your team."
      action={
        <Button
          size="small"
          type="primary"
          onClick={() => {
            void navigate(`/t/${tenantSlug}/onboarding`);
          }}
        >
          Continue setup
        </Button>
      }
    />
  );
}
