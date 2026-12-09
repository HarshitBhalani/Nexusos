import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  DatePicker,
  Empty,
  Flex,
  Form,
  Input,
  Row,
  Select,
  Table,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useEffect, useRef, useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { BranchSelect } from '@/modules/inventory/components/BranchSelect';
import { CustomerPicker, type ChosenCustomer } from '@/modules/pos/components/CustomerPicker';
import { ApiError, fieldErrors } from '@/services/api';
import { formatDate } from '@/utils/dates';
import { cmp, isNegative, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys, type Invoice, type ReceiptInput } from '../api/billingApi';
import { allocatedTotal, allocateOldestFirst } from '../model/labels';

const AMOUNT = /^[0-9]{1,12}(\.[0-9]{1,2})?$/;
const clean = (v: string | undefined) => (v ?? '').trim().replace(/,/g, '');
const validAmount = (v: string) => AMOUNT.test(v) && cmp(v, '0') > 0;

const amountRule = {
  validator: (_r: unknown, value: string | undefined) =>
    validAmount(clean(value))
      ? Promise.resolve()
      : Promise.reject(new Error('Enter an amount above zero, like 1000 or 1250.50.')),
};

interface Values {
  customer: ChosenCustomer | null;
  branch_id: string | undefined;
  payment_mode_id: string | undefined;
  amount: string;
  received_on: Dayjs;
  reference: string;
  notes: string;
}

// customer_id errors go to the alert: the form field is the picker, named `customer`.
const FORM_FIELDS = ['branch_id', 'payment_mode_id', 'amount', 'received_on', 'reference', 'notes'];

function newKey(): string {
  return crypto.randomUUID();
}

