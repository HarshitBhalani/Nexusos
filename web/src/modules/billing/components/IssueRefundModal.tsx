import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, App, DatePicker, Form, Input, Modal, Select } from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useMemo, useState } from 'react';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { BranchSelect } from '@/modules/inventory/components/BranchSelect';
import { CustomerPicker, type ChosenCustomer } from '@/modules/pos/components/CustomerPicker';
import { ApiError } from '@/services/api';
import { cmp } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys, type Payment } from '../api/billingApi';

const AMOUNT = /^[0-9]{1,12}(\.[0-9]{1,2})?$/;
const clean = (v: string | undefined) => (v ?? '').trim().replace(/,/g, '');
const validAmount = (v: string) => AMOUNT.test(v) && cmp(v, '0') > 0;

interface RefundFormValues {
  customer: ChosenCustomer | null;
  branch_id: string | undefined;
  payment_mode_id: string | undefined;
  payment_id?: string | undefined;
  amount: string;
  refund_date: Dayjs;
  reference: string;
  reason: string;
}

const FORM_FIELDS = [
  'branch_id',
  'payment_mode_id',
  'payment_id',
  'amount',
  'refund_date',
  'reference',
  'reason',
];

export function IssueRefundModal({
  open,
  onClose,
  initialCustomer,
  initialBranchId,
  initialPayment,
}: {
  open: boolean;
  onClose: () => void;
  initialCustomer?: ChosenCustomer | null;
  initialBranchId?: string;
  initialPayment?: Payment;
}) {
  const [form] = Form.useForm<RefundFormValues>();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const branches = useMyBranches();
  const [idemKey] = useState(() => crypto.randomUUID());

  const defaultBranch = useMemo(() => {
    if (initialBranchId !== undefined && initialBranchId !== '') {
      return initialBranchId;
    }
    const list = branches.data ?? [];
    return (list.find((b) => b.is_default) ?? list[0])?.id ?? '';
  }, [branches.data, initialBranchId]);

  const customer = Form.useWatch('customer', form) ?? initialCustomer ?? null;
  const branchId = Form.useWatch('branch_id', form) ?? defaultBranch;
  const selectedPaymentId = Form.useWatch('payment_id', form);

  const modes = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: billingApi.paymentModes,
    enabled: open,
  });

  const unallocated = useQuery({
    queryKey: billingKeys.payments({
      customer_id: customer?.id ?? '',
      unallocated: 'true',
      source: 'receipt',
      page_size: '50',
    }),
    enabled: open && customer !== null && initialPayment === undefined,
    queryFn: () =>
      billingApi.payments({
        customer_id: customer?.id ?? '',
        unallocated: 'true',
        source: 'receipt',
        page_size: '50',
      }),
  });

  const receipts = useMemo(
    () => (initialPayment !== undefined ? [initialPayment] : (unallocated.data?.items ?? [])),
    [initialPayment, unallocated.data],
  );
  const chosenReceipt = receipts.find((r) => r.id === (selectedPaymentId ?? initialPayment?.id));

  const issue = useMutation({
    mutationFn: (v: RefundFormValues) => {
      if (v.customer === null || v.branch_id === undefined || v.payment_mode_id === undefined) {
        return Promise.reject(new Error('Complete the required fields.'));
      }
      return billingApi.issueRefund(
        {
          customer_id: v.customer.id,
          branch_id: v.branch_id,
          payment_mode_id: v.payment_mode_id,
          payment_id: v.payment_id || null,
          amount: clean(v.amount),
          refund_date: v.refund_date.format('YYYY-MM-DD'),
          reference: v.reference.trim(),
          reason: v.reason.trim(),
        },
        idemKey,
      );
    },
    onSuccess: async (rf) => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void message.success(`Refund of ${formatMoney(rf.amount)} issued.`);
      onClose();
    },
    onError: (err) => {
      if (err instanceof ApiError) {
        applyServerFieldErrors(form, err, FORM_FIELDS);
      }
    },
  });

  return (
    <Modal
      open={open}
      title={
        initialPayment === undefined
          ? 'Issue standalone refund'
          : `Refund unallocated balance · ${initialPayment.number ?? ''}`
      }
      onCancel={onClose}
      okText="Issue refund"
      okButtonProps={{ loading: issue.isPending }}
      onOk={() => {
        form.submit();
      }}
    >
      <Form<RefundFormValues>
        form={form}
        layout="vertical"
        initialValues={{
          customer: initialCustomer ?? null,
          branch_id: defaultBranch || undefined,
          payment_id: initialPayment?.id,
          amount: initialPayment?.unallocated_amount ?? '',
          refund_date: dayjs(),
          reference: '',
          reason: '',
        }}
        onFinish={(v) => {
          issue.mutate(v);
        }}
      >
        <FormAlert message={describeFormError(issue.error)} />
        {initialCustomer !== undefined ? (
          <Form.Item label="Customer">
            <Input disabled value={initialCustomer?.name ?? ''} />
          </Form.Item>
        ) : (
          <Form.Item
            name="customer"
            label="Customer"
            rules={[
              {
                validator: (_r, v: ChosenCustomer | null) =>
                  v === null ? Promise.reject(new Error('Choose a customer.')) : Promise.resolve(),
              },
            ]}
          >
            <CustomerPicker value={null} onChange={() => undefined} />
          </Form.Item>
        )}
        <Form.Item
          name="branch_id"
          label="Branch"
          rules={[{ required: true, message: 'Choose a branch.' }]}
        >
          <BranchSelect disabled={initialPayment !== undefined} />
        </Form.Item>
        {customer !== null && (
          <Form.Item name="payment_id" label="From unallocated receipt (optional)">
            <Select
              allowClear
              disabled={initialPayment !== undefined}
              loading={unallocated.isFetching}
              placeholder="Leave blank to refund customer advance credit balance"
              options={receipts
                .filter((r) => branchId === '' || r.branch.id === branchId)
                .map((r) => ({
                  value: r.id,
                  label: `${r.number ?? r.id.slice(0, 8)} · ${formatMoney(r.unallocated_amount)} unallocated`,
                }))}
            />
          </Form.Item>
        )}
        {chosenReceipt !== undefined && (
          <Alert
            type="info"
            showIcon
            style={{ marginBottom: 12 }}
            title={`Up to ${formatMoney(chosenReceipt.unallocated_amount)} can be refunded from receipt ${chosenReceipt.number ?? ''}.`}
          />
        )}
        <Form.Item
          name="payment_mode_id"
          label="Payment mode"
          rules={[{ required: true, message: 'Choose a payment mode.' }]}
        >
          <Select
            loading={modes.isPending}
            options={(modes.data ?? []).map((m) => ({ value: m.id, label: m.name }))}
          />
        </Form.Item>
        <Form.Item
          name="amount"
          label="Refund amount"
          rules={[
            {
              validator: (_r, v: string | undefined) =>
                validAmount(clean(v))
                  ? Promise.resolve()
                  : Promise.reject(new Error('Enter an amount above zero.')),
            },
          ]}
        >
          <Input placeholder="e.g. 500.00" />
        </Form.Item>
        <Form.Item
          name="refund_date"
          label="Refund date"
          rules={[{ required: true, message: 'Choose a date.' }]}
        >
          <DatePicker
            format="D MMM YYYY"
            style={{ width: '100%' }}
            disabledDate={(d) => d.isAfter(dayjs().endOf('day'))}
          />
        </Form.Item>
        <Form.Item name="reference" label="Reference (optional)">
          <Input maxLength={100} placeholder="NEFT / UPI / cheque reference" />
        </Form.Item>
        <Form.Item
          name="reason"
          label="Reason"
          rules={[{ required: true, message: 'Provide a reason for this refund.' }]}
        >
          <Input.TextArea rows={2} maxLength={500} placeholder="Why is this amount refunded?" />
        </Form.Item>
      </Form>
    </Modal>
  );
}
