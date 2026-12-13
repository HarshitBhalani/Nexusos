import { PlayCircleOutlined, SafetyCertificateOutlined, StopOutlined } from '@ant-design/icons';
import {
  App,
  Button,
  Card,
  Descriptions,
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
import { Link, useParams } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import {
  ACTOR_TYPE_COLOR,
  TENANT_STATUS_COLORS,
  usePlatformTenant,
  useRequestSupportAccess,
  useSuspendResumeTenant,
  type AuditLogEntry,
} from '../api/platformApi';
import { AuditDiffDrawer } from '../components/AuditDiffDrawer';

export function PlatformTenantDetailPage() {
  const { id } = useParams();
  const { message } = App.useApp();
  const query = usePlatformTenant(id);
  const transition = useSuspendResumeTenant(id ?? '');
  const reqSupport = useRequestSupportAccess();

  const [statusModal, setStatusModal] = useState<'suspend' | 'resume' | null>(null);
  const [supportModal, setSupportModal] = useState(false);
  const [selectedAudit, setSelectedAudit] = useState<AuditLogEntry | null>(null);

  const [statusForm] = Form.useForm<{ reason: string }>();
  const [supportForm] = Form.useForm<{
    reason: string;
    scope: 'read' | 'write';
    duration_hours: number;
  }>();

  if (query.isPending) {
    return <FullPageLoader label="Loading tenant details…" />;
  }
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
  const tenant = query.data;

  const canSuspend = tenant.status === 'active' || tenant.status === 'onboarding';
  const canResume = tenant.status === 'suspended';

  return (
    <Flex vertical gap={16}>
      <SettingsPageHeader
        title={tenant.name}
        description={`Slug: ${tenant.slug} · Owner: ${tenant.owner_name} (${tenant.owner_email})`}
        actions={
          <Space>
            <Link to="/platform/tenants">
              <Button>All tenants</Button>
            </Link>
            {tenant.status !== 'closed' && (
              <Button
                icon={<SafetyCertificateOutlined />}
                onClick={() => {
                  supportForm.setFieldsValue({ scope: 'read', duration_hours: 4, reason: '' });
                  setSupportModal(true);
                }}
              >
                Request support access
              </Button>
            )}
            {canSuspend && (
              <Button
                danger
                icon={<StopOutlined />}
                onClick={() => {
                  statusForm.setFieldsValue({ reason: '' });
                  setStatusModal('suspend');
                }}
              >
                Suspend tenant
              </Button>
            )}
            {canResume && (
              <Button
                type="primary"
                icon={<PlayCircleOutlined />}
                onClick={() => {
                  statusForm.setFieldsValue({ reason: '' });
                  setStatusModal('resume');
                }}
              >
                Resume tenant
              </Button>
            )}
          </Space>
        }
      />

      <Card title="Tenant overview">
        <Descriptions column={2} bordered size="small">
          <Descriptions.Item label="Status">
            <Tag color={TENANT_STATUS_COLORS[tenant.status]}>{tenant.status}</Tag>
          </Descriptions.Item>
          <Descriptions.Item label="Plan">{tenant.plan_code}</Descriptions.Item>
          <Descriptions.Item label="Branches">{tenant.branch_count}</Descriptions.Item>
          <Descriptions.Item label="Active members">{tenant.active_member_count}</Descriptions.Item>
          <Descriptions.Item label="Location">
            {[tenant.city, tenant.state, tenant.country].filter(Boolean).join(', ') ||
              tenant.country}
          </Descriptions.Item>
          <Descriptions.Item label="Onboarding progress">
            {tenant.completed_steps}/{tenant.total_steps} completed ({tenant.skipped_steps} skipped)
          </Descriptions.Item>
          {tenant.suspended_reason && (
            <Descriptions.Item label="Suspension reason" span={2}>
              {tenant.suspended_reason}
            </Descriptions.Item>
          )}
        </Descriptions>
      </Card>

      <Card title="Onboarding steps">
        <Table
          size="small"
          pagination={false}
          rowKey={(row) => row.step_key}
          dataSource={tenant.onboarding_steps}
          columns={[
            { title: 'Step', dataIndex: 'step_key', key: 'step_key' },
            {
              title: 'Status',
              dataIndex: 'status',
              key: 'status',
              render: (status: string) => (
                <Tag
                  color={
                    status === 'completed' ? 'green' : status === 'skipped' ? 'default' : 'blue'
                  }
                >
                  {status}
                </Tag>
              ),
            },
            {
              title: 'Completed at',
              dataIndex: 'completed_at',
              key: 'completed_at',
              render: (val?: string | null) => (val ? new Date(val).toLocaleString() : '—'),
            },
          ]}
        />
      </Card>

      <Card title="Recent platform & support audit activity">
        <Table<AuditLogEntry>
          size="small"
          pagination={false}
          rowKey={(row) => row.id}
          dataSource={tenant.recent_platform_audit}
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
              title: 'Reason',
              dataIndex: 'reason',
              key: 'reason',
              render: (val?: string | null) => val ?? '—',
            },
            {
              title: 'Diff',
              key: 'diff',
              align: 'right',
              render: (_, row) => (
                <Button
                  size="small"
                  onClick={() => {
                    setSelectedAudit(row);
                  }}
                >
                  Inspect
                </Button>
              ),
            },
          ]}
        />
      </Card>

      <Modal
        open={statusModal !== null}
        title={statusModal === 'suspend' ? `Suspend ${tenant.name}` : `Resume ${tenant.name}`}
        okText={statusModal === 'suspend' ? 'Suspend tenant' : 'Resume tenant'}
        okButtonProps={{ danger: statusModal === 'suspend', loading: transition.isPending }}
        onOk={() => {
          statusForm.submit();
        }}
        onCancel={() => {
          setStatusModal(null);
        }}
        destroyOnHidden
      >
        <Form
          form={statusForm}
          layout="vertical"
          onFinish={(values) => {
            if (statusModal === null) {
              return;
            }
            void transition
              .mutateAsync({
                action: statusModal,
                reason: values.reason.trim(),
                version: tenant.version,
              })
              .then(() => {
                void message.success(
                  statusModal === 'suspend'
                    ? 'Tenant suspended and active session cache cleared.'
                    : 'Tenant resumed.',
                );
                setStatusModal(null);
              });
          }}
        >
          <Form.Item
            name="reason"
            label="Audit reason"
            rules={[
              ...(statusModal === 'suspend'
                ? [
                    { required: true, whitespace: true, message: 'Enter a suspension reason.' },
                    { min: 5, message: 'Use at least 5 characters.' },
                  ]
                : []),
              { max: 500, message: 'Max 500 characters.' },
            ]}
          >
            <Input.TextArea rows={3} placeholder="Explain why this tenant status is changing" />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        open={supportModal}
        title={`Request support access · ${tenant.name}`}
        okText="Send request"
        okButtonProps={{ loading: reqSupport.isPending }}
        onOk={() => {
          supportForm.submit();
        }}
        onCancel={() => {
          setSupportModal(false);
        }}
        destroyOnHidden
      >
        <Typography.Paragraph type="secondary">
          The business owner/admin must approve this request before any business records are
          readable.
        </Typography.Paragraph>
        <Form
          form={supportForm}
          layout="vertical"
          onFinish={(values) => {
            void reqSupport
              .mutateAsync({
                tenant_id: tenant.id,
                reason: values.reason.trim(),
                scope: values.scope,
                duration_hours: values.duration_hours,
              })
              .then(() => {
                void message.success('Support access request sent to tenant owner.');
                setSupportModal(false);
              });
          }}
        >
          <Form.Item name="scope" label="Access scope" rules={[{ required: true }]}>
            <Select
              options={[
                { label: 'Read-only (recommended)', value: 'read' },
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
            label="Ticket / justification"
            rules={[
              { required: true, whitespace: true, message: 'Enter a justification.' },
              { min: 5, message: 'Use at least 5 characters.' },
              { max: 500, message: 'Max 500 characters.' },
            ]}
          >
            <Input.TextArea
              rows={3}
              placeholder="E.g. Investigate GST credit note rounding issue"
            />
          </Form.Item>
        </Form>
      </Modal>

      <AuditDiffDrawer
        entry={selectedAudit}
        onClose={() => {
          setSelectedAudit(null);
        }}
      />
    </Flex>
  );
}
