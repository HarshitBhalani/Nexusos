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
import type { OrderLineInput } from '../api/ordersApi';
import { quotationsApi, quotationsKeys, type Quotation } from '../api/quotationsApi';
import { OrderTotalsCard } from '../components/OrderShared';
import { PRICE_SOURCE_LABELS, quotationLabel } from '../model/labels';

interface DraftQuoteRow {
  key: string;
  id?: string | undefined;
  variant: PricedVariant | null;
  qty: string;
  discountKind: 'none' | 'percent' | 'amount';
  discountValue: string;
  unitPriceOverride: string;
  resetPrice: boolean;
}

const emptyRow = (): DraftQuoteRow => ({
  key: crypto.randomUUID(),
  variant: null,
  qty: '1',
  discountKind: 'none',
  discountValue: '',
  unitPriceOverride: '',
  resetPrice: false,
});

function initialRowsFor(q: Quotation | undefined): DraftQuoteRow[] {
  if (q === undefined || (q.lines?.length ?? 0) === 0) {
    return [emptyRow()];
  }
  return (q.lines ?? []).map((l) => {
    const pct = l.discount_percent ?? '0';
    const hasPct = Number(pct) > 0;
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
      discountValue: hasPct ? pct : hasAmt ? l.discount : '',
      unitPriceOverride: l.price_overridden ? l.unit_price : '',
      resetPrice: false,
    };
  });
}

