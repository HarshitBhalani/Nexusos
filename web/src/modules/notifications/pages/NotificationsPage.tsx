import { CheckOutlined, InboxOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Checkbox,
  Empty,
  Flex,
  Segmented,
  Skeleton,
  Space,
  Switch,
  Table,
  Tabs,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDateTime } from '@/utils/dates';
import {
  notificationsApi,
  notificationsKeys,
  SEVERITY_TONE,
  type NotificationItem,
  type NotificationPreference,
} from '../api/notificationsApi';

function InboxTab() {
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const queryClient = useQueryClient();

  const [scope, setScope] = useState<'active' | 'archived'>('active');
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [accumulated, setAccumulated] = useState<NotificationItem[]>([]);

  const params: Record<string, string> = {
    limit: '25',
    ...(scope === 'archived' ? { archived: 'true' } : {}),
    ...(unreadOnly && scope === 'active' ? { unread_only: 'true' } : {}),
    ...(cursor !== undefined ? { cursor } : {}),
  };

  const page = useQuery({
    queryKey: notificationsKeys.list(params),
    queryFn: () => notificationsApi.list(params),
  });

  const items = cursor === undefined ? (page.data?.items ?? []) : accumulated;

  const invalidate = async () => {
    setCursor(undefined);
    setAccumulated([]);
    await queryClient.invalidateQueries({ queryKey: notificationsKeys.all });
  };

  const markRead = useMutation({
    mutationFn: (id: string) => notificationsApi.markRead(id),
    onSuccess: invalidate,
    onError: (err) => void message.error(describeFormError(err)),
  });

  const archive = useMutation({
    mutationFn: (id: string) => notificationsApi.archive(id),
    onSuccess: invalidate,
    onError: (err) => void message.error(describeFormError(err)),
  });

  const markAll = useMutation({
    mutationFn: () => notificationsApi.markAllRead(),
    onSuccess: async () => {
      await invalidate();
      void message.success('All notifications marked read.');
    },
    onError: (err) => void message.error(describeFormError(err)),
  });

  if (page.isPending && items.length === 0) {
    return <Skeleton active paragraph={{ rows: 6 }} />;
  }
  if (page.isError) {
    return <ApiErrorState error={page.error} onRetry={() => void page.refetch()} />;
  }

  return (
    <Card>
      <Flex justify="space-between" align="center" wrap gap={12} style={{ marginBottom: 16 }}>
        <Space wrap>
          <Segmented<'active' | 'archived'>
            value={scope}
            onChange={(val) => {
              setScope(val);
              setCursor(undefined);
              setAccumulated([]);
            }}
            options={[
              { value: 'active', label: 'Inbox' },
              { value: 'archived', label: 'Archived' },
            ]}
          />
          {scope === 'active' && (
            <Checkbox
              checked={unreadOnly}
              onChange={(e) => {
                setUnreadOnly(e.target.checked);
                setCursor(undefined);
                setAccumulated([]);
              }}
            >
              Unread only
            </Checkbox>
          )}
        </Space>
        {scope === 'active' && (page.data?.meta.unread_count ?? 0) > 0 && (
          <Button
            icon={<CheckOutlined />}
            loading={markAll.isPending}
            onClick={() => {
              markAll.mutate();
            }}
          >
            Mark all read
          </Button>
        )}
      </Flex>

      {items.length === 0 ? (
        <Empty description="No notifications to show." />
      ) : (
        <Space orientation="vertical" size={10} style={{ width: '100%' }}>
          {items.map((n) => {
            const link =
              n.link !== undefined && n.link !== '' ? to(n.link.replace(/^\/+/, '')) : null;
            return (
              <Card
                key={n.id}
                size="small"
                style={{
                  opacity: n.read_at === null ? 1 : 0.78,
                  borderLeft: n.read_at === null ? '3px solid #1677ff' : undefined,
                }}
              >
                <Flex justify="space-between" align="start" gap={12} wrap>
                  <div>
                    <Space size={8}>
                      <NxStatusBadge label={n.severity} tone={SEVERITY_TONE[n.severity]} />
                      <Typography.Text strong>{n.title}</Typography.Text>
                      {n.read_at === null && <NxStatusBadge label="Unread" tone="info" />}
                    </Space>
                    {n.body !== '' && (
                      <Typography.Paragraph style={{ margin: '4px 0 2px' }}>
                        {n.body}
                      </Typography.Paragraph>
                    )}
                    <Space size={12}>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {formatDateTime(n.created_at)}
                      </Typography.Text>
                      {link !== null && (
                        <Link to={link} style={{ fontSize: 12 }}>
                          Open item →
                        </Link>
                      )}
                    </Space>
                  </div>
                  <Space>
                    {n.read_at === null && (
                      <Button
                        size="small"
                        icon={<CheckOutlined />}
                        loading={markRead.isPending}
                        onClick={() => {
                          markRead.mutate(n.id);
                        }}
                      >
                        Mark read
                      </Button>
                    )}
                    {n.archived_at === null && (
                      <Button
                        size="small"
                        icon={<InboxOutlined />}
                        loading={archive.isPending}
                        onClick={() => {
                          archive.mutate(n.id);
                        }}
                      >
                        Archive
                      </Button>
                    )}
                  </Space>
                </Flex>
              </Card>
            );
          })}
          {page.data?.meta.has_more === true && page.data.meta.next_cursor !== null && (
            <Flex justify="center" style={{ paddingTop: 8 }}>
              <Button
                loading={page.isFetching}
                onClick={() => {
                  const next = page.data?.meta.next_cursor ?? null;
                  if (next !== null) {
                    setAccumulated(items);
                    setCursor(next);
                  }
                }}
              >
                Load older
              </Button>
            </Flex>
          )}
        </Space>
      )}
    </Card>
  );
}

