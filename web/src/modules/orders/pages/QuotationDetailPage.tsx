import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Col,
  DatePicker,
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
import type { Dayjs } from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { customerKeys, customersApi } from '@/modules/customers/api/customersApi';
import { toApiError } from '@/services/api';
import { formatDate, formatDateTime } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import { ordersApi, ordersKeys } from '../api/ordersApi';
import {
  quotationsApi,
  quotationsKeys,
  type Quotation,
  type QuotationLine,
} from '../api/quotationsApi';
import { OrderTotalsCard } from '../components/OrderShared';
import {
  PRICE_SOURCE_LABELS,
  QUOTATION_STATUS_META,
  quotationCustomerName,
  quotationLabel,
} from '../model/labels';

export function QuotationDetailPage() {
  const { quotationId = '' } = useParams<{ quotationId: string }>();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();

  const canManage = usePermission('orders.quotation.manage');
  const canApprove = usePermission('orders.quotation.approve');

  const [rejectOpen, setRejectOpen] = useState(false);
  const [convertOpen, setConvertOpen] = useState(false);
  const [rejectForm] = Form.useForm<{ reason: string }>();
  const [convertForm] = Form.useForm<{
    order_type_id: string;
    ship_to_address_id?: string;
    required_by_at?: Dayjs | null;
    notes?: string;
  }>();

  const qQuery = useQuery({
    queryKey: quotationsKeys.detail(quotationId),
    queryFn: () => quotationsApi.quotation(quotationId),
    enabled: quotationId !== '',
  });
  const typesQuery = useQuery({
    queryKey: ordersKeys.types({ active: 'true' }),
    queryFn: () => ordersApi.orderTypes({ active: 'true' }),
    enabled: convertOpen,
    staleTime: 5 * 60_000,
  });
  const customerId = qQuery.data?.customer?.id ?? '';
  const customerDetail = useQuery({
    queryKey: customerKeys.detail(customerId),
    queryFn: () => customersApi.customer(customerId),
    enabled: convertOpen && customerId !== '',
  });

  const refreshQuotation = async (updated?: Quotation) => {
    if (updated !== undefined) {
      qc.setQueryData(quotationsKeys.detail(quotationId), updated);
    }
    await qc.invalidateQueries({ queryKey: quotationsKeys.all });
  };

  const sendMutation = useMutation({
    mutationFn: () => {
      const q = qQuery.data;
      if (q === undefined) throw new Error('Quotation missing');
      return quotationsApi.sendQuotation(q.id, {
        version: q.version,
        expected_total: q.grand_total,
      });
    },
    onSuccess: async (q) => {
      await refreshQuotation(q);
      void message.success('Quotation sent.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const approveMutation = useMutation({
    mutationFn: () => {
      const q = qQuery.data;
      if (q === undefined) throw new Error('Quotation missing');
      return quotationsApi.approveQuotation(q.id, q.version);
    },
    onSuccess: async (q) => {
      await refreshQuotation(q);
      void message.success('Quotation approved.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const rejectMutation = useMutation({
    mutationFn: async () => {
      const q = qQuery.data;
      if (q === undefined) throw new Error('Quotation missing');
      const { reason } = await rejectForm.validateFields();
      return quotationsApi.rejectQuotation(q.id, q.version, reason.trim());
    },
    onSuccess: async (q) => {
      setRejectOpen(false);
      rejectForm.resetFields();
      await refreshQuotation(q);
      void message.success('Quotation rejected.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const deleteMutation = useMutation({
    mutationFn: () => quotationsApi.deleteQuotation(quotationId),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: quotationsKeys.all });
      void message.success('Draft quotation deleted.');
      void navigate(to('quotations'));
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const convertMutation = useMutation({
    mutationFn: async () => {
      const q = qQuery.data;
      if (q === undefined) throw new Error('Quotation missing');
      const vals = await convertForm.validateFields();
      return quotationsApi.convertQuotation(q.id, {
        order_type_id: vals.order_type_id,
        ship_to_address_id: vals.ship_to_address_id ?? null,
        required_by_at: vals.required_by_at ? vals.required_by_at.toISOString() : null,
        notes: vals.notes?.trim() ?? null,
        version: q.version,
      });
    },
    onSuccess: async (createdOrder) => {
      setConvertOpen(false);
      await qc.invalidateQueries({ queryKey: quotationsKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Converted to draft order.');
      void navigate(to(`orders/${createdOrder.id}`));
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  if (qQuery.isPending) {
    return <FullPageLoader label="Loading quotation" />;
  }
  if (qQuery.isError) {
    return (
      <ApiErrorState
        error={qQuery.error}
        onRetry={() => {
          void qQuery.refetch();
        }}
      />
    );
  }

  const q = qQuery.data;
  const stMeta = QUOTATION_STATUS_META[q.status];
  const addrOptions = (customerDetail.data?.addresses ?? []).map((a) => ({
    value: a.id,
    label: `${a.label !== '' ? `${a.label} — ` : ''}${a.line1}, ${a.city}`,
  }));

  return (
    <>
      <NxPageHeader
        title={quotationLabel(q)}
        description={q.branch.name}
        extra={
          <Space size={4}>
            <NxStatusBadge label={stMeta.label} tone={stMeta.tone} />
            {q.expired && q.status !== 'expired' && <Tag color="gold">Expired</Tag>}
          </Space>
        }
        actions={
          <Space wrap>
            <Button
              onClick={() => {
                void navigate(to('quotations'));
              }}
            >
              All quotations
            </Button>
            {canManage && q.status === 'draft' && (
              <Button
                onClick={() => {
                  void navigate(to(`quotations/${q.id}/edit`));
                }}
              >
                Edit draft
              </Button>
            )}
            {canManage && q.status === 'draft' && (
              <Button
                type="primary"
                loading={sendMutation.isPending}
                onClick={() => {
                  sendMutation.mutate();
                }}
              >
                Send quotation
              </Button>
            )}
            {canApprove && q.status === 'sent' && !q.expired && (
              <>
                <Button
                  type="primary"
                  loading={approveMutation.isPending}
                  onClick={() => {
                    approveMutation.mutate();
                  }}
                >
                  Approve
                </Button>
                <Button
                  danger
                  onClick={() => {
                    setRejectOpen(true);
                  }}
                >
                  Reject
                </Button>
              </>
            )}
            {canManage && q.status === 'approved' && !q.expired && (
              <Button
                type="primary"
                onClick={() => {
                  convertForm.setFieldsValue({
                    ship_to_address_id: q.ship_to?.address_id,
                    notes: q.notes,
                  });
                  setConvertOpen(true);
                }}
              >
                Convert to order
              </Button>
            )}
            <Can permission="orders.quotation.manage">
              {q.status === 'draft' && (
                <Popconfirm
                  title="Delete this draft quotation?"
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

      <Row gutter={[16, 16]}>
        <Col xs={24} lg={16}>
          <Card title="Customer & validity" style={{ marginBottom: 16 }}>
            <Descriptions size="small" column={{ xs: 1, sm: 2 }} bordered>
              <Descriptions.Item label="Customer">
                {q.customer !== null ? (
                  <Link to={to(`customers/${q.customer.id}`)}>{q.customer.name}</Link>
                ) : (
                  quotationCustomerName(q)
                )}
              </Descriptions.Item>
              <Descriptions.Item label="Quotation date">
                {formatDate(q.quotation_date)}
              </Descriptions.Item>
              <Descriptions.Item label="Valid until">{formatDate(q.valid_until)}</Descriptions.Item>
              <Descriptions.Item label="Converted order">
                {q.converted_order_id !== null ? (
                  <Link to={to(`orders/${q.converted_order_id}`)} className="nx-mono">
                    {q.converted_order_number ?? q.converted_order_id}
                  </Link>
                ) : (
                  '—'
                )}
              </Descriptions.Item>
              {q.decision_note !== '' && (
                <Descriptions.Item label="Decision note" span={2}>
                  {q.decision_note}
                </Descriptions.Item>
              )}
              {q.notes !== '' && (
                <Descriptions.Item label="Notes" span={2}>
                  {q.notes}
                </Descriptions.Item>
              )}
            </Descriptions>
          </Card>

          <Card title="Quoted items (price-locked R4)">
            <Table<QuotationLine>
              dataSource={q.lines ?? []}
              rowKey={(l) => l.id}
              pagination={false}
              size="small"
              columns={[
                {
                  title: 'Item',
                  key: 'name',
                  render: (_v: unknown, l: QuotationLine) => (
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
                  render: (_v: unknown, l: QuotationLine) => `${l.qty} ${l.unit.code}`,
                },
                {
                  title: 'Unit price',
                  key: 'price',
                  align: 'right',
                  render: (_v: unknown, l: QuotationLine) => (
                    <div>
                      <div>{formatMoney(l.unit_price)}</div>
                      <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                        {PRICE_SOURCE_LABELS[l.price_source] ?? l.price_source}
                      </Typography.Text>
                    </div>
                  ),
                },
                {
                  title: 'Line total',
                  key: 'total',
                  align: 'right',
                  render: (_v: unknown, l: QuotationLine) => (
                    <strong>{formatMoney(l.line_total)}</strong>
                  ),
                },
              ]}
            />
          </Card>
        </Col>

        <Col xs={24} lg={8}>
          <Card title="Totals" style={{ marginBottom: 16 }}>
            <OrderTotalsCard totals={q} interState={q.inter_state} />
          </Card>
          <Card title="History">
            <Timeline
              items={(q.history ?? []).map((h, i) => ({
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
        </Col>
      </Row>

      <Modal
        title="Reject quotation"
        open={rejectOpen}
        onCancel={() => {
          setRejectOpen(false);
        }}
        onOk={() => {
          rejectMutation.mutate();
        }}
        confirmLoading={rejectMutation.isPending}
      >
        <Form form={rejectForm} layout="vertical">
          <Form.Item
            label="Reason"
            name="reason"
            rules={[{ required: true, message: 'Enter a rejection reason.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
        </Form>
      </Modal>

      <Modal
        title="Convert quotation to bulk order"
        open={convertOpen}
        onCancel={() => {
          setConvertOpen(false);
        }}
        onOk={() => {
          convertMutation.mutate();
        }}
        confirmLoading={convertMutation.isPending}
      >
        <Form form={convertForm} layout="vertical">
          <Form.Item
            label="Order type"
            name="order_type_id"
            rules={[{ required: true, message: 'Choose an order type.' }]}
          >
            <Select
              aria-label="Order type"
              options={(typesQuery.data?.items ?? []).map((t) => ({
                value: t.id,
                label: t.name,
              }))}
            />
          </Form.Item>
          {q.customer !== null && (
            <Form.Item label="Ship-to address" name="ship_to_address_id">
              <Select allowClear options={addrOptions} />
            </Form.Item>
          )}
          <Form.Item label="Required by" name="required_by_at">
            <DatePicker showTime style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item label="Notes" name="notes">
            <Input />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
