import { DeleteOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  DatePicker,
  Flex,
  Form,
  Input,
  Radio,
  Row,
  Select,
  Space,
  Table,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';
import { useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { applyServerFieldErrors } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { customerKeys, customersApi } from '@/modules/customers/api/customersApi';
import { CustomerPicker, type ChosenCustomer } from '@/modules/pos/components/CustomerPicker';
import type { PricedVariant } from '@/modules/pricing/api/pricingApi';
import { VariantPicker } from '@/modules/pricing/components/VariantPicker';
import { ApiError, toApiError } from '@/services/api';
import { formatMoney } from '@/utils/money';
import { ordersApi, ordersKeys, type Order, type OrderLineInput } from '../api/ordersApi';
import { OrderTotalsCard } from '../components/OrderShared';
import { orderLabel, PRICE_SOURCE_LABELS } from '../model/labels';

interface DraftLineRow {
  key: string;
  id?: string | undefined;
  variant: PricedVariant | null;
  qty: string;
  discountKind: 'none' | 'percent' | 'amount';
  discountValue: string;
  unitPriceOverride: string;
  resetPrice: boolean;
}

const emptyRow = (): DraftLineRow => ({
  key: crypto.randomUUID(),
  variant: null,
  qty: '1',
  discountKind: 'none',
  discountValue: '',
  unitPriceOverride: '',
  resetPrice: false,
});

function initialRowsFor(order: Order | undefined): DraftLineRow[] {
  if (order === undefined || (order.lines?.length ?? 0) === 0) {
    return [emptyRow()];
  }
  return (order.lines ?? []).map((l) => {
    const hasPct = Number(l.discount_percent) > 0;
    const hasAmt = !hasPct && Number(l.discount) > 0;
    return {
      key: l.id,
      id: l.id,
      variant: {
        id: l.variant_id,
        product_id: l.variant_id,
        product_name: l.name,
        name: '',
        sku: l.sku,
        unit_code: l.unit.code,
      },
      qty: l.qty,
      discountKind: hasPct ? 'percent' : hasAmt ? 'amount' : 'none',
      discountValue: hasPct ? l.discount_percent : hasAmt ? l.discount : '',
      unitPriceOverride: l.price_overridden ? l.unit_price : '',
      resetPrice: false,
    };
  });
}

function toLineInput(row: DraftLineRow): OrderLineInput | null {
  if (row.variant === null) {
    return null;
  }
  const input: OrderLineInput = {
    variant_id: row.variant.id,
    qty: row.qty.trim() === '' ? '0' : row.qty.trim(),
  };
  if (row.id !== undefined) {
    input.id = row.id;
  }
  if (row.resetPrice) {
    input.reset_price = true;
  } else if (row.unitPriceOverride.trim() !== '') {
    input.unit_price = row.unitPriceOverride.trim();
  }
  if (row.discountKind === 'percent' && row.discountValue.trim() !== '') {
    input.discount_percent = row.discountValue.trim();
  } else if (row.discountKind === 'amount' && row.discountValue.trim() !== '') {
    input.discount_amount = row.discountValue.trim();
  }
  return input;
}

function OrderEditorForm({
  existing,
  defaultBranchId,
  defaultTypeId,
}: {
  existing: Order | undefined;
  defaultBranchId: string;
  defaultTypeId: string;
}) {
  const editing = existing !== undefined;
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();

  const canDiscount = usePermission('orders.discount.apply');
  const canOverridePrice = usePermission('orders.price.override');
  const canCreditOverride = usePermission('billing.credit.override');

  const [form] = Form.useForm<{
    order_type_id?: string;
    branch_id?: string;
    customer_name?: string;
    customer_phone?: string;
    ship_to_address_id?: string;
    required_by_at?: Dayjs | null;
    notes?: string;
  }>();

  const [orderTypeId, setOrderTypeId] = useState<string>(existing?.type.id ?? defaultTypeId);
  const [branchId, setBranchId] = useState<string>(existing?.branch.id ?? defaultBranchId);
  const [customer, setCustomer] = useState<ChosenCustomer | null>(
    existing?.customer === undefined || existing.customer === null
      ? null
      : { id: existing.customer.id, name: existing.customer.name, approved: true },
  );
  const [rows, setRows] = useState<DraftLineRow[]>(() => initialRowsFor(existing));
  const [bannerError, setBannerError] = useState<string | null>(null);
  const [creditOffer, setCreditOffer] = useState<{ order: Order; msg: string } | null>(null);

  const branches = useMyBranches();
  const typesQuery = useQuery({
    queryKey: ordersKeys.types({ active: 'true' }),
    queryFn: () => ordersApi.orderTypes({ active: 'true' }),
    staleTime: 5 * 60_000,
  });
  const customerDetail = useQuery({
    queryKey: customerKeys.detail(customer?.id ?? ''),
    queryFn: () => customersApi.customer(customer?.id ?? ''),
    enabled: customer !== null,
  });

  const effectiveBranchId = branchId !== '' ? branchId : (branches.data?.[0]?.id ?? '');
  const effectiveTypeId = orderTypeId !== '' ? orderTypeId : (typesQuery.data?.items[0]?.id ?? '');
  const isDraft = !editing || existing.status === 'draft';
  const selectedType = (typesQuery.data?.items ?? []).find((t) => t.id === effectiveTypeId);

  const validLines = rows.map(toLineInput).filter((x): x is OrderLineInput => x !== null);
  const quoteQuery = useQuery({
    queryKey: ['orders', 'quote', effectiveBranchId, customer?.id ?? null, validLines] as const,
    queryFn: () =>
      ordersApi.quote({
        branch_id: effectiveBranchId,
        customer_id: customer?.id ?? null,
        lines: validLines,
      }),
    enabled: effectiveBranchId !== '' && validLines.length > 0 && isDraft,
  });

  const saveMutation = useMutation({
    mutationFn: async ({ confirmAfter }: { confirmAfter: boolean }) => {
      setBannerError(null);
      setCreditOffer(null);
      const vals = await form.validateFields();
      if (validLines.length === 0) {
        throw new Error('Add at least one product line.');
      }
      const reqBy = vals.required_by_at ? vals.required_by_at.toISOString() : null;
      let saved: Order;
      if (!editing) {
        saved = await ordersApi.createOrder({
          order_type_id: effectiveTypeId,
          branch_id: effectiveBranchId,
          customer_id: customer?.id ?? null,
          customer_name: vals.customer_name?.trim() || undefined,
          customer_phone: vals.customer_phone?.trim() || null,
          ship_to_address_id: vals.ship_to_address_id ?? null,
          required_by_at: reqBy,
          notes: vals.notes?.trim() ?? '',
          lines: validLines,
        });
      } else {
        saved = await ordersApi.updateOrder(existing.id, {
          version: existing.version,
          ...(isDraft
            ? {
                order_type_id: effectiveTypeId,
                branch_id: effectiveBranchId,
                customer_id: customer?.id ?? null,
                customer_name: vals.customer_name?.trim() ?? '',
                customer_phone: vals.customer_phone?.trim() || null,
              }
            : {}),
          ship_to_address_id: vals.ship_to_address_id ?? null,
          required_by_at: reqBy,
          notes: vals.notes?.trim() ?? '',
          lines: validLines,
        });
      }
      if (confirmAfter && saved.status === 'draft') {
        try {
          saved = await ordersApi.confirmOrder(saved.id, {
            version: saved.version,
            expected_total: quoteQuery.data?.grand_total ?? saved.grand_total,
          });
        } catch (err) {
          if (
            err instanceof ApiError &&
            err.code === 'CREDIT_LIMIT_EXCEEDED' &&
            canCreditOverride
          ) {
            setCreditOffer({ order: saved, msg: err.message });
            return null;
          }
          if (err instanceof ApiError && err.code === 'PRICE_CHANGED') {
            await quoteQuery.refetch();
            void message.warning('Prices changed; saved as draft with updated quote.');
            return saved;
          }
          throw err;
        }
      }
      return saved;
    },
    onSuccess: async (saved) => {
      if (saved === null) {
        return;
      }
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success(editing ? 'Order saved.' : 'Order created.');
      void navigate(to(`orders/${saved.id}`));
    },
    onError: (err) => {
      const unknown = applyServerFieldErrors(form, err, [
        'order_type_id',
        'branch_id',
        'customer_id',
        'customer_name',
        'customer_phone',
        'ship_to_address_id',
        'required_by_at',
        'notes',
      ]);
      if (unknown.length > 0) {
        setBannerError(unknown.join(' '));
      } else {
        setBannerError(toApiError(err).message);
      }
    },
  });

  const overrideConfirm = useMutation({
    mutationFn: (o: Order) =>
      ordersApi.confirmOrder(o.id, {
        version: o.version,
        expected_total: o.grand_total,
        override_credit_limit: true,
      }),
    onSuccess: async (confirmed) => {
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Order confirmed with credit override.');
      void navigate(to(`orders/${confirmed.id}`));
    },
    onError: (err) => {
      setBannerError(toApiError(err).message);
    },
  });

  const quoteLines = quoteQuery.data?.lines ?? [];
  const addrOptions = (customerDetail.data?.addresses ?? []).map((a) => ({
    value: a.id,
    label: `${a.label !== '' ? `${a.label} — ` : ''}${a.line1}, ${a.city} (${a.state})`,
  }));

  return (
    <>
      <NxPageHeader
        title={editing ? `Edit ${orderLabel(existing)}` : 'New order'}
        description={
          isDraft
            ? 'Quote items using bulk pricing rules, save as a draft, or confirm to reserve stock.'
            : 'Confirmed order: existing line prices stay locked (R4); editing lines updates stock reservations.'
        }
        actions={
          <Button
            onClick={() => {
              void navigate(editing ? to(`orders/${existing.id}`) : to('orders'));
            }}
          >
            Back
          </Button>
        }
      />

      {bannerError !== null && (
        <Alert type="error" showIcon title={bannerError} style={{ marginBottom: 16 }} />
      )}

      {creditOffer !== null && (
        <Alert
          type="warning"
          showIcon
          title="Customer credit limit exceeded"
          description={creditOffer.msg}
          style={{ marginBottom: 16 }}
          action={
            <Space>
              <Button
                size="small"
                onClick={() => {
                  void navigate(to(`orders/${creditOffer.order.id}`));
                }}
              >
                Keep as draft
              </Button>
              <Button
                size="small"
                type="primary"
                loading={overrideConfirm.isPending}
                onClick={() => {
                  overrideConfirm.mutate(creditOffer.order);
                }}
              >
                Override credit limit & confirm
              </Button>
            </Space>
          }
        />
      )}

      <Form
        form={form}
        layout="vertical"
        initialValues={
          editing
            ? {
                order_type_id: existing.type.id,
                branch_id: existing.branch.id,
                customer_name: existing.customer_name,
                customer_phone: existing.customer_phone ?? '',
                ship_to_address_id: existing.ship_to?.address_id,
                required_by_at:
                  existing.required_by_at !== null ? dayjs(existing.required_by_at) : null,
                notes: existing.notes,
              }
            : {
                order_type_id: effectiveTypeId || undefined,
                branch_id: effectiveBranchId || undefined,
              }
        }
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} lg={16}>
            <Card title="Order header" style={{ marginBottom: 16 }}>
              <Row gutter={12}>
                <Col xs={24} md={12}>
                  <Form.Item label="Order type">
                    <Select
                      aria-label="Order type"
                      disabled={!isDraft}
                      value={effectiveTypeId || undefined}
                      options={(typesQuery.data?.items ?? []).map((t) => ({
                        value: t.id,
                        label: t.name,
                      }))}
                      onChange={(v) => {
                        setOrderTypeId(v);
                        form.setFieldValue('order_type_id', v);
                      }}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item label="Branch">
                    <Select
                      aria-label="Branch"
                      disabled={!isDraft}
                      value={effectiveBranchId || undefined}
                      options={(branches.data ?? []).map((b) => ({
                        value: b.id,
                        label: b.name,
                      }))}
                      onChange={(v) => {
                        setBranchId(v);
                        form.setFieldValue('branch_id', v);
                      }}
                    />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item label="Customer">
                    {isDraft ? (
                      <CustomerPicker
                        value={customer}
                        placeholder={
                          selectedType?.requires_customer
                            ? 'Select an approved business customer'
                            : 'Walk-in or search customer'
                        }
                        onChange={(c) => {
                          setCustomer(c);
                          form.setFieldValue('ship_to_address_id', undefined);
                        }}
                      />
                    ) : (
                      <Input value={existing.customer?.name ?? existing.customer_name} disabled />
                    )}
                  </Form.Item>
                </Col>
                {customer === null && isDraft && (
                  <>
                    <Col xs={12} md={6}>
                      <Form.Item label="Customer name" name="customer_name">
                        <Input placeholder="Walk-in name" />
                      </Form.Item>
                    </Col>
                    <Col xs={12} md={6}>
                      <Form.Item label="Phone" name="customer_phone">
                        <Input placeholder="+91..." />
                      </Form.Item>
                    </Col>
                  </>
                )}
                {customer !== null && (
                  <Col xs={24} md={12}>
                    <Form.Item label="Ship-to address" name="ship_to_address_id">
                      <Select
                        allowClear
                        placeholder={
                          selectedType?.requires_delivery
                            ? 'Required before confirming delivery'
                            : 'Optional delivery address'
                        }
                        options={addrOptions}
                      />
                    </Form.Item>
                  </Col>
                )}
                <Col xs={24} md={12}>
                  <Form.Item label="Required by" name="required_by_at">
                    <DatePicker showTime style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item label="Notes" name="notes">
                    <Input placeholder="Delivery instructions or PO reference" />
                  </Form.Item>
                </Col>
              </Row>
            </Card>

            <Card
              title="Order lines"
              extra={
                <Button
                  size="small"
                  icon={<PlusOutlined />}
                  onClick={() => {
                    setRows((prev) => [...prev, emptyRow()]);
                  }}
                >
                  Add line
                </Button>
              }
            >
              <Table<DraftLineRow>
                dataSource={rows}
                rowKey={(r) => r.key}
                pagination={false}
                size="small"
                columns={[
                  {
                    title: 'Product / Variant',
                    key: 'variant',
                    render: (_v, row, idx) =>
                      row.id !== undefined && row.variant !== null ? (
                        <div>
                          <strong>{row.variant.product_name}</strong>
                          <div className="nx-mono" style={{ fontSize: 12 }}>
                            {row.variant.sku}
                          </div>
                        </div>
                      ) : (
                        <VariantPicker
                          value={row.variant}
                          onChange={(variant) => {
                            setRows((prev) =>
                              prev.map((r, i) => (i === idx ? { ...r, variant } : r)),
                            );
                          }}
                        />
                      ),
                  },
                  {
                    title: 'Qty',
                    key: 'qty',
                    width: 110,
                    render: (_v, row, idx) => (
                      <Input
                        aria-label={`Qty row ${idx + 1}`}
                        value={row.qty}
                        onChange={(e) => {
                          const qty = e.target.value;
                          setRows((prev) => prev.map((r, i) => (i === idx ? { ...r, qty } : r)));
                        }}
                      />
                    ),
                  },
                  ...(canOverridePrice
                    ? [
                        {
                          title: 'Price override',
                          key: 'price',
                          width: 150,
                          render: (_v: unknown, row: DraftLineRow, idx: number) => (
                            <Space size={4}>
                              <Input
                                aria-label={`Price row ${idx + 1}`}
                                placeholder="Auto"
                                disabled={row.id !== undefined && !isDraft}
                                value={row.unitPriceOverride}
                                onChange={(e) => {
                                  const val = e.target.value;
                                  setRows((prev) =>
                                    prev.map((r, i) =>
                                      i === idx
                                        ? { ...r, unitPriceOverride: val, resetPrice: false }
                                        : r,
                                    ),
                                  );
                                }}
                              />
                              {row.unitPriceOverride !== '' && isDraft && (
                                <Button
                                  size="small"
                                  onClick={() => {
                                    setRows((prev) =>
                                      prev.map((r, i) =>
                                        i === idx
                                          ? { ...r, unitPriceOverride: '', resetPrice: true }
                                          : r,
                                      ),
                                    );
                                  }}
                                >
                                  Reset
                                </Button>
                              )}
                            </Space>
                          ),
                        },
                      ]
                    : []),
                  ...(canDiscount
                    ? [
                        {
                          title: 'Discount',
                          key: 'discount',
                          width: 170,
                          render: (_v: unknown, row: DraftLineRow, idx: number) => (
                            <Space size={4}>
                              <Radio.Group
                                size="small"
                                disabled={row.id !== undefined && !isDraft}
                                value={row.discountKind}
                                onChange={(e) => {
                                  const kind = e.target.value as DraftLineRow['discountKind'];
                                  setRows((prev) =>
                                    prev.map((r, i) =>
                                      i === idx
                                        ? {
                                            ...r,
                                            discountKind: kind,
                                            discountValue: kind === 'none' ? '' : r.discountValue,
                                          }
                                        : r,
                                    ),
                                  );
                                }}
                              >
                                <Radio.Button value="none">None</Radio.Button>
                                <Radio.Button value="percent">%</Radio.Button>
                                <Radio.Button value="amount">₹</Radio.Button>
                              </Radio.Group>
                              {row.discountKind !== 'none' && (
                                <Input
                                  aria-label={`Discount row ${idx + 1}`}
                                  style={{ width: 72 }}
                                  disabled={row.id !== undefined && !isDraft}
                                  value={row.discountValue}
                                  onChange={(e) => {
                                    const v = e.target.value;
                                    setRows((prev) =>
                                      prev.map((r, i) =>
                                        i === idx ? { ...r, discountValue: v } : r,
                                      ),
                                    );
                                  }}
                                />
                              )}
                            </Space>
                          ),
                        },
                      ]
                    : []),
                  {
                    title: 'Quote',
                    key: 'quote',
                    align: 'right' as const,
                    render: (_v, row) => {
                      const q = quoteLines.find((l) => l.variant_id === row.variant?.id);
                      if (q === undefined) {
                        return <Typography.Text type="secondary">—</Typography.Text>;
                      }
                      return (
                        <div>
                          <div>{formatMoney(q.line_total)}</div>
                          <Typography.Text type="secondary" style={{ fontSize: 11 }}>
                            {formatMoney(q.unit_price)} ·{' '}
                            {PRICE_SOURCE_LABELS[q.price_source] ?? q.price_source}
                          </Typography.Text>
                        </div>
                      );
                    },
                  },
                  {
                    title: '',
                    key: 'remove',
                    width: 48,
                    render: (_v, _r, idx) => (
                      <Button
                        size="small"
                        type="text"
                        danger
                        icon={<DeleteOutlined />}
                        disabled={rows.length === 1}
                        onClick={() => {
                          setRows((prev) => prev.filter((_, i) => i !== idx));
                        }}
                      />
                    ),
                  },
                ]}
              />
            </Card>
          </Col>

          <Col xs={24} lg={8}>
            <Card title="Quote & totals" style={{ marginBottom: 16 }}>
              {quoteQuery.data !== undefined ? (
                <OrderTotalsCard
                  totals={quoteQuery.data}
                  interState={quoteQuery.data.inter_state}
                />
              ) : !isDraft ? (
                <OrderTotalsCard totals={existing} interState={existing.inter_state} />
              ) : (
                <Typography.Text type="secondary">
                  Add products and select a branch to see live GST pricing.
                </Typography.Text>
              )}
              {quoteQuery.isError && (
                <Alert
                  type="warning"
                  showIcon
                  title={toApiError(quoteQuery.error).message}
                  style={{ marginTop: 12 }}
                />
              )}
              <Flex gap={8} wrap style={{ marginTop: 16 }}>
                <Button
                  loading={saveMutation.isPending}
                  onClick={() => {
                    saveMutation.mutate({ confirmAfter: false });
                  }}
                >
                  {isDraft ? 'Save draft' : 'Save changes'}
                </Button>
                {isDraft && (
                  <Button
                    type="primary"
                    loading={saveMutation.isPending}
                    onClick={() => {
                      saveMutation.mutate({ confirmAfter: true });
                    }}
                  >
                    Save & confirm
                  </Button>
                )}
              </Flex>
            </Card>
          </Col>
        </Row>
      </Form>
    </>
  );
}

export function OrderFormPage() {
  const { orderId } = useParams<{ orderId: string }>();
  const editing = orderId !== undefined;

  const branches = useMyBranches();
  const typesQuery = useQuery({
    queryKey: ordersKeys.types({ active: 'true' }),
    queryFn: () => ordersApi.orderTypes({ active: 'true' }),
    staleTime: 5 * 60_000,
  });
  const existingQuery = useQuery({
    queryKey: ordersKeys.detail(orderId ?? ''),
    queryFn: () => ordersApi.order(orderId ?? ''),
    enabled: editing,
  });

  if (editing && existingQuery.isPending) {
    return <FullPageLoader label="Loading order" />;
  }
  if (editing && existingQuery.isError) {
    return (
      <ApiErrorState
        error={existingQuery.error}
        onRetry={() => {
          void existingQuery.refetch();
        }}
      />
    );
  }

  return (
    <OrderEditorForm
      key={existingQuery.data?.id ?? 'new'}
      existing={existingQuery.data}
      defaultBranchId={branches.data?.[0]?.id ?? ''}
      defaultTypeId={typesQuery.data?.items[0]?.id ?? ''}
    />
  );
}
