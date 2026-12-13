import { AuditOutlined, LoginOutlined, PlusOutlined } from '@ant-design/icons';
import { useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Drawer,
  Flex,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
} from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { PAGE_SIZES, type ListSpec } from '@/components/tables/listState';
import { FilterSelect, NxFilterBar } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { useSupportStore } from '@/stores/supportStore';
import {
  ACTOR_TYPE_COLOR,
  usePlatformSupportGrants,
  usePlatformTenantAuditLogs,
  usePlatformTenants,
  useRequestSupportAccess,
  type AuditLogEntry,
  type SupportGrant,
} from '../api/platformApi';
import { AuditDiffDrawer } from '../components/AuditDiffDrawer';

const PLATFORM_GRANT_SPEC: ListSpec = { defaultSort: '-requested_at', filters: ['status'] };

const STATUS_OPTIONS = [
  { label: 'Requested', value: 'requested' },
  { label: 'Approved', value: 'approved' },
  { label: 'Rejected', value: 'rejected' },
  { label: 'Revoked', value: 'revoked' },
];

const GRANT_STATUS_COLORS: Readonly<Record<SupportGrant['effective_status'], string>> = {
  requested: 'gold',
  approved: 'green',
  rejected: 'default',
  revoked: 'red',
  expired: 'default',
};