function toLineInput(row: DraftQuoteRow): OrderLineInput | null {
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

function QuotationEditorForm({
  existing,
  defaultBranchId,
}: {
  existing: Quotation | undefined;
  defaultBranchId: string;
}) {
  const editing = existing !== undefined;
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();

  const canDiscount = usePermission('orders.discount.apply');
  const canOverridePrice = usePermission('orders.price.override');

  const [form] = Form.useForm<{
    branch_id?: string;
    customer_name?: string;
    customer_phone?: string;
    ship_to_address_id?: string;
    valid_until?: Dayjs | null;
    notes?: string;
  }>();

  const [branchId, setBranchId] = useState<string>(existing?.branch.id ?? defaultBranchId);
  const [customer, setCustomer] = useState<ChosenCustomer | null>(
    existing?.customer === undefined || existing.customer === null
      ? null
      : { id: existing.customer.id, name: existing.customer.name, approved: true },
  );
  const [rows, setRows] = useState<DraftQuoteRow[]>(() => initialRowsFor(existing));
  const [bannerError, setBannerError] = useState<string | null>(null);

  const branches = useMyBranches();
  const customerDetail = useQuery({
    queryKey: customerKeys.detail(customer?.id ?? ''),
    queryFn: () => customersApi.customer(customer?.id ?? ''),
    enabled: customer !== null,
  });

  const effectiveBranchId = branchId !== '' ? branchId : (branches.data?.[0]?.id ?? '');
  const validLines = rows.map(toLineInput).filter((x): x is OrderLineInput => x !== null);
  const quoteQuery = useQuery({
    queryKey: ['quotations', 'quote', effectiveBranchId, customer?.id ?? null, validLines] as const,
    queryFn: () =>
      quotationsApi.quote({
        branch_id: effectiveBranchId,
        customer_id: customer?.id ?? null,
        lines: validLines,
      }),
    enabled: effectiveBranchId !== '' && validLines.length > 0,
  });

  const saveMutation = useMutation({
    mutationFn: async ({ sendAfter }: { sendAfter: boolean }) => {
      setBannerError(null);
      const vals = await form.validateFields();
      if (validLines.length === 0) {
        throw new Error('Add at least one product line.');
      }
      const validUntil = vals.valid_until ? vals.valid_until.format('YYYY-MM-DD') : null;
      let saved: Quotation;
      if (!editing) {
        saved = await quotationsApi.createQuotation({
          branch_id: effectiveBranchId,
          customer_id: customer?.id ?? null,
          customer_name: vals.customer_name?.trim() || undefined,
          customer_phone: vals.customer_phone?.trim() || null,
          ship_to_address_id: vals.ship_to_address_id ?? null,
          valid_until: validUntil,
          notes: vals.notes?.trim() ?? '',
          lines: validLines,
        });
      } else {
        saved = await quotationsApi.updateQuotation(existing.id, {
          version: existing.version,
          branch_id: effectiveBranchId,
          customer_id: customer?.id ?? null,
          customer_name: vals.customer_name?.trim() ?? '',
          customer_phone: vals.customer_phone?.trim() || null,
          ship_to_address_id: vals.ship_to_address_id ?? null,
          valid_until: validUntil,
          notes: vals.notes?.trim() ?? '',
          lines: validLines,
        });
      }
      if (sendAfter) {
        try {
          saved = await quotationsApi.sendQuotation(saved.id, {
            version: saved.version,
            expected_total: quoteQuery.data?.grand_total ?? saved.grand_total,
          });
        } catch (err) {
          if (err instanceof ApiError && err.code === 'PRICE_CHANGED') {
            await quoteQuery.refetch();
            void message.warning('Prices updated; saved as draft.');
            return saved;
          }
          throw err;
        }
      }
      return saved;
    },
    onSuccess: async (saved) => {
      await qc.invalidateQueries({ queryKey: quotationsKeys.all });
      void message.success(editing ? 'Quotation saved.' : 'Quotation created.');
      void navigate(to(`quotations/${saved.id}`));
    },
    onError: (err) => {
      const unknown = applyServerFieldErrors(form, err, [
        'branch_id',
        'customer_id',
        'customer_name',
        'customer_phone',
        'ship_to_address_id',
        'valid_until',
        'notes',
      ]);
      if (unknown.length > 0) {
        setBannerError(unknown.join(' '));
      } else {
        setBannerError(toApiError(err).message);
      }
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
        title={editing ? `Edit ${quotationLabel(existing)}` : 'New quotation'}
        description="Draft a quotation with bulk pricing rules; send to allocate QT number."
        actions={
          <Button
            onClick={() => {
              void navigate(editing ? to(`quotations/${existing.id}`) : to('quotations'));
            }}
          >
            Back
          </Button>
        }
      />

      {bannerError !== null && (
        <Alert type="error" showIcon title={bannerError} style={{ marginBottom: 16 }} />
      )}

      <Form
        form={form}
        layout="vertical"
        initialValues={
          editing
            ? {
                branch_id: existing.branch.id,
                customer_name: existing.customer_name,
                customer_phone: existing.customer_phone ?? '',
                ship_to_address_id: existing.ship_to?.address_id,
                valid_until: dayjs(existing.valid_until),
                notes: existing.notes,
              }
            : {
                branch_id: effectiveBranchId || undefined,
                valid_until: dayjs().add(14, 'day'),
              }
        }
      >
        <Row gutter={[16, 16]}>
          <Col xs={24} lg={16}>
            <Card title="Quotation details" style={{ marginBottom: 16 }}>
              <Row gutter={12}>
                <Col xs={24} md={12}>
                  <Form.Item label="Branch">
                    <Select
                      aria-label="Branch"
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
                  <Form.Item label="Valid until" name="valid_until">
                    <DatePicker style={{ width: '100%' }} />
                  </Form.Item>
                </Col>
                <Col xs={24} md={12}>
                  <Form.Item label="Customer">
                    <CustomerPicker
                      value={customer}
                      placeholder="Registered or prospective walk-in customer"
                      onChange={(c) => {
                        setCustomer(c);
                        form.setFieldValue('ship_to_address_id', undefined);
                      }}
                    />
                  </Form.Item>
                </Col>
                {customer === null ? (
                  <>
                    <Col xs={12} md={6}>
                      <Form.Item label="Customer name" name="customer_name">
                        <Input placeholder="Customer name" />
                      </Form.Item>
                    </Col>
                    <Col xs={12} md={6}>
                      <Form.Item label="Phone" name="customer_phone">
                        <Input placeholder="+91..." />
                      </Form.Item>
                    </Col>
                  </>
                ) : (
                  <Col xs={24} md={12}>
                    <Form.Item label="Ship-to address" name="ship_to_address_id">
                      <Select allowClear placeholder="Optional address" options={addrOptions} />
                    </Form.Item>
                  </Col>
                )}
                <Col span={24}>
                  <Form.Item label="Notes" name="notes">
                    <Input placeholder="Payment terms or delivery notes" />
                  </Form.Item>
                </Col>
              </Row>
            </Card>

            <Card
              title="Quoted items"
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
              <Table<DraftQuoteRow>
                dataSource={rows}
                rowKey={(r) => r.key}
                pagination={false}
                size="small"
                columns={[
                  {
                    title: 'Product / Variant',
                    key: 'variant',
                    render: (_v, row, idx) => (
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
                          width: 140,
                          render: (_v: unknown, row: DraftQuoteRow, idx: number) => (
                            <Space size={4}>
                              <Input
                                aria-label={`Price row ${idx + 1}`}
                                placeholder="Auto"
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
                              {row.unitPriceOverride !== '' && (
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
                          render: (_v: unknown, row: DraftQuoteRow, idx: number) => (
                            <Space size={4}>
                              <Radio.Group
                                size="small"
                                value={row.discountKind}
                                onChange={(e) => {
                                  const kind = e.target.value as DraftQuoteRow['discountKind'];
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
            <Card title="Quote totals">
              {quoteQuery.data !== undefined ? (
                <OrderTotalsCard
                  totals={quoteQuery.data}
                  interState={quoteQuery.data.inter_state}
                />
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
                    saveMutation.mutate({ sendAfter: false });
                  }}
                >
                  Save draft
                </Button>
                <Button
                  type="primary"
                  loading={saveMutation.isPending}
                  onClick={() => {
                    saveMutation.mutate({ sendAfter: true });
                  }}
                >
                  Save & send
                </Button>
              </Flex>
            </Card>
          </Col>
        </Row>
      </Form>
    </>
  );
}

export function QuotationFormPage() {
  const { quotationId } = useParams<{ quotationId: string }>();
  const editing = quotationId !== undefined;
  const branches = useMyBranches();

  const existingQuery = useQuery({
    queryKey: quotationsKeys.detail(quotationId ?? ''),
    queryFn: () => quotationsApi.quotation(quotationId ?? ''),
    enabled: editing,
  });

  if (editing && existingQuery.isPending) {
    return <FullPageLoader label="Loading quotation" />;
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
    <QuotationEditorForm
      key={existingQuery.data?.id ?? 'new'}
      existing={existingQuery.data}
      defaultBranchId={branches.data?.[0]?.id ?? ''}
    />
  );
}