function PreferencesTab() {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const prefsQuery = useQuery({
    queryKey: notificationsKeys.preferences,
    queryFn: notificationsApi.preferences,
  });
  const [draft, setDraft] = useState<NotificationPreference[] | null>(null);

  const save = useMutation({
    mutationFn: (list: NotificationPreference[]) =>
      notificationsApi.updatePreferences(
        list.map((p) => ({
          event_type: p.event_type,
          in_app: p.in_app,
          push: p.push,
          email: p.email,
        })),
      ),
    onSuccess: (updated) => {
      setDraft(updated);
      queryClient.setQueryData(notificationsKeys.preferences, updated);
      void message.success('Notification preferences saved.');
    },
    onError: (err) => void message.error(describeFormError(err)),
  });

  if (prefsQuery.isPending) {
    return <Skeleton active paragraph={{ rows: 6 }} />;
  }
  if (prefsQuery.isError) {
    return <ApiErrorState error={prefsQuery.error} onRetry={() => void prefsQuery.refetch()} />;
  }

  const rows = draft ?? prefsQuery.data;

  const toggle = (eventType: string, key: 'in_app' | 'push' | 'email', val: boolean) => {
    setDraft(rows.map((r) => (r.event_type === eventType ? { ...r, [key]: val } : r)));
  };

  const columns: ColumnsType<NotificationPreference> = [
    {
      title: 'Event',
      render: (_v, p) => (
        <div>
          <Typography.Text strong>{p.label}</Typography.Text>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {p.description}
            </Typography.Text>
          </div>
        </div>
      ),
    },
    {
      title: 'In-app',
      align: 'center',
      render: (_v, p) => (
        <Switch
          aria-label={`${p.label} In-app`}
          checked={p.in_app}
          onChange={(v) => {
            toggle(p.event_type, 'in_app', v);
          }}
        />
      ),
    },
    {
      title: 'Push (FCM)',
      align: 'center',
      render: (_v, p) => (
        <Switch
          aria-label={`${p.label} Push`}
          checked={p.push}
          onChange={(v) => {
            toggle(p.event_type, 'push', v);
          }}
        />
      ),
    },
    {
      title: 'Email',
      align: 'center',
      render: (_v, p) => (
        <Switch
          aria-label={`${p.label} Email`}
          checked={p.email}
          onChange={(v) => {
            toggle(p.event_type, 'email', v);
          }}
        />
      ),
    },
  ];

  return (
    <Card
      extra={
        <Button
          type="primary"
          loading={save.isPending}
          onClick={() => {
            save.mutate(rows);
          }}
        >
          Save preferences
        </Button>
      }
      title="Delivery preferences"
    >
      <Table<NotificationPreference>
        rowKey={(p) => p.event_type}
        columns={columns}
        dataSource={rows}
        pagination={false}
      />
    </Card>
  );
}

export function NotificationsPage() {
  return (
    <>
      <NxPageHeader
        title="Notifications"
        description="Real-time alerts, inbox history and per-event delivery channels."
      />
      <Tabs
        defaultActiveKey="inbox"
        items={[
          { key: 'inbox', label: 'Inbox', children: <InboxTab /> },
          { key: 'preferences', label: 'Preferences', children: <PreferencesTab /> },
        ]}
      />
    </>
  );
}
