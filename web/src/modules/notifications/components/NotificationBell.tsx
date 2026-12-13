import { BellOutlined, CheckOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Badge, Button, Empty, Flex, Popover, Space, Spin, Typography } from 'antd';
import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { useAuthStore } from '@/stores/authStore';
import { formatDateTime } from '@/utils/dates';
import {
  consumeNotificationStream,
  notificationsApi,
  notificationsKeys,
  SEVERITY_TONE,
  type NotificationItem,
  type StreamEvent,
} from '../api/notificationsApi';

function toWorkspaceLink(to: (p: string) => string, raw: string | undefined): string | null {
  if (raw === undefined || raw === '') {
    return null;
  }
  return to(raw.replace(/^\/+/, ''));
}

function useNotificationStream(enabled: boolean) {
  const token = useAuthStore((s) => s.accessToken);
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { notification } = App.useApp();
  const lastIdRef = useRef<string>('');

  useEffect(() => {
    if (!enabled || token === null) {
      return;
    }
    let cancelled = false;
    let attempt = 0;
    let controller: AbortController | null = null;
    let timer: ReturnType<typeof setTimeout> | null = null;

    const connect = () => {
      if (cancelled) {
        return;
      }
      controller = new AbortController();
      void consumeNotificationStream({
        token,
        lastEventId: lastIdRef.current,
        signal: controller.signal,
        onEvent: (id: string, ev: StreamEvent) => {
          attempt = 0;
          lastIdRef.current = id;
          void queryClient.invalidateQueries({ queryKey: notificationsKeys.all });
          const dest = toWorkspaceLink(to, ev.link);
          notification[ev.severity]({
            title: ev.title,
            description: ev.body === '' ? undefined : ev.body,
            onClick:
              dest === null
                ? undefined
                : () => {
                    void navigate(dest);
                  },
          });
        },
      })
        .catch(() => undefined)
        .finally(() => {
          if (cancelled) {
            return;
          }
          const delay = Math.min(30_000, 1000 * 2 ** Math.min(attempt, 5));
          attempt += 1;
          timer = setTimeout(connect, delay);
        });
    };

    connect();
    return () => {
      cancelled = true;
      if (timer !== null) {
        clearTimeout(timer);
      }
      controller?.abort();
    };
  }, [enabled, token, queryClient, notification, navigate, to]);
}

export function NotificationBell({
  streamEnabled = import.meta.env.MODE !== 'test',
}: {
  streamEnabled?: boolean;
}) {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [open, setOpen] = useState(false);

  useNotificationStream(streamEnabled);

  const unread = useQuery({
    queryKey: notificationsKeys.unreadCount,
    queryFn: notificationsApi.unreadCount,
    retry: false,
    staleTime: 30_000,
  });

  const recent = useQuery({
    queryKey: notificationsKeys.list({ limit: '8', unread_only: 'true' }),
    queryFn: () => notificationsApi.list({ limit: '8', unread_only: 'true' }),
    enabled: open,
    retry: false,
  });

  const markRead = useMutation({
    mutationFn: (id: string) => notificationsApi.markRead(id),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: notificationsKeys.all });
    },
  });

  const markAll = useMutation({
    mutationFn: () => notificationsApi.markAllRead(),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: notificationsKeys.all });
    },
  });

  const count = unread.data?.count ?? 0;

  const content = (
    <div style={{ width: 340 }}>
      <Flex justify="space-between" align="center" style={{ marginBottom: 8 }}>
        <Typography.Text strong>Notifications</Typography.Text>
        <Space size={4}>
          {count > 0 && (
            <Button
              size="small"
              type="link"
              loading={markAll.isPending}
              onClick={() => {
                markAll.mutate();
              }}
            >
              Mark all read
            </Button>
          )}
          <Button
            size="small"
            type="link"
            onClick={() => {
              setOpen(false);
              void navigate(to('notifications'));
            }}
          >
            View all
          </Button>
        </Space>
      </Flex>

      {recent.isPending ? (
        <Flex justify="center" style={{ padding: 24 }}>
          <Spin size="small" />
        </Flex>
      ) : (recent.data?.items.length ?? 0) === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="All caught up." />
      ) : (
        <Space
          orientation="vertical"
          size={8}
          style={{ width: '100%', maxHeight: 360, overflowY: 'auto' }}
        >
          {(recent.data?.items ?? []).map((item: NotificationItem) => {
            const dest = toWorkspaceLink(to, item.link);
            return (
              <div
                key={item.id}
                style={{
                  padding: '8px 10px',
                  borderRadius: 6,
                  border: '1px solid rgba(140, 140, 140, 0.2)',
                }}
              >
                <Flex justify="space-between" align="start" gap={8}>
                  <div
                    style={{ flex: 1, cursor: dest === null ? 'default' : 'pointer' }}
                    onClick={() => {
                      markRead.mutate(item.id);
                      if (dest !== null) {
                        setOpen(false);
                        void navigate(dest);
                      }
                    }}
                  >
                    <Space size={6} style={{ marginBottom: 2 }}>
                      <NxStatusBadge label={item.severity} tone={SEVERITY_TONE[item.severity]} />
                      <Typography.Text strong>{item.title}</Typography.Text>
                    </Space>
                    {item.body !== '' && (
                      <div>
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          {item.body}
                        </Typography.Text>
                      </div>
                    )}
                    <div>
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                        {formatDateTime(item.created_at)}
                      </Typography.Text>
                    </div>
                  </div>
                  <Button
                    size="small"
                    type="text"
                    aria-label={`Mark ${item.title} read`}
                    icon={<CheckOutlined />}
                    onClick={() => {
                      markRead.mutate(item.id);
                    }}
                  />
                </Flex>
              </div>
            );
          })}
        </Space>
      )}
    </div>
  );

  return (
    <Popover
      open={open}
      onOpenChange={setOpen}
      trigger="click"
      placement="bottomRight"
      content={content}
    >
      <Badge count={count} size="small" overflowCount={99}>
        <Button type="text" aria-label="Notifications" icon={<BellOutlined />} />
      </Badge>
    </Popover>
  );
}
