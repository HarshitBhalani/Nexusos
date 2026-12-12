import {
  CheckCircleOutlined,
  CloseCircleOutlined,
  DollarOutlined,
  RollbackOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Empty,
  Flex,
  Input,
  Modal,
  Skeleton,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { formatDate, formatDateTime } from '@/utils/dates';
import { cmp, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  type Invoice,
  type Payment,
} from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { IssueRefundModal } from '../components/IssueRefundModal';
import {
  allocatedTotal,
  allocateOldestFirst,
  labelOf,
  PAYMENT_RECORD_STATUS,
  PAYMENT_SOURCE_LABELS,
} from '../model/labels';

const AMOUNT = /^[0-9]{1,12}(\.[0-9]{1,2})?$/;
const clean = (v: string | undefined) => (v ?? '').trim().replace(/,/g, '');
const validAmount = (v: string) => AMOUNT.test(v) && cmp(v, '0') > 0;

function AllocatePaymentModal({ payment, onClose }: { payment: Payment; onClose: () => void }) {
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [amounts, setAmounts] = useState<Record<string, string>>({});

  const openInvoices = useQuery({
    queryKey: billingKeys.invoices({
      customer_id: payment.customer?.id ?? '',
      status: 'finalised',
      payment_status: 'unpaid,partial',
      sort: 'invoice_date',
      page_size: '50',
    }),
    enabled: payment.customer !== null,
    queryFn: () =>
      billingApi.invoices({
        customer_id: payment.customer?.id ?? '',
        status: 'finalised',
        payment_status: 'unpaid,partial',
        sort: 'invoice_date',
        page_size: '50',
      }),
  });

  const rows = (openInvoices.data?.items ?? []).filter((inv) => cmp(inv.amount_due, '0') > 0);
  const totalApplied = allocatedTotal(amounts, validAmount);
  const over = cmp(totalApplied, payment.unallocated_amount) > 0;

  const alloc = useMutation({
    mutationFn: () => {
      const list: { invoice_id: string; amount: string }[] = [];
      for (const inv of rows) {
        const val = clean(amounts[inv.id]);
        if (val !== '' && cmp(val, '0') > 0) {
          list.push({ invoice_id: inv.id, amount: val });
        }
      }
      return billingApi.allocatePayment(payment.id, {
        version: payment.version ?? 1,
        allocations: list,
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void message.success('Payment allocated to selected invoices.');
      onClose();
    },
  });

  return (
    <Modal
      open
      title={`Allocate advance · ${payment.number ?? ''}`}
      width={720}
      onCancel={onClose}
      okText="Allocate"
      okButtonProps={{
        loading: alloc.isPending,
        disabled: over || cmp(totalApplied, '0') <= 0,
      }}
      onOk={() => {
        alloc.mutate();
      }}
    >
      <Flex vertical gap={12}>
        <FormAlert message={describeFormError(alloc.error)} />
        <Flex justify="space-between" align="center" wrap gap={8}>
          <Typography.Text>
            Available to allocate:{' '}
            <Typography.Text strong>{formatMoney(payment.unallocated_amount)}</Typography.Text> ·
            Selected:{' '}
            <Typography.Text strong type={over ? 'danger' : undefined}>
              {formatMoney(totalApplied)}
            </Typography.Text>
          </Typography.Text>
          <Button
            size="small"
            disabled={rows.length === 0}
            onClick={() => {
              setAmounts(allocateOldestFirst(payment.unallocated_amount, rows));
            }}
          >
            Fill oldest first
          </Button>
        </Flex>
        <Table<Invoice>
          rowKey="id"
          size="small"
          pagination={false}
          loading={openInvoices.isFetching}
          dataSource={rows}
          locale={{ emptyText: <Empty description="No unpaid invoices for this customer." /> }}
          scroll={{ y: 260 }}
          columns={[
            {
              title: 'Invoice',
              key: 'number',
              render: (_, inv) => inv.number ?? inv.id.slice(0, 8),
            },
            { title: 'Date', key: 'date', render: (_, inv) => formatDate(inv.invoice_date) },
            {
              title: 'Due',
              key: 'due',
              align: 'right',
              render: (_, inv) => formatMoney(inv.amount_due),
            },
            {
              title: 'Apply',
              key: 'apply',
              width: 140,
              render: (_, inv) => (
                <Input
                  size="small"
                  aria-label={`Apply to ${inv.number ?? inv.id}`}
                  placeholder="0.00"
                  value={amounts[inv.id] ?? ''}
                  onChange={(e) => {
                    const v = e.target.value;
                    setAmounts((prev) => ({ ...prev, [inv.id]: v }));
                  }}
                />
              ),
            },
          ]}
        />
      </Flex>
    </Modal>
  );
}

export function PaymentDetailPage() {
  const { paymentId = '' } = useParams();
  const to = useWorkspacePath();
  const can = usePermissionIn();
  const queryClient = useQueryClient();
  const { message } = App.useApp();

  const [allocOpen, setAllocOpen] = useState(false);
  const [refundOpen, setRefundOpen] = useState(false);
  const [reconcileOpen, setReconcileOpen] = useState(false);
  const [reconcileRef, setReconcileRef] = useState('');
  const [cancelOpen, setCancelOpen] = useState(false);
  const [cancelReason, setCancelReason] = useState('');

  const payment = useQuery({
    queryKey: billingKeys.payment(paymentId),
    queryFn: () => billingApi.payment(paymentId),
  });

  const reconcileMut = useMutation({
    mutationFn: () =>
      billingApi.reconcilePayments({
        reference: reconcileRef.trim(),
        items: [{ payment_id: paymentId, version: payment.data?.version ?? 1 }],
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void message.success('Payment marked reconciled.');
      setReconcileRef('');
      setReconcileOpen(false);
    },
  });

  const cancelMut = useMutation({
    mutationFn: () =>
      billingApi.cancelPayment(paymentId, {
        version: payment.data?.version ?? 1,
        reason: cancelReason.trim(),
      }),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void message.success('Payment cancelled and invoice allocations reversed.');
      setCancelReason('');
      setCancelOpen(false);
    },
  });

  if (payment.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (payment.isError) {
    return <ApiErrorState error={payment.error} onRetry={() => void payment.refetch()} />;
  }
  const p = payment.data;
  const allocations = p.allocations ?? [];
  const status = labelOf(PAYMENT_RECORD_STATUS, p.status);
  const isReceipt = p.source === 'receipt';
  const hasAdvance = !isZero(p.unallocated_amount) && p.status !== 'cancelled';

  return (
    <>
      <NxPageHeader
        title={`${PAYMENT_SOURCE_LABELS[p.source] ?? 'Payment'} ${p.number ?? ''}`}
        extra={<NxStatusBadge label={status.label} tone={status.tone} />}
        description={`${formatMoney(p.amount)} by ${p.payment_mode.name} on ${formatDate(p.received_on)}`}
        actions={
          isReceipt && p.status !== 'cancelled' ? (
            <>
              {hasAdvance &&
                p.customer !== null &&
                can(BILLING_PERM.paymentRecord, p.branch.id) && (
                  <Button
                    type="primary"
                    icon={<DollarOutlined />}
                    onClick={() => {
                      setAllocOpen(true);
                    }}
                  >
                    Allocate to invoices
                  </Button>
                )}
              {hasAdvance && can(BILLING_PERM.refundCreate, p.branch.id) && (
                <Button
                  icon={<RollbackOutlined />}
                  onClick={() => {
                    setRefundOpen(true);
                  }}
                >
                  Issue refund
                </Button>
              )}
              {p.status === 'recorded' && can(BILLING_PERM.paymentReconcile, p.branch.id) && (
                <Button
                  icon={<CheckCircleOutlined />}
                  onClick={() => {
                    setReconcileOpen(true);
                  }}
                >
                  Reconcile
                </Button>
              )}
              {p.status === 'recorded' && can(BILLING_PERM.paymentCancel, p.branch.id) && (
                <Button
                  danger
                  icon={<CloseCircleOutlined />}
                  onClick={() => {
                    setCancelOpen(true);
                  }}
                >
                  Cancel payment
                </Button>
              )}
            </>
          ) : undefined
        }
      />
      {p.status === 'cancelled' && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={`Cancelled ${p.cancelled_at ? formatDateTime(p.cancelled_at) : ''}${p.cancel_reason ? `: ${p.cancel_reason}` : ''}`}
        />
      )}
      <Card title="Details" style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, sm: 2, lg: 3 }} size="small">
          <Descriptions.Item label="Customer">
            {p.customer === null ? (
              'Walk-in'
            ) : (
              <Link to={to(`customers/${p.customer.id}`)}>{p.customer.name}</Link>
            )}
          </Descriptions.Item>
          <Descriptions.Item label="Amount">{formatMoney(p.amount)}</Descriptions.Item>
          <Descriptions.Item label="Mode">{p.payment_mode.name}</Descriptions.Item>
          {p.tendered !== null && (
            <Descriptions.Item label="Tendered">{formatMoney(p.tendered)}</Descriptions.Item>
          )}
          <Descriptions.Item label="Received on">{formatDate(p.received_on)}</Descriptions.Item>
          <Descriptions.Item label="Reference">
            {p.reference === '' ? '—' : p.reference}
          </Descriptions.Item>
          <Descriptions.Item label="Branch">
            {p.branch.name} ({p.branch.code})
          </Descriptions.Item>
          <Descriptions.Item label="Recorded by">
            {p.created_by.name}, {formatDateTime(p.created_at)}
          </Descriptions.Item>
          <Descriptions.Item label="Advance left">
            {isZero(p.unallocated_amount) ? '—' : formatMoney(p.unallocated_amount)}
          </Descriptions.Item>
          {p.reconciled_at != null && (
            <Descriptions.Item label="Reconciled">
              {formatDateTime(p.reconciled_at)}
              {p.reconcile_reference ? ` (${p.reconcile_reference})` : ''}
            </Descriptions.Item>
          )}
          <Descriptions.Item label="Notes">{p.notes === '' ? '—' : p.notes}</Descriptions.Item>
        </Descriptions>
      </Card>
      <Card title="Applied to invoices">
        <Table
          rowKey={(a) => a.invoice.id}
          size="small"
          pagination={false}
          dataSource={allocations}
          locale={{
            emptyText:
              p.status === 'cancelled'
                ? 'Payment is cancelled; invoice allocations were reversed.'
                : 'Not applied to any invoice; it is held as an advance.',
          }}
          columns={[
            {
              title: 'Invoice',
              key: 'invoice',
              render: (_, a) => (
                <DocLink type="invoice" id={a.invoice.id}>
                  {a.invoice.name}
                </DocLink>
              ),
            },
            {
              title: 'Applied',
              key: 'amount',
              align: 'right',
              render: (_, a) => formatMoney(a.amount),
            },
            {
              title: 'When',
              key: 'when',
              render: (_, a) => formatDateTime(a.created_at),
            },
          ]}
        />
        {hasAdvance && (
          <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
            {formatMoney(p.unallocated_amount)} is held on the customer&apos;s account as an
            advance.
          </Typography.Paragraph>
        )}
      </Card>

      {allocOpen && (
        <AllocatePaymentModal
          payment={p}
          onClose={() => {
            setAllocOpen(false);
          }}
        />
      )}
      {refundOpen && p.customer !== null && (
        <IssueRefundModal
          open={refundOpen}
          onClose={() => {
            setRefundOpen(false);
          }}
          initialCustomer={{
            id: p.customer.id,
            name: p.customer.name,
            approved: true,
          }}
          initialBranchId={p.branch.id}
          initialPayment={p}
        />
      )}
      <Modal
        open={reconcileOpen}
        title={`Reconcile ${p.number ?? ''}`}
        onCancel={() => {
          setReconcileOpen(false);
        }}
        okText="Confirm reconciliation"
        okButtonProps={{ loading: reconcileMut.isPending }}
        onOk={() => {
          reconcileMut.mutate();
        }}
      >
        <FormAlert message={describeFormError(reconcileMut.error)} />
        <Input
          maxLength={100}
          placeholder="Statement / bank reference (optional)"
          value={reconcileRef}
          onChange={(e) => {
            setReconcileRef(e.target.value);
          }}
        />
      </Modal>
      <Modal
        open={cancelOpen}
        title={`Cancel payment ${p.number ?? ''}`}
        onCancel={() => {
          setCancelOpen(false);
        }}
        okText="Cancel payment"
        okButtonProps={{
          danger: true,
          loading: cancelMut.isPending,
          disabled: cancelReason.trim() === '',
        }}
        onOk={() => {
          cancelMut.mutate();
        }}
      >
        <FormAlert message={describeFormError(cancelMut.error)} />
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 12 }}
          title="Cancelling reopens any invoices settled by this receipt and debits receivables back."
        />
        <Input.TextArea
          rows={3}
          maxLength={500}
          placeholder="Reason (e.g. cheque bounced, wrong entry)"
          value={cancelReason}
          onChange={(e) => {
            setCancelReason(e.target.value);
          }}
        />
      </Modal>
    </>
  );
}
