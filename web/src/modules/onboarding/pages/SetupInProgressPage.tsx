import { ToolOutlined } from '@ant-design/icons';
import { Button, Flex, Result, Typography } from 'antd';
import { useState } from 'react';
import { TenantSwitcher } from '@/components/navigation/TenantSwitcher';
import { signOut } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';
import styles from '../../errors/pages/ErrorPages.module.css';

/** For members without setup access while the business is still being set up. */
export function SetupInProgressPage() {
  const tenantName = useAuthStore((state) => state.tenant?.name);
  const memberships = useAuthStore((state) => state.memberships);
  const [signingOut, setSigningOut] = useState(false);

  return (
    <main className={styles.page} id="main-content">
      <Result
        icon={<ToolOutlined />}
        title={`${tenantName ?? 'This business'} is being set up`}
        subTitle={
          <Typography.Paragraph type="secondary">
            The owner or an admin is still setting things up. You&apos;ll be able to start once they
            launch the business; refresh this page later.
            {memberships.length > 1 && ' Meanwhile you can switch to another of your businesses.'}
          </Typography.Paragraph>
        }
        extra={
          <Flex justify="center" gap={12} wrap>
            {memberships.length > 1 && <TenantSwitcher />}
            <Button
              loading={signingOut}
              onClick={() => {
                setSigningOut(true);
                signOut().catch(() => undefined);
              }}
            >
              Sign out
            </Button>
          </Flex>
        }
      />
    </main>
  );
}
