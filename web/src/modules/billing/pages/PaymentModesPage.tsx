import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Switch,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  PAYMENT_MODE_TYPES,
  type PaymentMode,
} from '../api/billingApi';
import { MODE_TYPE_LABELS } from '../model/labels';

type ModeType = (typeof PAYMENT_MODE_TYPES)[number];

interface Values {
  name: string;
  type: ModeType | undefined;
  active: boolean;
  position: number;
}

const FIELDS = ['name', 'type', 'active', 'position'];

function ModeModal({ mode, onClose }: { mode: PaymentMode | null; onClose: () => void }) {
  const [form] = Form.useForm<Values>();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [error, setError] = useState<string | null>(null);
  const save = useMutation({
    mutationFn: (v: Values) =>
      mode === null
        ? billingApi.createPaymentMode({
            name: v.name.trim(),
            ...(v.type === undefined ? {} : { type: v.type }),
            active: v.active,
            position: v.position,
          })
        : billingApi.updatePaymentMode(mode.id, {
            name: v.name.trim(),
            ...(v.type === undefined ? {} : { type: v.type }),
            active: v.active,
            position: v.position,
            version: mode.version,
          }),
    onSuccess: async (saved) => {
      void message.success(mode === null ? `${saved.name} added.` : `${saved.name} saved.`);
      await queryClient.invalidateQueries({ queryKey: billingKeys.paymentModes });
      onClose();
    },
    onError: (e) => {
      const unknown = applyServerFieldErrors(form, e, FIELDS);
      setError(unknown.length > 0 ? unknown.join(' ') : describeFormError(e));
    },
  });
  return (
    <Modal
      open
      title={mode === null ? 'Add payment mode' : `Edit ${mode.name}`}
      okText={mode === null ? 'Add' : 'Save'}
      confirmLoading={save.isPending}
      onCancel={onClose}
      onOk={() => {
        form.submit();
      }}
      destroyOnHidden
    >
      <Form<Values>
        form={form}
        layout="vertical"
        initialValues={{
          name: mode?.name ?? '',
          type: mode?.type,
          active: mode?.active ?? true,
          position: mode?.position ?? 0,
        }}
        onFinish={(v) => {
          setError(null);
          save.mutate(v);
        }}
      >
        <Form.Item
          name="name"
          label="Name"
          rules={[
            { required: true, whitespace: true, message: 'Enter a name.' },
            { max: 60, message: 'Use at most 60 characters.' },
          ]}
        >
          <Input autoFocus placeholder="e.g. Google Pay, HDFC card machine" />
        </Form.Item>
        <Form.Item
          name="type"
          label="Type"
          tooltip="Cash counts toward the till drawer; the others don't."
          rules={[{ required: true, message: 'Choose a type.' }]}
        >
          <Select
            aria-label="Type"
            options={PAYMENT_MODE_TYPES.map((t) => ({ value: t, label: MODE_TYPE_LABELS[t] }))}
          />
        </Form.Item>
        <Form.Item
          name="position"
          label="Order"
          tooltip="Lower numbers are shown first at the till."
          rules={[{ required: true, type: 'integer', min: 0, max: 999, message: 'Use 0–999.' }]}
        >
          <InputNumber min={0} max={999} precision={0} style={{ width: 120 }} />
        </Form.Item>
        <Form.Item name="active" label="Active" valuePropName="checked">
          <Switch />
        </Form.Item>
        {error !== null && <Alert type="error" showIcon title={error} />}
      </Form>
    </Modal>
  );
}

export function PaymentModesPage() {
  const canManage = usePermission(BILLING_PERM.paymentModeManage);
  const [editing, setEditing] = useState<{ mode: PaymentMode | null } | null>(null);
  const modes = useQuery({
    queryKey: billingKeys.allPaymentModes,
    queryFn: billingApi.allPaymentModes,
  });
  return (
    <>
      <NxPageHeader
        title="Payment modes"
        description="How customers can pay: shown at the till and when recording payments."
        actions={
          canManage && (
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setEditing({ mode: null });
              }}
            >
              Add payment mode
            </Button>
          )
        }
      />
      <Card>
        {modes.isError ? (
          <ApiErrorState error={modes.error} onRetry={() => void modes.refetch()} compact />
        ) : (
          <Table<PaymentMode>
            rowKey="id"
            size="small"
            pagination={false}
            loading={modes.isPending}
            dataSource={modes.data ?? []}
            columns={[
              { title: 'Name', key: 'name', render: (_, m) => m.name },
              { title: 'Type', key: 'type', render: (_, m) => MODE_TYPE_LABELS[m.type] ?? m.type },
              { title: 'Order', key: 'position', align: 'right', render: (_, m) => m.position },
              {
                title: 'Status',
                key: 'active',
                render: (_, m) =>
                  m.active ? (
                    <NxStatusBadge label="Active" tone="success" />
                  ) : (
                    <NxStatusBadge label="Inactive" tone="neutral" />
                  ),
              },
              ...(canManage
                ? [
                    {
                      title: '',
                      key: 'actions',
                      align: 'right' as const,
                      render: (_: unknown, m: PaymentMode) => (
                        <Button
                          size="small"
                          onClick={() => {
                            setEditing({ mode: m });
                          }}
                        >
                          Edit
                        </Button>
                      ),
                    },
                  ]
                : []),
            ]}
          />
        )}
        <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
          Modes can't be deleted because past payments refer to them. Make one inactive to hide it.
        </Typography.Paragraph>
      </Card>
      {editing !== null && (
        <ModeModal
          mode={editing.mode}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
