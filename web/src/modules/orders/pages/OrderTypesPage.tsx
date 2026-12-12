import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Form,
  Input,
  InputNumber,
  Modal,
  Select,
  Space,
  Table,
  Tag,
} from 'antd';
import { useState } from 'react';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors } from '@/components/forms/formErrors';
import { toApiError } from '@/services/api';
import {
  DEDUCTION_POINTS,
  ordersApi,
  ordersKeys,
  type DeductionPoint,
  type IssuancePoint,
  type OrderType,
} from '../api/ordersApi';
import {
  DEDUCTION_POINT_LABELS,
  ISSUANCE_POINT_LABELS,
  LEGAL_ISSUANCE_BY_DEDUCTION,
} from '../model/labels';

export function OrderTypesPage() {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [editing, setEditing] = useState<OrderType | null>(null);
  const [modalOpen, setModalOpen] = useState(false);
  const [formError, setFormError] = useState<string | null>(null);
  const [form] = Form.useForm<{
    key?: string;
    name: string;
    stock_deduction_point: DeductionPoint;
    invoice_issuance_point: IssuancePoint;
    requires_delivery: boolean;
    requires_customer: boolean;
    active: boolean;
    position: number;
  }>();

  const watchedDeduction =
    (Form.useWatch('stock_deduction_point', form) as DeductionPoint | undefined) ?? 'delivery';

  const typesQuery = useQuery({
    queryKey: ordersKeys.types(),
    queryFn: () => ordersApi.orderTypes(),
  });

  const openCreate = () => {
    setEditing(null);
    setFormError(null);
    form.setFieldsValue({
      key: '',
      name: '',
      stock_deduction_point: 'delivery',
      invoice_issuance_point: 'dispatch',
      requires_delivery: true,
      requires_customer: true,
      active: true,
      position: 10,
    });
    setModalOpen(true);
  };

  const openEdit = (t: OrderType) => {
    setEditing(t);
    setFormError(null);
    form.setFieldsValue({
      key: t.key,
      name: t.name,
      stock_deduction_point: t.stock_deduction_point,
      invoice_issuance_point: t.invoice_issuance_point,
      requires_delivery: t.requires_delivery,
      requires_customer: t.requires_customer,
      active: t.active,
      position: t.position,
    });
    setModalOpen(true);
  };

  const saveMutation = useMutation({
    mutationFn: async () => {
      setFormError(null);
      const vals = await form.validateFields();
      if (editing === null) {
        return ordersApi.createOrderType({
          key: vals.key?.trim(),
          name: vals.name.trim(),
          stock_deduction_point: vals.stock_deduction_point,
          invoice_issuance_point: vals.invoice_issuance_point,
          requires_delivery: vals.requires_delivery,
          requires_customer: vals.requires_customer,
          position: vals.position,
        });
      }
      return ordersApi.updateOrderType(editing.id, {
        version: editing.version,
        name: vals.name.trim(),
        requires_customer: vals.requires_customer,
        active: vals.active,
        position: vals.position,
      });
    },
    onSuccess: async () => {
      setModalOpen(false);
      await qc.invalidateQueries({ queryKey: ordersKeys.types() });
      void message.success(editing === null ? 'Order type created.' : 'Order type updated.');
    },
    onError: (err) => {
      const unknown = applyServerFieldErrors(form, err, [
        'key',
        'name',
        'stock_deduction_point',
        'invoice_issuance_point',
        'position',
      ]);
      if (unknown.length > 0) {
        setFormError(unknown.join(' '));
      } else {
        setFormError(toApiError(err).message);
      }
    },
  });

  if (typesQuery.isError) {
    return (
      <ApiErrorState
        error={typesQuery.error}
        onRetry={() => {
          void typesQuery.refetch();
        }}
      />
    );
  }

  const legalDefault = LEGAL_ISSUANCE_BY_DEDUCTION[watchedDeduction];

  return (
    <>
      <NxPageHeader
        title="Order types"
        description="Configure when stock is deducted (C2) and when invoices are issued (R9) for bulk orders."
        actions={
          <Can permission="orders.type.manage">
            <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
              New order type
            </Button>
          </Can>
        }
      />

      <Card>
        <Table<OrderType>
          loading={typesQuery.isFetching}
          dataSource={typesQuery.data?.items ?? []}
          rowKey={(t) => t.id}
          pagination={false}
          columns={[
            {
              title: 'Name',
              key: 'name',
              render: (_v: unknown, t: OrderType) => (
                <Space>
                  <strong>{t.name}</strong>
                  {t.is_system && <Tag>System</Tag>}
                </Space>
              ),
            },
            { title: 'Key', dataIndex: 'key', className: 'nx-mono' },
            {
              title: 'Stock deducted',
              key: 'deduction',
              render: (_v: unknown, t: OrderType) =>
                DEDUCTION_POINT_LABELS[t.stock_deduction_point],
            },
            {
              title: 'Invoice issued',
              key: 'issuance',
              render: (_v: unknown, t: OrderType) =>
                ISSUANCE_POINT_LABELS[t.invoice_issuance_point],
            },
            {
              title: 'Delivery / Customer',
              key: 'flags',
              render: (_v: unknown, t: OrderType) =>
                `${t.requires_delivery ? 'Delivery' : 'Counter'} · ${t.requires_customer ? 'Customer req.' : 'Walk-in OK'}`,
            },
            {
              title: 'Status',
              key: 'active',
              render: (_v: unknown, t: OrderType) => (
                <NxStatusBadge
                  label={t.active ? 'Active' : 'Inactive'}
                  tone={t.active ? 'success' : 'warning'}
                />
              ),
            },
            {
              title: '',
              key: 'edit',
              width: 80,
              render: (_v: unknown, t: OrderType) => (
                <Can permission="orders.type.manage">
                  <Button
                    size="small"
                    onClick={() => {
                      openEdit(t);
                    }}
                  >
                    Edit
                  </Button>
                </Can>
              ),
            },
          ]}
        />
      </Card>

      <Modal
        title={editing === null ? 'New order type' : `Edit ${editing.name}`}
        open={modalOpen}
        onCancel={() => {
          setModalOpen(false);
        }}
        onOk={() => {
          saveMutation.mutate();
        }}
        confirmLoading={saveMutation.isPending}
      >
        {formError !== null && (
          <Alert type="error" showIcon title={formError} style={{ marginBottom: 12 }} />
        )}
        <Form form={form} layout="vertical">
          {editing === null && (
            <Form.Item
              label="Key"
              name="key"
              rules={[{ required: true, message: 'Enter a short key like van_sale.' }]}
            >
              <Input placeholder="van_sale" />
            </Form.Item>
          )}
          <Form.Item
            label="Name"
            name="name"
            rules={[{ required: true, message: 'Enter a name.' }]}
          >
            <Input />
          </Form.Item>
          <Form.Item label="Stock deduction point (C2)" name="stock_deduction_point">
            <Select
              disabled={editing !== null}
              options={DEDUCTION_POINTS.map((p) => ({
                value: p,
                label: DEDUCTION_POINT_LABELS[p],
              }))}
              onChange={(val: DeductionPoint) => {
                form.setFieldValue('invoice_issuance_point', LEGAL_ISSUANCE_BY_DEDUCTION[val]);
                form.setFieldValue('requires_delivery', val !== 'handover');
              }}
            />
          </Form.Item>
          <Form.Item label="Invoice issuance point (R9)" name="invoice_issuance_point">
            <Select
              disabled={editing !== null}
              options={[
                { value: 'order_confirm', label: ISSUANCE_POINT_LABELS.order_confirm },
                {
                  value: legalDefault,
                  label: `${ISSUANCE_POINT_LABELS[legalDefault]} (legal default)`,
                },
              ]}
            />
          </Form.Item>
          {editing === null && (
            <Form.Item name="requires_delivery" valuePropName="checked">
              <Checkbox>Requires delivery run / dispatch</Checkbox>
            </Form.Item>
          )}
          <Form.Item name="requires_customer" valuePropName="checked">
            <Checkbox>Requires registered customer</Checkbox>
          </Form.Item>
          {editing !== null && (
            <Form.Item name="active" valuePropName="checked">
              <Checkbox>Active</Checkbox>
            </Form.Item>
          )}
          <Form.Item label="Sort position" name="position">
            <InputNumber min={0} max={999} style={{ width: '100%' }} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
