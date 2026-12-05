import { LaptopOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Flex, Popconfirm, Skeleton, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { toApiError } from '@/services/api';
import { meApi } from '@/services/auth/authApi';
import type { Session } from '@/services/auth/schemas';
import { signOut } from '@/services/auth/session';
import { SettingsPageHeader } from '../components/SettingsPageHeader';

const sessionsQueryKey = ['me', 'sessions'] as const;

function deviceLabel(userAgent: string | null): string {
  if (userAgent === null || userAgent === '') {
    return 'Unknown device';
  }
  const browser = /Edg\//.test(userAgent)
    ? 'Edge'
    : /Chrome\//.test(userAgent)
      ? 'Chrome'
      : /Firefox\//.test(userAgent)
        ? 'Firefox'
        : /Safari\//.test(userAgent)
          ? 'Safari'
          : null;
  const os = /Windows/.test(userAgent)
    ? 'Windows'
    : /Android/.test(userAgent)
      ? 'Android'
      : /iPhone|iPad/.test(userAgent)
        ? 'iOS'
        : /Mac OS X/.test(userAgent)
          ? 'macOS'
          : /Linux/.test(userAgent)
            ? 'Linux'
            : null;
  if (browser === null && os === null) {
    return userAgent.slice(0, 60);
  }
  return [browser, os].filter((part) => part !== null).join(' on ');
}

const formatTime = (iso: string) => dayjs(iso).format('D MMM YYYY, HH:mm');

export function SessionsPage() {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const sessions = useQuery({ queryKey: sessionsQueryKey, queryFn: meApi.sessions });

  const revoke = useMutation({
    mutationFn: (session: Session) => meApi.revokeSession(session.id),
    onSuccess: async (_data, session) => {
      if (session.current) {
        // This device's session is gone: finish signing out locally.
        await signOut().catch(() => undefined);
        return;
      }
      void message.success('Session signed out.');
      await queryClient.invalidateQueries({ queryKey: sessionsQueryKey });
    },
    onError: (error) => {
      void message.error(toApiError(error).message);
    },
  });

  return (
    <>
      <SettingsPageHeader
        title="Sessions"
        description="Devices signed in to your account. Sign out any you don't recognise."
      />
      <Card>
        {sessions.isPending && <Skeleton active />}
        {sessions.isError && (
          <ApiErrorState
            error={sessions.error}
            compact
            showNavigation={false}
            onRetry={() => {
              void sessions.refetch();
            }}
          />
        )}
        {sessions.isSuccess && (
          <ul className="nx-plain-list" aria-label="Active sessions">
            {sessions.data.map((session) => (
              <li key={session.id}>
                <Flex justify="space-between" align="center" wrap gap={12}>
                  <Flex gap={12} align="flex-start">
                    <LaptopOutlined style={{ fontSize: 20, marginTop: 4 }} aria-hidden />
                    <div>
                      <Typography.Text strong>{deviceLabel(session.user_agent)}</Typography.Text>{' '}
                      {session.current && <Tag color="green">This device</Tag>}
                      <br />
                      <Typography.Text type="secondary">
                        {session.ip ?? 'Unknown IP'} · Last active{' '}
                        {formatTime(session.last_seen_at)} · Signed in{' '}
                        {formatTime(session.created_at)}
                      </Typography.Text>
                    </div>
                  </Flex>
                  <Popconfirm
                    title={session.current ? 'Sign out of this device?' : 'Sign out this session?'}
                    description={
                      session.current
                        ? 'You will be returned to the sign-in page.'
                        : 'That device will need to sign in again.'
                    }
                    okText="Sign out"
                    okButtonProps={{ danger: true }}
                    onConfirm={() => {
                      revoke.mutate(session);
                    }}
                  >
                    <Button danger loading={revoke.isPending && revoke.variables.id === session.id}>
                      Sign out
                    </Button>
                  </Popconfirm>
                </Flex>
              </li>
            ))}
          </ul>
        )}
      </Card>
    </>
  );
}