export function PlatformSupportAccessPage() {
  const { message } = App.useApp();
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const enterSupport = useSupportStore((s) => s.enterSupport);

  const list = useListState(PLATFORM_GRANT_SPEC);
  const query = usePlatformSupportGrants(list.apiParams);
  const tenantsQuery = usePlatformTenants({ page: '1', page_size: '50' });
  const reqSupport = useRequestSupportAccess();

  const [requestOpen, setRequestOpen] = useState(false);
  const [auditGrant, setAuditGrant] = useState<SupportGrant | null>(null);
  const [selectedDiff, setSelectedDiff] = useState<AuditLogEntry | null>(null);
  const [form] = Form.useForm<{
    tenant_id: string;
    scope: 'read' | 'write';
    duration_hours: number;
    reason: string;
  }>();

  const tenantAuditQuery = usePlatformTenantAuditLogs(
    auditGrant?.tenant_id,
    { page: '1', page_size: '25' },
    auditGrant !== null,
  );

  if (query.isError) {
    return (
      <ApiErrorState
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
      />
    );
  }

  return (
    <Flex vertical gap={16}>
      <SettingsPageHeader
        title="Support access grants"
        description="Decision A13: Time-boxed (max 24h) support requests require tenant owner approval before inspecting tenant data."
        actions={
          <Button
            type="primary"
            icon={<PlusOutlined />}
            onClick={() => {
              form.setFieldsValue({ scope: 'read', duration_hours: 4, reason: '' });
              setRequestOpen(true);
            }}
          >
            Request support access
          </Button>
        }
      />

      <NxFilterBar list={list} searchPlaceholder="Search tenant name or justification…">
        <FilterSelect
          name="status"
          list={list}
          label="Status"
          options={STATUS_OPTIONS}
          multiple
          width={180}
        />
      </NxFilterBar>

      <Table<SupportGrant>
        rowKey={(row) => row.id}
        loading={query.isPending}
        dataSource={query.data?.items ?? []}
        pagination={{
          current: query.data?.meta.page ?? list.state.page,
          pageSize: query.data?.meta.page_size ?? list.state.pageSize,
          total: query.data?.meta.total ?? 0,
          showSizeChanger: true,
          pageSizeOptions: [...PAGE_SIZES],
          onChange: (page, pageSize) => {
            list.update({ page, pageSize });
          },
        }}
        columns={[
          {
            title: 'Tenant',
            key: 'tenant',
            render: (_, row) => (
              <div>
                <Typography.Text strong>{row.tenant_name}</Typography.Text>
                <div>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {row.tenant_slug}
                  </Typography.Text>
                </div>
              </div>
            ),
          },
          {
            title: 'Scope',
            dataIndex: 'scope',
            key: 'scope',
            render: (scope: SupportGrant['scope']) => (
              <Tag color={scope === 'write' ? 'orange' : 'blue'}>{scope.toUpperCase()}</Tag>
            ),
          },
          {
            title: 'Status',
            dataIndex: 'effective_status',
            key: 'effective_status',
            render: (st: SupportGrant['effective_status']) => (
              <Tag color={GRANT_STATUS_COLORS[st]}>{st}</Tag>
            ),
          },
          {
            title: 'Reason',
            dataIndex: 'reason',
            key: 'reason',
          },
          {
            title: 'Expires',
            dataIndex: 'expires_at',
            key: 'expires_at',
            render: (val?: string | null) => (val ? new Date(val).toLocaleString() : '—'),
          },
          {
            title: 'Actions',
            key: 'actions',
            align: 'right',
            render: (_, row) =>
              row.effective_status === 'approved' && row.expires_at ? (
                <Space>
                  <Button
                    size="small"
                    icon={<AuditOutlined />}
                    onClick={() => {
                      setAuditGrant(row);
                    }}
                  >
                    Audited logs
                  </Button>
                  <Button
                    size="small"
                    type="primary"
                    icon={<LoginOutlined />}
                    onClick={() => {
                      enterSupport({
                        grantId: row.id,
                        tenantId: row.tenant_id,
                        tenantName: row.tenant_name,
                        tenantSlug: row.tenant_slug,
                        scope: row.scope,
                        expiresAt: row.expires_at ?? new Date().toISOString(),
                      });
                      void queryClient.invalidateQueries({ queryKey: ['me', 'permissions'] });
                      void navigate(`/t/${row.tenant_slug}/management/dashboard`);
                    }}
                  >
                    Enter support mode
                  </Button>
                </Space>
              ) : (
                '—'
              ),
          },
        ]}
      />

      <Modal
        open={requestOpen}
        title="Request support access"
        okText="Send request"
        okButtonProps={{ loading: reqSupport.isPending }}
        onOk={() => {
          form.submit();
        }}
        onCancel={() => {
          setRequestOpen(false);
        }}
        destroyOnHidden
      >
        <Form
          form={form}
          layout="vertical"
          onFinish={(values) => {
            void reqSupport
              .mutateAsync({
                tenant_id: values.tenant_id,
                reason: values.reason.trim(),
                scope: values.scope,
                duration_hours: values.duration_hours,
              })
              .then(() => {
                void message.success('Support request created.');
                setRequestOpen(false);
              });
          }}
        >
          <Form.Item
            name="tenant_id"
            label="Tenant"
            rules={[{ required: true, message: 'Select a tenant.' }]}
          >
            <Select
              showSearch={{ optionFilterProp: 'label' }}
              placeholder="Choose a business"
              options={(tenantsQuery.data?.items ?? [])
                .filter((t) => t.status !== 'closed')
                .map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))}
            />
          </Form.Item>
          <Form.Item name="scope" label="Scope" rules={[{ required: true }]}>
            <Select
              options={[
                { label: 'Read-only', value: 'read' },
                { label: 'Read & write', value: 'write' },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="duration_hours"
            label="Duration (1–24 hours)"
            rules={[{ required: true, message: 'Enter duration in hours.' }]}
          >
            <InputNumber min={1} max={24} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item
            name="reason"
            label="Ticket / reason"
            rules={[
              { required: true, whitespace: true, message: 'Enter a justification.' },
              { min: 5, message: 'Use at least 5 characters.' },
              { max: 500, message: 'Max 500 characters.' },
            ]}
          >
            <Input.TextArea rows={3} placeholder="Explain why access is requested" />
          </Form.Item>
        </Form>
      </Modal>

      <Drawer
        open={auditGrant !== null}
        onClose={() => {
          setAuditGrant(null);
        }}
        title={auditGrant ? `Tenant audit trail · ${auditGrant.tenant_name}` : 'Tenant audit trail'}
        size="large"
      >
        {tenantAuditQuery.isError ? (
          <ApiErrorState
            error={tenantAuditQuery.error}
            onRetry={() => {
              void tenantAuditQuery.refetch();
            }}
          />
        ) : (
          <Table<AuditLogEntry>
            size="small"
            rowKey={(row) => row.id}
            loading={tenantAuditQuery.isPending}
            dataSource={tenantAuditQuery.data?.items ?? []}
            pagination={false}
            columns={[
              {
                title: 'When',
                dataIndex: 'occurred_at',
                key: 'occurred_at',
                render: (val: string) => new Date(val).toLocaleString(),
              },
              {
                title: 'Origin',
                dataIndex: 'actor_type',
                key: 'actor_type',
                render: (val: AuditLogEntry['actor_type']) => (
                  <Tag color={ACTOR_TYPE_COLOR[val]}>{val}</Tag>
                ),
              },
              {
                title: 'Action',
                dataIndex: 'action',
                key: 'action',
                render: (val: string) => <Typography.Text code>{val}</Typography.Text>,
              },
              {
                title: 'Entity',
                dataIndex: 'entity_type',
                key: 'entity_type',
              },
              {
                title: 'Diff',
                key: 'diff',
                align: 'right',
                render: (_, row) => (
                  <Button
                    size="small"
                    onClick={() => {
                      setSelectedDiff(row);
                    }}
                  >
                    Inspect
                  </Button>
                ),
              },
            ]}
          />
        )}
      </Drawer>

      <AuditDiffDrawer
        entry={selectedDiff}
        onClose={() => {
          setSelectedDiff(null);
        }}
      />
    </Flex>
  );
}
