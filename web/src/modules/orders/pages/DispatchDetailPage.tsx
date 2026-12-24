import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Checkbox, Descriptions, Form, Input, Modal, Space, Table } from 'antd';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import {
  dispatchesApi,
  dispatchesKeys,
  type Dispatch,
  type DispatchLine,
} from '../api/dispatchesApi';
import { ordersKeys } from '../api/ordersApi';
import { DISPATCH_SUPPLY_META } from '../model/labels';

export function DispatchDetailPage() {
  const { dispatchId = '' } = useParams<{ dispatchId: string }>();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();
  const canDispatch = usePermission('orders.dispatch.manage');

  const [deliverOpen, setDeliverOpen] = useState(false);
  const [deliverForm] = Form.useForm<{ reason?: string; allow_negative_stock?: boolean }>();

  const dQuery = useQuery({
    queryKey: dispatchesKeys.detail(dispatchId),
    queryFn: () => dispatchesApi.dispatch(dispatchId),
    enabled: dispatchId !== '',
  });

  const deliverMutation = useMutation({
    mutationFn: async () => {
      const d = dQuery.data;
      if (d === undefined) throw new Error('Dispatch missing');
      const vals = await deliverForm.validateFields();
      return dispatchesApi.deliverDispatch(d.id, {
        version: d.version,
        reason: vals.reason?.trim() ?? '',
        allow_negative_stock: vals.allow_negative_stock ?? false,
      });
    },
    onSuccess: async (updated: Dispatch) => {
      setDeliverOpen(false);
      qc.setQueryData(dispatchesKeys.detail(dispatchId), updated);
      await qc.invalidateQueries({ queryKey: dispatchesKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Dispatch marked delivered.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  if (dQuery.isPending) {
    return <FullPageLoader label="Loading dispatch" />;
  }
  if (dQuery.isError) {
    return (
      <ApiErrorState
        error={dQuery.error}
        onRetry={() => {
          void dQuery.refetch();
        }}
      />
    );
  }

  const d = dQuery.data;
  const meta = DISPATCH_SUPPLY_META[d.supply_status];

  return (
    <>
      <NxPageHeader
        title={d.number}
        description={`${d.branch.name} · ${d.customer.name}`}
        extra={<NxStatusBadge label={meta.label} tone={meta.tone} />}
        actions={
          <Space>
            <Button
              onClick={() => {
                void navigate(to('dispatches'));
              }}
            >
              All dispatches
            </Button>
            {canDispatch && d.supply_status === 'in_transit' && (
              <Button
                type="primary"
                onClick={() => {
                  setDeliverOpen(true);
                }}
              >
                Mark delivered
              </Button>
            )}
          </Space>
        }
      />

      <Card title="Dispatch details" style={{ marginBottom: 16 }}>
        <Descriptions size="small" column={{ xs: 1, sm: 2 }} bordered>
          <Descriptions.Item label="Customer">
            <Link to={to(`customers/${d.customer.id}`)}>{d.customer.name}</Link>
          </Descriptions.Item>
          <Descriptions.Item label="Dispatched by">
            {d.dispatched_by.name} · {formatDateTime(d.dispatched_at)}
          </Descriptions.Item>
          <Descriptions.Item label="Invoice">
            {d.invoice_id !== null ? (
              <Link to={to(`billing/invoices/${d.invoice_id}`)} className="nx-mono">
                {d.invoice_number ?? d.invoice_id}
              </Link>
            ) : (
              'Invoiced separately / early'
            )}
          </Descriptions.Item>
          <Descriptions.Item label="Stock posted">
            {d.stock_posted_at !== null
              ? formatDateTime(d.stock_posted_at)
              : 'Pending delivery (C2)'}
          </Descriptions.Item>
          {d.delivered_at !== null && (
            <Descriptions.Item label="Delivered">
              {d.delivered_by?.name ?? ''} · {formatDateTime(d.delivered_at)}
            </Descriptions.Item>
          )}
          {d.notes !== '' && (
            <Descriptions.Item label="Notes" span={2}>
              {d.notes}
            </Descriptions.Item>
          )}
        </Descriptions>
      </Card>

      <Card title="Dispatched lines">
        <Table<DispatchLine>
          dataSource={d.lines ?? []}
          rowKey={(l) => l.id}
          pagination={false}
          size="small"
          columns={[
            {
              title: 'Order',
              key: 'order',
              render: (_v: unknown, l: DispatchLine) => (
                <Link to={to(`orders/${l.order_id}`)} className="nx-mono">
                  {l.order_number ?? l.order_id}
                </Link>
              ),
            },
            {
              title: 'Item',
              key: 'item',
              render: (_v: unknown, l: DispatchLine) => (
                <div>
                  <strong>{l.name}</strong>
                  <div className="nx-mono" style={{ fontSize: 12 }}>
                    {l.sku}
                  </div>
                </div>
              ),
            },
            {
              title: 'Qty',
              key: 'qty',
              align: 'right',
              render: (_v: unknown, l: DispatchLine) => `${l.qty} ${l.unit.code}`,
            },
          ]}
        />
      </Card>

      <Modal
        title="Confirm delivery"
        open={deliverOpen}
        onCancel={() => {
          setDeliverOpen(false);
        }}
        onOk={() => {
          deliverMutation.mutate();
        }}
        confirmLoading={deliverMutation.isPending}
      >
        <Form form={deliverForm} layout="vertical">
          <Form.Item label="Delivery note (optional)" name="reason">
            <Input />
          </Form.Item>
          <Form.Item name="allow_negative_stock" valuePropName="checked">
            <Checkbox>Allow negative stock if shelf is short</Checkbox>
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