export function RecordPaymentPage() {
  const [search] = useSearchParams();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [form] = Form.useForm<Values>();
  const prefillCustomer = search.get('customer_id');
  const prefillInvoice = search.get('invoice_id');
  // null until the user touches an allocation; until then the invoice we came from is prefilled.
  const [edited, setAllocs] = useState<Record<string, string> | null>(null);
  const [rowErrors, setRowErrors] = useState<Record<string, string>>({});
  const [formError, setFormError] = useState<string[]>([]);
  // One idempotency key per distinct request body: a resend of the same receipt (double
  // click, retry after a dropped connection) reuses it, so the money is recorded once.
  const attempt = useRef<{ body: string; key: string } | null>(null);

  const customer: ChosenCustomer | null | undefined = Form.useWatch('customer', form);
  const amount = clean(Form.useWatch('amount', form));
  const customerId = customer?.id;

  const modes = useQuery({ queryKey: billingKeys.paymentModes, queryFn: billingApi.paymentModes });
  const activeModes = (modes.data ?? []).filter((m) => m.active);

  const openParams: Record<string, string> = {
    customer_id: customerId ?? '',
    status: 'finalised',
    payment_status: 'unpaid,partial',
    sort: 'invoice_date',
    page_size: '100',
  };
  const open = useQuery({
    queryKey: billingKeys.invoices(openParams),
    queryFn: () => billingApi.invoices(openParams),
    enabled: customerId !== undefined,
  });
  const invoices: Invoice[] = (open.data?.items ?? []).filter((i) => cmp(i.amount_due, '0') > 0);

  // Arriving from an invoice: apply its amount due to it and fill the amount, once.
  const fromInvoice =
    prefillInvoice === null ? undefined : invoices.find((i) => i.id === prefillInvoice);
  const allocs: Record<string, string> =
    edited ?? (fromInvoice === undefined ? {} : { [fromInvoice.id]: fromInvoice.amount_due });
  const prefilled = useRef(false);
  useEffect(() => {
    if (!prefilled.current && fromInvoice !== undefined) {
      prefilled.current = true;
      form.setFieldValue('amount', fromInvoice.amount_due);
    }
  }, [fromInvoice, form]);

  const applied = allocatedTotal(allocs, (v) => AMOUNT.test(v));
  const amountValid = validAmount(amount);
  const advance = amountValid ? sub(amount, applied) : null;
  const overApplied = advance !== null && isNegative(advance);

  const record = useMutation({
    mutationFn: (input: { body: ReceiptInput; key: string }) =>
      billingApi.recordReceipt(input.body, input.key),
    onSuccess: async (payment) => {
      void message.success(`Payment ${payment.number ?? ''} recorded.`);
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void navigate(to(`billing/payments/${payment.id}`), { replace: true });
    },
    onError: (error, input) => {
      applyServerFieldErrors(form, error, FORM_FIELDS);
      const fields = error instanceof ApiError ? fieldErrors(error) : {};
      const perRow: Record<string, string> = {};
      const general: string[] = [];
      for (const [field, msg] of Object.entries(fields)) {
        const m = /^allocations\[(\d+)\]/.exec(field);
        const target = m === null ? undefined : input.body.allocations[Number(m[1])];
        if (target !== undefined) {
          perRow[target.invoice_id] = msg;
        } else if (!FORM_FIELDS.includes(field)) {
          general.push(msg);
        }
      }
      setRowErrors(perRow);
      setFormError(Object.keys(fields).length === 0 ? [describeFormError(error)] : general);
    },
  });

  const submit = (v: Values) => {
    setRowErrors({});
    setFormError([]);
    const badRows: Record<string, string> = {};
    for (const [invoiceId, raw] of Object.entries(allocs)) {
      const a = clean(raw);
      if (a !== '' && !AMOUNT.test(a)) {
        badRows[invoiceId] = 'Enter an amount like 500 or 499.50.';
      }
    }
    if (Object.keys(badRows).length > 0) {
      setRowErrors(badRows);
      return;
    }
    if (overApplied) {
      setFormError(["You can't apply more than the amount received."]);
      return;
    }
    if (v.customer === null || v.branch_id === undefined || v.payment_mode_id === undefined) {
      return;
    }
    const body: ReceiptInput = {
      customer_id: v.customer.id,
      branch_id: v.branch_id,
      payment_mode_id: v.payment_mode_id,
      amount: clean(v.amount),
      received_on: v.received_on.format('YYYY-MM-DD'),
      reference: v.reference.trim(),
      notes: v.notes.trim(),
      allocations: invoices
        .map((i) => ({ invoice_id: i.id, amount: clean(allocs[i.id]) }))
        .filter((a) => a.amount !== '' && cmp(a.amount, '0') > 0),
    };
    const json = JSON.stringify(body);
    if (attempt.current?.body !== json) {
      attempt.current = { body: json, key: newKey() };
    }
    record.mutate({ body, key: attempt.current.key });
  };

  return (
    <>
      <NxPageHeader
        title="Record payment"
        description="Money received from a customer, applied to their invoices. Anything left over is kept as an advance."
      />
      <Form<Values>
        form={form}
        layout="vertical"
        requiredMark="optional"
        initialValues={{
          customer:
            prefillCustomer === null
              ? null
              : {
                  id: prefillCustomer,
                  name: search.get('customer_name') ?? 'Selected customer',
                  approved: true,
                },
          branch_id: search.get('branch_id') ?? undefined,
          payment_mode_id: undefined,
          amount: '',
          received_on: dayjs(),
          reference: '',
          notes: '',
        }}
        onValuesChange={(changed: Partial<Values>) => {
          if ('customer' in changed) {
            setAllocs({});
            setRowErrors({});
          }
        }}
        onFinish={submit}
      >
        <Card style={{ marginBottom: 16 }}>
          <Row gutter={16}>
            <Col xs={24} md={12}>
              <Form.Item
                name="customer"
                label="Customer"
                required
                rules={[
                  {
                    validator: (_r, value: ChosenCustomer | null) =>
                      value === null
                        ? Promise.reject(new Error('Choose a customer.'))
                        : Promise.resolve(),
                  },
                ]}
              >
                <CustomerPicker
                  value={null}
                  onChange={() => undefined}
                  placeholder="Search a customer by name, phone or code"
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item
                name="branch_id"
                label="Branch"
                rules={[{ required: true, message: 'Choose a branch.' }]}
              >
                <BranchSelect id="branch_id" />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item
                name="payment_mode_id"
                label="Mode"
                rules={[{ required: true, message: 'Choose a payment mode.' }]}
              >
                <Select
                  id="payment_mode_id"
                  aria-label="Mode"
                  placeholder="Cash, UPI, cheque…"
                  loading={modes.isPending}
                  options={activeModes.map((m) => ({ value: m.id, label: m.name }))}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item name="amount" label="Amount received" required rules={[amountRule]}>
                <Input id="amount" inputMode="decimal" prefix="₹" />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item
                name="received_on"
                label="Received on"
                rules={[{ required: true, message: 'Choose the date.' }]}
              >
                <DatePicker
                  id="received_on"
                  format="D MMM YYYY"
                  style={{ width: '100%' }}
                  allowClear={false}
                  disabledDate={(d) => d.isAfter(dayjs(), 'day')}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item
                name="reference"
                label="Reference"
                tooltip="Cheque number, UTR or transaction id."
                rules={[{ max: 100, message: 'Use at most 100 characters.' }]}
              >
                <Input id="reference" />
              </Form.Item>
            </Col>
            <Col xs={24} md={12}>
              <Form.Item
                name="notes"
                label="Notes"
                rules={[{ max: 500, message: 'Use at most 500 characters.' }]}
              >
                <Input id="notes" />
              </Form.Item>
            </Col>
          </Row>
        </Card>
        <Card
          title="Apply to invoices"
          style={{ marginBottom: 16 }}
          extra={
            <Button
              disabled={!amountValid || invoices.length === 0}
              onClick={() => {
                setAllocs(allocateOldestFirst(amount, invoices));
                setRowErrors({});
              }}
            >
              Apply oldest first
            </Button>
          }
        >
          {customerId === undefined ? (
            <Empty description="Choose a customer to see their unpaid invoices." />
          ) : (
            <Table<Invoice>
              rowKey="id"
              size="small"
              pagination={false}
              loading={open.isFetching}
              dataSource={invoices}
              locale={{ emptyText: 'No unpaid invoices. The whole amount is kept as an advance.' }}
              columns={[
                {
                  title: 'Invoice',
                  key: 'number',
                  render: (_, i) => <span className="nx-mono">{i.number ?? '—'}</span>,
                },
                { title: 'Date', key: 'date', render: (_, i) => formatDate(i.invoice_date) },
                { title: 'Due by', key: 'due', render: (_, i) => formatDate(i.due_date) },
                { title: 'Branch', key: 'branch', render: (_, i) => i.branch.name },
                {
                  title: 'Due',
                  key: 'amount_due',
                  align: 'right',
                  render: (_, i) => formatMoney(i.amount_due),
                },
                {
                  title: 'Apply',
                  key: 'apply',
                  width: 200,
                  render: (_, i) => (
                    <Flex vertical>
                      <Input
                        aria-label={`Apply to ${i.number ?? 'invoice'}`}
                        inputMode="decimal"
                        prefix="₹"
                        status={rowErrors[i.id] === undefined ? undefined : 'error'}
                        value={allocs[i.id] ?? ''}
                        onChange={(e) => {
                          const value = e.target.value;
                          setAllocs({ ...allocs, [i.id]: value });
                          setRowErrors((prev) =>
                            Object.fromEntries(Object.entries(prev).filter(([k]) => k !== i.id)),
                          );
                        }}
                      />
                      {rowErrors[i.id] !== undefined && (
                        <Typography.Text type="danger" style={{ fontSize: 12 }}>
                          {rowErrors[i.id]}
                        </Typography.Text>
                      )}
                    </Flex>
                  ),
                },
              ]}
            />
          )}
          {open.isError && (
            <Alert
              type="error"
              showIcon
              style={{ marginTop: 12 }}
              title={describeFormError(open.error)}
            />
          )}
          <Flex justify="flex-end" gap={24} style={{ marginTop: 12 }}>
            <span>
              Applied: <Typography.Text strong>{formatMoney(applied)}</Typography.Text>
            </span>
            <span>
              Kept as advance:{' '}
              <Typography.Text strong type={overApplied ? 'danger' : undefined}>
                {advance === null ? '—' : formatMoney(advance)}
              </Typography.Text>
            </span>
          </Flex>
          {overApplied && (
            <Alert
              type="error"
              showIcon
              style={{ marginTop: 12 }}
              title="You can't apply more than the amount received."
            />
          )}
        </Card>
        {formError.length > 0 && (
          <Alert type="error" showIcon style={{ marginBottom: 16 }} title={formError.join(' ')} />
        )}
        <Flex gap={8} justify="flex-end">
          <Button
            onClick={() => {
              void navigate(-1);
            }}
          >
            Cancel
          </Button>
          <Button type="primary" htmlType="submit" loading={record.isPending}>
            Record payment
          </Button>
        </Flex>
      </Form>
    </>
  );
}
