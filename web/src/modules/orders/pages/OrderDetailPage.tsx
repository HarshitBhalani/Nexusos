import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Col,
  Descriptions,
  Form,
  Input,
  Modal,
  Popconfirm,
  Row,
  Select,
  Space,
  Table,
  Tag,
  Timeline,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { billingApi, billingKeys } from '@/modules/billing/api/billingApi';
import { ApiError, toApiError } from '@/services/api';
import { formatDate, formatDateTime } from '@/utils/dates';
import { cmp, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { dispatchesApi, type DispatchLineInput } from '../api/dispatchesApi';
import {
  ordersApi,
  ordersKeys,
  type HandoverPaymentInput,
  type Order,
  type OrderLine,
} from '../api/ordersApi';
import { transfersApi, transfersKeys, type OrderTransfer } from '../api/transfersApi';
import { OrderStatusBadges, OrderTotalsCard } from '../components/OrderShared';
import {
  ORDER_STATUS_META,
  orderCustomerName,
  orderLabel,
  PRICE_SOURCE_LABELS,
  TRANSFER_STATUS_META,
} from '../model/labels';

export function OrderDetailPage() {
  const { orderId = '' } = useParams<{ orderId: string }>();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();

  const canManage = usePermission('orders.order.manage');
  const canCancel = usePermission('orders.order.cancel');
  const canDispatch = usePermission('orders.dispatch.manage');
  const canTransfer = usePermission('orders.order.transfer');
  const canEarlyInvoice = usePermission('billing.invoice.create_early');
  const canSetUncertain = usePermission('orders.supply_status.set_uncertain');
  const canResolveSupply = usePermission('billing.invoice.review');
  const canCreditOverride = usePermission('billing.credit.override');

  const [cancelOpen, setCancelOpen] = useState(false);
  const [supplyMode, setSupplyMode] = useState<'uncertain' | 'resolved' | null>(null);
  const [transferOpen, setTransferOpen] = useState(false);
  const [earlyOpen, setEarlyOpen] = useState(false);
  const [earlyKey, setEarlyKey] = useState(() => crypto.randomUUID());
  const [handoverOpen, setHandoverOpen] = useState(false);
  const [handoverKey, setHandoverKey] = useState(() => crypto.randomUUID());
  const [creditConfirmOpen, setCreditConfirmOpen] = useState<string | null>(null);
  const [cancelForm] = Form.useForm<{ reason: string }>();
  const [uncertainForm] = Form.useForm<{ reason: string }>();
  const [transferForm] = Form.useForm<{ to_branch_id: string; reason: string }>();
  const [earlyForm] = Form.useForm<{ reason: string; override_credit_limit?: boolean }>();
  const [handoverForm] = Form.useForm<{
    payment_mode_id?: string;
    amount?: string;
    notes?: string;
    allow_negative_stock?: boolean;
    override_credit_limit?: boolean;
  }>();

  const orderQuery = useQuery({
    queryKey: ordersKeys.detail(orderId),
    queryFn: () => ordersApi.order(orderId),
    enabled: orderId !== '',
  });
  const orderTransfersQuery = useQuery({
    queryKey: transfersKeys.byOrder(orderId),
    queryFn: () => transfersApi.orderTransfers(orderId),
    enabled: orderId !== '',
  });
  const allBranches = useMyBranches(true);
  const typesQuery = useQuery({
    queryKey: ordersKeys.types(),
    queryFn: () => ordersApi.orderTypes(),
    staleTime: 5 * 60_000,
  });
  const modesQuery = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: () => billingApi.paymentModes(),
    enabled: handoverOpen,
    staleTime: 5 * 60_000,
  });

  const refreshOrder = async (updated?: Order) => {
    if (updated !== undefined) {
      qc.setQueryData(ordersKeys.detail(orderId), updated);
    }
    await qc.invalidateQueries({ queryKey: ordersKeys.all });
  };

  const confirmMutation = useMutation({
    mutationFn: (overrideCredit: boolean) => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      return ordersApi.confirmOrder(o.id, {
        version: o.version,
        expected_total: o.grand_total,
        override_credit_limit: overrideCredit,
      });
    },
    onSuccess: async (o) => {
      setCreditConfirmOpen(null);
      await refreshOrder(o);
      void message.success('Order confirmed and stock reserved.');
    },
    onError: (err) => {
      if (err instanceof ApiError && err.code === 'CREDIT_LIMIT_EXCEEDED' && canCreditOverride) {
        setCreditConfirmOpen(err.message);
        return;
      }
      void message.error(toApiError(err).message);
    },
  });

  const stepMutation = useMutation({
    mutationFn: (step: 'start' | 'ready') => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      return step === 'start'
        ? ordersApi.startOrder(o.id, o.version)
        : ordersApi.readyOrder(o.id, o.version);
    },
    onSuccess: async (o) => {
      await refreshOrder(o);
      void message.success(`Order moved to ${ORDER_STATUS_META[o.status].label}.`);
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const cancelMutation = useMutation({
    mutationFn: async () => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      const { reason } = await cancelForm.validateFields();
      return ordersApi.cancelOrder(o.id, o.version, reason.trim());
    },
    onSuccess: async (o) => {
      setCancelOpen(false);
      cancelForm.resetFields();
      await refreshOrder(o);
      void message.success('Order cancelled and reservations released.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: () => ordersApi.deleteOrder(orderId),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Draft deleted.');
      void navigate(to('orders'));
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const uncertainMutation = useMutation({
    mutationFn: async () => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      const mode = supplyMode ?? 'uncertain';
      const { reason } = await uncertainForm.validateFields();
      return ordersApi.setSupplyStatus(o.id, {
        supply_status: mode,
        reason: reason.trim(),
        version: o.version,
      });
    },
    onSuccess: async (o) => {
      const resolved = supplyMode === 'resolved';
      setSupplyMode(null);
      uncertainForm.resetFields();
      await refreshOrder(o);
      void message.success(
        resolved ? 'Supply status resolved from the dispatches.' : 'Supply status marked uncertain.',
      );
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const handoverMutation = useMutation({
    mutationFn: async () => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      const vals = await handoverForm.validateFields();
      const payments: HandoverPaymentInput[] =
        vals.payment_mode_id !== undefined && vals.amount !== undefined && vals.amount.trim() !== ''
          ? [{ payment_mode_id: vals.payment_mode_id, amount: vals.amount.trim() }]
          : [];
      return ordersApi.handoverOrder(
        o.id,
        {
          version: o.version,
          payments,
          notes: vals.notes?.trim() ?? '',
          allow_negative_stock: vals.allow_negative_stock ?? false,
          override_credit_limit: vals.override_credit_limit ?? false,
        },
        handoverKey,
      );
    },
    onSuccess: async (o) => {
      setHandoverOpen(false);
      await refreshOrder(o);
      void message.success('Order handed over and invoiced.');
    },
    onError: (err) => {
      setHandoverKey(crypto.randomUUID());
      void message.error(toApiError(err).message);
    },
  });

  const requestTransferMutation = useMutation({
    mutationFn: async () => {
      const o = orderQuery.data;
      if (o === undefined) {
        throw new Error('Order missing');
      }
      const vals = await transferForm.validateFields();
      return transfersApi.requestTransfer(o.id, {
        to_branch_id: vals.to_branch_id,
        reason: vals.reason.trim(),
        version: o.version,
      });
    },
    onSuccess: async () => {
      setTransferOpen(false);
      transferForm.resetFields();
      await qc.invalidateQueries({ queryKey: transfersKeys.all });
      void message.success('Branch transfer requested.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const earlyInvoiceMutation = useMutation({
    mutationFn: async () => {
      const o = orderQuery.data;
      if (o === undefined) throw new Error('Order missing');
      const vals = await earlyForm.validateFields();
      const lines: DispatchLineInput[] = [];
      for (const l of o.lines ?? []) {
        const rem = sub(l.qty, l.invoiced_qty);
        if (cmp(rem, '0') > 0) {
          lines.push({ order_id: o.id, order_item_id: l.id, qty: rem });
        }
      }
      if (lines.length === 0) {
        throw new Error('All lines on this order are already invoiced.');
      }
      return dispatchesApi.createEarlyInvoice(
        {
          branch_id: o.branch.id,
          reason: vals.reason.trim(),
          lines,
          override_credit_limit: vals.override_credit_limit ?? false,
        },
        earlyKey,
      );
    },
    onSuccess: async (inv) => {
      setEarlyOpen(false);
      earlyForm.resetFields();
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      await qc.invalidateQueries({ queryKey: billingKeys.all });
      void message.success(`Early invoice ${inv.number ?? ''} created.`);
      void navigate(to(`billing/invoices/${inv.id}`));
    },
    onError: (err) => {
      setEarlyKey(crypto.randomUUID());
      void message.error(toApiError(err).message);
    },
  });

  if (orderQuery.isPending) {
    return <FullPageLoader label="Loading order" />;
  }
  if (orderQuery.isError) {
    return (
      <ApiErrorState
        error={orderQuery.error}
        onRetry={() => {
          void orderQuery.refetch();
        }}
      />
    );
  }

  const order = orderQuery.data;
  const oType = (typesQuery.data?.items ?? []).find((t) => t.id === order.type.id);
  const open =
    order.status === 'confirmed' || order.status === 'in_progress' || order.status === 'ready';
  const editable =
    canManage &&
    (order.status === 'draft' ||
      (open && order.supply_status === 'not_supplied' && order.invoice_status === 'none'));
  const cancellable =
    canCancel &&
    order.supply_status === 'not_supplied' &&
    order.invoice_status === 'none' &&
    (order.status === 'draft' || open);
  const canHandover = canDispatch && open && oType !== undefined && !oType.requires_delivery;
  const canRequestTransfer =
    canTransfer &&
    open &&
    order.supply_status === 'not_supplied' &&
    order.invoice_status === 'none';
  const transferTargetOptions = (allBranches.data ?? [])
    .filter((b) => b.id !== order.branch.id)
    .map((b) => ({
      value: b.id,
      label: b.accessible ? b.name : `${b.name} (other branch)`,
    }));
  const orderTransfers: OrderTransfer[] = orderTransfersQuery.data ?? [];

  return (
    <>
      <NxPageHeader
        title={orderLabel(order)}
        description={`${order.type.name} · ${order.branch.name}`}
        extra={<OrderStatusBadges order={order} />}
        actions={
          <Space wrap>
            <Button
              onClick={() => {
                void navigate(to('orders'));
              }}
            >
              All orders
            </Button>
            {editable && (
              <Button
                onClick={() => {
                  void navigate(to(`orders/${order.id}/edit`));
                }}
              >
                Edit
              </Button>
            )}
            {canManage && order.status === 'draft' && (
              <Button
                type="primary"
                loading={confirmMutation.isPending}
                onClick={() => {
                  confirmMutation.mutate(false);
                }}
              >
                Confirm order
              </Button>
            )}
            {canManage && order.status === 'confirmed' && (
              <Button
                loading={stepMutation.isPending}
                onClick={() => {
                  stepMutation.mutate('start');
                }}
              >
                Start work
              </Button>
            )}
            {canManage && (order.status === 'confirmed' || order.status === 'in_progress') && (
              <Button
                loading={stepMutation.isPending}
                onClick={() => {
                  stepMutation.mutate('ready');
                }}
              >
                Mark ready
              </Button>
            )}
            {canHandover && (
              <Button
                type="primary"
                onClick={() => {
                  handoverForm.setFieldsValue({
                    amount: oType.key === 'walkin' ? order.grand_total : '',
                  });
                  setHandoverKey(crypto.randomUUID());
                  setHandoverOpen(true);
                }}
              >
                Handover
              </Button>
            )}
            {canSetUncertain && open && order.supply_status !== 'uncertain' && (
              <Button
                onClick={() => {
                  setSupplyMode('uncertain');
                }}
              >
                Flag uncertain
              </Button>
            )}
            {canResolveSupply && order.supply_status === 'uncertain' && (
              <Button
                onClick={() => {
                  setSupplyMode('resolved');
                }}
              >
                Resolve supply status
              </Button>
            )}
            {canRequestTransfer && (
              <Button
                onClick={() => {
                  setTransferOpen(true);
                }}
              >
                Request transfer
              </Button>
            )}
            {canEarlyInvoice && open && order.invoice_status !== 'full' && (
              <Button
                onClick={() => {
                  setEarlyKey(crypto.randomUUID());
                  setEarlyOpen(true);
                }}
              >
                Early invoice
              </Button>
            )}
            {cancellable && (
              <Button
                danger
                onClick={() => {
                  setCancelOpen(true);
                }}
              >
                Cancel order
              </Button>
            )}
            <Can permission="orders.order.manage">
              {order.status === 'draft' && (
                <Popconfirm
                  title="Delete this draft order?"
                  onConfirm={() => {
                    deleteMutation.mutate();
                  }}
                >
                  <Button danger loading={deleteMutation.isPending}>
                    Delete draft
                  </Button>
                </Popconfirm>
              )}
            </Can>
          </Space>
        }
      />

      {creditConfirmOpen !== null && (
        <Alert
          type="warning"
          showIcon
          title="Credit limit exceeded"
          description={creditConfirmOpen}
          style={{ marginBottom: 16 }}
          action={
            <Space>
              <Button
                size="small"
                onClick={() => {
                  setCreditConfirmOpen(null);
                }}
              >
                Dismiss
              </Button>
              <Button
                size="small"
                type="primary"
                loading={confirmMutation.isPending}
                onClick={() => {
                  confirmMutation.mutate(true);
                }}
              >
                Override credit limit & confirm
              </Button>
            </Space>
          }
        />
      )}

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={16}>
          <Card title="Parties & schedule" style={{ marginBottom: 16 }}>
            <Descriptions size="small" column={{ xs: 1, sm: 2 }} bordered>
              <Descriptions.Item label="Customer">
                {order.customer !== null ? (
                  <Link to={to(`customers/${order.customer.id}`)}>{order.customer.name}</Link>
                ) : (
                  orderCustomerName(order)
                )}
              </Descriptions.Item>
              <Descriptions.Item label="Order date">
                {formatDate(order.order_date)}
              </Descriptions.Item>
              <Descriptions.Item label="Required by">
                {order.required_by_at === null ? '—' : formatDateTime(order.required_by_at)}
              </Descriptions.Item>
              <Descriptions.Item label="Document kind">{order.doc_kind}</Descriptions.Item>
              {order.ship_to !== null && (
                <Descriptions.Item label="Ship to" span={2}>
                  {[
                    order.ship_to.line1,
                    order.ship_to.line2,
                    order.ship_to.city,
                    order.ship_to.state,
                    order.ship_to.postal_code,
                  ]
                    .filter((x) => x !== '')
                    .join(', ')}
                </Descriptions.Item>
              )}
              {order.notes !== '' && (
                <Descriptions.Item label="Notes" span={2}>
                  {order.notes}
                </Descriptions.Item>
              )}
              {order.cancel_reason !== '' && (
                <Descriptions.Item label="Cancel reason" span={2}>
                  {order.cancel_reason}
                </Descriptions.Item>
              )}
            </Descriptions>
          </Card>

          <Card title="Items & reservations">
            <Table<OrderLine>
              dataSource={order.lines ?? []}
              rowKey={(l) => l.id}
              pagination={false}
              size="small"
              columns={[
                {
                  title: 'Item',
                  key: 'name',
                  render: (_v: unknown, l: OrderLine) => (
                    <div>
                      <strong>{l.name}</strong>
                      <div className="nx-mono" style={{ fontSize: 12 }}>
                        {l.sku}
                        {l.hsn_code ? ` · HSN ${l.hsn_code}` : ''}
                      </div>
                    </div>
                  ),
                },
                {
                  title: 'Qty',
                  key: 'qty',
                  align: 'right',
                  render: (_v: unknown, l: OrderLine) => `${l.qty} ${l.unit.code}`,
                },
                {
                  title: 'Dispatched / Invoiced',
                  key: 'progress',
                  render: (_v: unknown, l: OrderLine) => `${l.dispatched_qty} / ${l.invoiced_qty}`,
                },
                {
                  title: 'Unit price',
                  key: 'unit_price',
                  align: 'right',
                  render: (_v: unknown, l: OrderLine) => (
                    <div>
                      <div>{formatMoney(l.unit_price)}</div>
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                        {PRICE_SOURCE_LABELS[l.price_source] ?? l.price_source}
                      </Typography.Text>
                    </div>
                  ),
                },
                {
                  title: 'Reservation',
                  key: 'reservation',
                  render: (_v: unknown, l: OrderLine) => {
                    if (l.reservation === undefined || l.reservation === null) {
                      return <Tag>None</Tag>;
                    }
                    const tone =
                      l.reservation.status === 'active'
                        ? 'success'
                        : l.reservation.status === 'consumed'
                          ? 'info'
                          : 'warning';
                    return (
                      <div>
                        <NxStatusBadge
                          label={`${l.reservation.qty} (${l.reservation.status})`}
                          tone={tone}
                        />
                        {l.available != null && (
                          <div style={{ fontSize: 11 }}>Avail: {l.available}</div>
                        )}
                      </div>
                    );
                  },
                },
                {
                  title: 'Line total',
                  key: 'line_total',
                  align: 'right',
                  render: (_v: unknown, l: OrderLine) => (
                    <strong>{formatMoney(l.line_total)}</strong>
                  ),
                },
              ]}
            />
          </Card>
        </Col>

        <Col xs={24} lg={8}>
          <Card title="Totals" style={{ marginBottom: 16 }}>
            <OrderTotalsCard totals={order} interState={order.inter_state} />
          </Card>
          <Card title="Status history" style={{ marginBottom: 16 }}>
            <Timeline
              items={(order.history ?? []).map((h, i) => ({
                key: String(i),
                content: (
                  <div>
                    <div>
                      <strong>
                        {h.from_status !== null ? `${h.from_status} → ` : ''}
                        {h.to_status}
                      </strong>
                    </div>
                    {h.reason !== '' && <div>{h.reason}</div>}
                    <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                      {formatDateTime(h.at)}
                      {h.actor !== null ? ` · ${h.actor.name}` : ''}
                    </Typography.Text>
                  </div>
                ),
              }))}
            />
          </Card>
          {orderTransfers.length > 0 && (
            <Card title="Branch transfers" extra={<Link to={to('transfers')}>View all</Link>}>
              <Space orientation="vertical" style={{ width: '100%' }} size={8}>
                {orderTransfers.map((tr) => {
                  const tm = TRANSFER_STATUS_META[tr.status];
                  return (
                    <div key={tr.id}>
                      <Space size={6}>
                        <span>
                          {tr.from_branch.name} → {tr.to_branch.name}
                        </span>
                        <NxStatusBadge label={tm.label} tone={tm.tone} />
                      </Space>
                      {tr.reason !== '' && <div style={{ fontSize: 12 }}>{tr.reason}</div>}
                      {tr.decision_note !== '' && (
                        <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                          Note: {tr.decision_note}
                        </Typography.Text>
                      )}
                    </div>
                  );
                })}
              </Space>
            </Card>
          )}
        </Col>
      </Row>

      <Modal
        title="Cancel order"
        open={cancelOpen}
        onCancel={() => {
          setCancelOpen(false);
        }}
        onOk={() => {
          cancelMutation.mutate();
        }}
        confirmLoading={cancelMutation.isPending}
      >
        <Form form={cancelForm} layout="vertical">
          <Form.Item
            label="Reason for cancelling"
            name="reason"
            rules={[{ required: true, message: 'Enter a cancellation reason.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title={supplyMode === 'resolved' ? 'Resolve supply status' : 'Flag supply as uncertain'}
        open={supplyMode !== null}
        onCancel={() => {
          setSupplyMode(null);
        }}
        onOk={() => {
          uncertainMutation.mutate();
        }}
        confirmLoading={uncertainMutation.isPending}
      >
        <Form form={uncertainForm} layout="vertical">
          <Form.Item
            label={supplyMode === 'resolved' ? 'What was confirmed' : 'Reason'}
            name="reason"
            rules={[{ required: true, message: 'Say what you found out about the supply.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Complete handover & invoice"
        open={handoverOpen}
        onCancel={() => {
          setHandoverOpen(false);
        }}
        onOk={() => {
          handoverMutation.mutate();
        }}
        confirmLoading={handoverMutation.isPending}
      >
        <Form form={handoverForm} layout="vertical">
          <Form.Item label="Payment mode (optional for credit customers)" name="payment_mode_id">
            <Select
              allowClear
              options={(modesQuery.data ?? [])
                .filter((m) => m.active)
                .map((m) => ({ value: m.id, label: m.name }))}
            />
          </Form.Item>
          <Form.Item label="Payment amount" name="amount">
            <Input placeholder="0.00" />
          </Form.Item>
          <Form.Item label="Handover notes" name="notes">
            <Input />
          </Form.Item>
          <Form.Item name="allow_negative_stock" valuePropName="checked">
            <Checkbox>Allow negative stock if shelf is short</Checkbox>
          </Form.Item>
          {canCreditOverride && (
            <Form.Item name="override_credit_limit" valuePropName="checked">
              <Checkbox>Override credit limit if exceeded</Checkbox>
            </Form.Item>
          )}
        </Form>
      </Modal>

      <Modal
        title="Request branch transfer"
        open={transferOpen}
        onCancel={() => {
          setTransferOpen(false);
        }}
        onOk={() => {
          requestTransferMutation.mutate();
        }}
        confirmLoading={requestTransferMutation.isPending}
      >
        <Form form={transferForm} layout="vertical">
          <Form.Item
            label="Destination branch"
            name="to_branch_id"
            rules={[{ required: true, message: 'Choose a destination branch.' }]}
          >
            <Select aria-label="Destination branch" options={transferTargetOptions} />
          </Form.Item>
          <Form.Item
            label="Reason"
            name="reason"
            rules={[{ required: true, message: 'Enter a transfer reason.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Issue early invoice (R9)"
        open={earlyOpen}
        onCancel={() => {
          setEarlyOpen(false);
        }}
        onOk={() => {
          earlyInvoiceMutation.mutate();
        }}
        confirmLoading={earlyInvoiceMutation.isPending}
      >
        <Form form={earlyForm} layout="vertical">
          <Form.Item
            label="Reason for issuing early (locks branch transfers)"
            name="reason"
            rules={[{ required: true, message: 'Enter a reason.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
          {canCreditOverride && (
            <Form.Item name="override_credit_limit" valuePropName="checked">
              <Checkbox>Override credit limit if exceeded</Checkbox>
            </Form.Item>
          )}
        </Form>
      </Modal>
    </>
  );
}
