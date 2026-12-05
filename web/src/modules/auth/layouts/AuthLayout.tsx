import { Card, Flex, Typography } from 'antd';
import { Navigate, Outlet, useSearchParams } from 'react-router';
import { ThemeSwitcher } from '@/components/navigation/ThemeSwitcher';
import { homePathFor, safeNextPath } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';
import styles from './AuthLayout.module.css';

/**
 * Frame for the public auth pages. A signed-in user is sent on to `next` (if it is a safe
 * same-origin path) or to their home; this is also how pages leave after a successful sign-in.
 */
export function AuthLayout() {
  const [searchParams] = useSearchParams();
  const status = useAuthStore((state) => state.status);
  const tenant = useAuthStore((state) => state.tenant);
  const memberships = useAuthStore((state) => state.memberships);

  if (status === 'authenticated') {
    const target = safeNextPath(searchParams.get('next')) ?? homePathFor({ tenant, memberships });
    return <Navigate to={target} replace />;
  }

  return (
    <main className={styles.page}>
      <Flex justify="flex-end" className={styles.toolbar}>
        <ThemeSwitcher />
      </Flex>
      <div className={styles.column}>
        <Flex align="center" gap={10} className={styles.brand}>
          <img src="/favicon.svg" alt="" width={32} height={32} />
          <Typography.Text strong className={styles.brandName}>
            NexusOS
          </Typography.Text>
        </Flex>
        <Card className={styles.card}>
          <Outlet />
        </Card>
      </div>
    </main>
  );
}
