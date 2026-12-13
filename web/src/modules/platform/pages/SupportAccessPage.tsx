import { CheckOutlined, CloseOutlined, StopOutlined } from '@ant-design/icons';
import { App, Button, Flex, Form, Input, InputNumber, Modal, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import type { ListSpec } from '@/components/tables/listState';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { usePermission } from '@/hooks/usePermission';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import {
  useDecideSupportGrant,
  useTenantSupportGrants,
  type SupportGrant,
} from '../api/platformApi';

const GRANT_LIST_SPEC: ListSpec = { defaultSort: '-requested_at', filters: ['status'] };

const STATUS_COLORS: Readonly<Record<SupportGrant['effective_status'], string>> = {
  requested: 'gold',
  approved: 'green',
  rejected: 'default',
  revoked: 'red',
  expired: 'default',
};

const STATUS_OPTIONS = [
  { label: 'Requested', value: 'requested' },
  { label: 'Approved', value: 'approved' },
  { label: 'Rejected', value: 'rejected' },
  { label: 'Revoked', value: 'revoked' },
];

type DecisionState = {
  action: 'approve' | 'reject' | 'revoke';
  grant: SupportGrant;
} | null;

export function SupportAccessPage() {
  const { message } = App.useApp();
  const canManage = usePermission('tenant.settings.manage');
  const list = useListState(GRANT_LIST_SPEC);
  const query = useTenantSupportGrants(list.apiParams);
  const decide = useDecideSupportGrant();
  const [decision, setDecision] = useState<DecisionState>(null);
  const [form] = Form.useForm<{ note?: string; duration_hours?: number }>();

  const columns: readonly NxColumn<SupportGrant>[] = [
    {
      key: 'platform_user',
      title: 'Support operator',
      hideable: false,
      width: 220,
      render: (row) => (
        <div>
          <Typography.Text strong>{row.platform_user_name}</Typography.Text>
          <div>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {row.platform_user_email}
            </Typography.Text>
          </div>
        </div>
      ),
    },
    {
      key: 'scope',
      title: 'Scope',
      width: 100,
      render: (row) => (
        <Tag color={row.scope === 'write' ? 'orange' : 'blue'}>{row.scope.toUpperCase()}</Tag>
      ),
    },
    {
      key: 'duration_hours',
      title: 'Window',
      width: 100,
      render: (row) => `${row.duration_hours}h`,
    },
    {
      key: 'effective_status',
      title: 'Status',
      sortKey: 'status',
      width: 120,
      render: (row) => (
        <Tag color={STATUS_COLORS[row.effective_status]}>{row.effective_status}</Tag>
      ),
    },
    {
      key: 'reason',
      title: 'Reason',
      render: (row) => row.reason,
    },
    {
      key: 'expires_at',
      title: 'Expires',
      sortKey: 'expires_at',
      width: 180,
      render: (row) => (row.expires_at ? new Date(row.expires_at).toLocaleString() : '—'),
    },
    {
      key: 'actions',
      title: 'Actions',
      hideable: false,
      width: 200,
      align: 'right',
      render: (row) => {
        if (!canManage) {
          return '—';
        }
        return (
          <Space size={4}>
            {row.effective_status === 'requested' && (
              <>
                <Button
                  size="small"
                  type="primary"
                  icon={<CheckOutlined />}
                  onClick={() => {
                    form.setFieldsValue({ note: '', duration_hours: row.duration_hours });
                    setDecision({ action: 'approve', grant: row });
                  }}
                >
                  Approve
                </Button>
                <Button
                  size="small"
                  danger
                  icon={<CloseOutlined />}
                  onClick={() => {
                    form.setFieldsValue({ note: '' });
                    setDecision({ action: 'reject', grant: row });
                  }}
                >
                  Reject
                </Button>
              </>
            )}
            {row.effective_status === 'approved' && (
              <Button
                size="small"
                danger
                icon={<StopOutlined />}
                onClick={() => {
                  form.setFieldsValue({ note: '' });
                  setDecision({ action: 'revoke', grant: row });
                }}
              >
                Revoke
              </Button>
            )}
          </Space>
        );
      },
    },
  ];

  const handleDecision = (values: { note?: string; duration_hours?: number }) => {
    if (decision === null) {
      return;
    }
    void decide
      .mutateAsync({
        action: decision.action,
        id: decision.grant.id,
        note: values.note?.trim() || undefined,
        duration_hours: decision.action === 'approve' ? values.duration_hours : undefined,
        version: decision.grant.version,
      })
      .then(() => {
        void message.success(
          decision.action === 'approve'
            ? 'Support access approved.'
            : decision.action === 'reject'
              ? 'Support request rejected.'
              : 'Support grant revoked immediately.',
        );
        setDecision(null);
      });
  };

  return (
    <div>
      <SettingsPageHeader
        title="Support access"
        description="Platform support engineers can only inspect your business data with an active, approved, time-boxed grant (max 24 hours)."
      />

      <NxDataTable
        tableKey="tenant.support_access"
        columns={columns}
        rowKey={(row) => row.id}
        list={list}
        page={query.data}
        loading={query.isPending}
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
        searchPlaceholder="Search support requests…"
        filters={
          <FilterSelect
            name="status"
            list={list}
            label="Status"
            options={STATUS_OPTIONS}
            multiple
            width={160}
          />
        }
      />

      <Modal
        open={decision !== null}
        title={
          decision === null
            ? ''
            : decision.action === 'approve'
              ? 'Approve support access'
              : decision.action === 'reject'
                ? 'Reject support request'
                : 'Revoke support access'
        }
        okText={
          decision?.action === 'approve'
            ? 'Approve grant'
            : decision?.action === 'reject'
              ? 'Reject request'
              : 'Revoke immediately'
        }
        okButtonProps={{ danger: decision?.action !== 'approve', loading: decide.isPending }}
        onOk={() => {
          form.submit();
        }}
        onCancel={() => {
          setDecision(null);
        }}
        destroyOnHidden
      >
        {decision !== null && (
          <Flex vertical gap={12}>
            <Typography.Paragraph style={{ marginBottom: 0 }}>
              Operator:{' '}
              <Typography.Text strong>{decision.grant.platform_user_name}</Typography.Text> (
              {decision.grant.scope.toUpperCase()})
            </Typography.Paragraph>
            <Form form={form} layout="vertical" onFinish={handleDecision}>
              {decision.action === 'approve' && (
                <Form.Item
                  name="duration_hours"
                  label={`Approved duration (1–${decision.grant.duration_hours} hours)`}
                  rules={[{ required: true, message: 'Enter duration in hours.' }]}
                >
                  <InputNumber
                    min={1}
                    max={decision.grant.duration_hours}
                    style={{ width: '100%' }}
                  />
                </Form.Item>
              )}
              <Form.Item name="note" label="Note (optional)">
                <Input.TextArea rows={3} maxLength={500} placeholder="Ticket or approval note" />
              </Form.Item>
            </Form>
          </Flex>
        )}
      </Modal>
    </div>
  );
}
