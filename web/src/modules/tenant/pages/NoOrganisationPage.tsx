import { TeamOutlined } from '@ant-design/icons';
import { Button, Result, Typography } from 'antd';
import { useState } from 'react';
import { signOut } from '@/services/auth/session';
import { useAuthStore } from '@/stores/authStore';
import styles from '../../errors/pages/ErrorPages.module.css';

/**
 * Shown when the signed-in user belongs to no organisation (e.g. their access was removed).
 * There is nothing to do in NexusOS without one, so the only action is signing out.
 */
export function NoOrganisationPage() {
  const email = useAuthStore((state) => state.user?.email);
  const [signingOut, setSigningOut] = useState(false);

  return (
    <main className={styles.page}>
      <Result
        icon={<TeamOutlined />}
        title="You're not part of an organisation yet"
        subTitle={
          <>
            <Typography.Paragraph type="secondary">
              {email === undefined ? 'Your account' : <strong>{email}</strong>} is signed in but
              doesn&apos;t belong to any organisation in NexusOS.
            </Typography.Paragraph>
            <Typography.Paragraph type="secondary">
              Ask the owner or an administrator of your business to add you. Once they do, sign in
              again to see it here.
            </Typography.Paragraph>
          </>
        }
        extra={
          <Button
            loading={signingOut}
            onClick={() => {
              setSigningOut(true);
              signOut().catch(() => undefined);
            }}
          >
            Sign out
          </Button>
        }
      />
    </main>
  );
}
