import { CheckCircleOutlined, PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Checkbox, Empty, Input, Modal, Typography } from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { describeFormError } from '@/components/forms/formErrors';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { formatDate } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type Payment } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter, DateRangeFilter, LinkedFilterTag } from '../components/filters';
import { labelOf, PAYMENT_RECORD_STATUS, PAYMENT_SOURCE_LABELS } from '../model/labels';

const PAYMENT_LIST: ListSpec = {
  filters: [
    'branch_id',
    'customer_id',
    'payment_mode_id',
    'source',
    'status',
    'unallocated',
    'from',
    'to',
  ],
  defaultSort: '-created_at',
};

export function PaymentsPage() {
  const list = useListState(PAYMENT_LIST);
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const can = usePermissionIn();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [reconcileOpen, setReconcileOpen] = useState(false);
  const [reconcileRef, setReconcileRef] = useState('');

  const payments = useQuery({
    queryKey: billingKeys.payments(list.apiParams),
    queryFn: () => billingApi.payments(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const modes = useQuery({
    queryKey: billingKeys.allPaymentModes,
    queryFn: billingApi.allPaymentModes,
  });

  const selectedRecorded = (payments.data?.items ?? []).filter(
    (p) =>
      selectedIds.includes(p.id) &&
      p.status === 'recorded' &&
      can(BILLING_PERM.paymentReconcile, p.branch.id),
  );

  const reconcile = useMutation({
    mutationFn: () =>
      billingApi.reconcilePayments({
        reference: reconcileRef.trim(),
        items: selectedRecorded.map((p) => ({ payment_id: p.id, version: p.version ?? 1 })),
      }),
    onSuccess: async (res) => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      void message.success(`${String(res.payments.length)} payment(s) marked reconciled.`);
      setSelectedIds([]);
      setReconcileRef('');
      setReconcileOpen(false);
    },
  });
  const firstCustomer = payments.data?.items[0]?.customer?.name;

  const columns: NxColumn<Payment>[] = [
    {
      key: 'number',
      title: 'Number',
      sortKey: 'number',
      hideable: false,
      render: (p) => (
        <DocLink type="payment" id={p.id}>
          {p.number ?? '—'}
        </DocLink>
      ),
    },
    {
      key: 'received_on',
      title: 'Received',
      sortKey: 'received_on',
      render: (p) => formatDate(p.received_on),
    },
    { key: 'customer', title: 'Customer', render: (p) => p.customer?.name ?? 'Walk-in' },
    { key: 'mode', title: 'Mode', render: (p) => p.payment_mode.name },
    {
      key: 'source',
      title: 'Type',
      render: (p) => PAYMENT_SOURCE_LABELS[p.source] ?? p.source,
    },
    { key: 'branch', title: 'Branch', defaultHidden: true, render: (p) => p.branch.name },
    {
      key: 'reference',
      title: 'Reference',
      defaultHidden: true,
      render: (p) => (p.reference === '' ? '—' : p.reference),
    },
    {
      key: 'amount',
      title: 'Amount',
      sortKey: 'amount',
      align: 'right',
      render: (p) => formatMoney(p.amount),
    },
    {
      key: 'unallocated',
      title: 'Advance left',
      align: 'right',
      render: (p) => (isZero(p.unallocated_amount) ? '—' : formatMoney(p.unallocated_amount)),
    },
    {
      key: 'status',
      title: 'Status',
      render: (p) => {
        const s = labelOf(PAYMENT_RECORD_STATUS, p.status);
        return <NxStatusBadge label={s.label} tone={s.tone} />;
      },
    },
    { key: 'by', title: 'Recorded by', defaultHidden: true, render: (p) => p.created_by.name },
  ];

  return (
    <>
      <NxPageHeader
        title="Payments"
        description="Money received: till sales and receipts against customer accounts."
        actions={
          <Can permission={BILLING_PERM.paymentRecord}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                void navigate(to('billing/payments/new'));
              }}
            >
              Record payment
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable<Payment>
          tableKey="billing.payments"
          columns={columns}
          rowKey={(p) => p.id}
          list={list}
          page={payments.data}
          loading={payments.isFetching}
          error={payments.error}
          onRetry={() => {
            void payments.refetch();
          }}
          searchPlaceholder="Search number or reference"
          empty={<Empty description="No payments match." />}
          selection={{
            selected: selectedIds,
            onChange: setSelectedIds,
            actions: (
              <Can permission={BILLING_PERM.paymentReconcile}>
                <Button
                  size="small"
                  type="primary"
                  icon={<CheckCircleOutlined />}
                  disabled={selectedRecorded.length === 0}
                  onClick={() => {
                    setReconcileOpen(true);
                  }}
                >
                  Reconcile ({String(selectedRecorded.length)})
                </Button>
              </Can>
            ),
          }}
          filters={
            <>
              <LinkedFilterTag
                list={list}
                name="customer_id"
                label={`Customer: ${firstCustomer ?? 'selected'}`}
              />
              <BranchFilter list={list} />
              <FilterSelect
                list={list}
                name="payment_mode_id"
                label="Mode"
                loading={modes.isPending}
                options={(modes.data ?? []).map((m) => ({ value: m.id, label: m.name }))}
                width={160}
              />
              <FilterSelect
                list={list}
                name="source"
                label="Type"
                options={Object.entries(PAYMENT_SOURCE_LABELS).map(([value, label]) => ({
                  value,
                  label,
                }))}
                width={140}
              />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                multiple
                options={Object.entries(PAYMENT_RECORD_STATUS).map(([value, meta]) => ({
                  value,
                  label: meta.label,
                }))}
              />
              <DateRangeFilter list={list} />
              <Checkbox
                checked={list.state.filters.unallocated === 'true'}
                onChange={(e) => {
                  list.update({ filters: { unallocated: e.target.checked ? 'true' : '' } });
                }}
              >
                With advance left
              </Checkbox>
            </>
          }
        />
      </Card>
      <Modal
        open={reconcileOpen}
        title={`Reconcile ${String(selectedRecorded.length)} payment(s)`}
        onCancel={() => {
          setReconcileOpen(false);
        }}
        okText="Confirm reconciliation"
        okButtonProps={{ loading: reconcile.isPending, disabled: selectedRecorded.length === 0 }}
        onOk={() => {
          reconcile.mutate();
        }}
      >
        <FormAlert message={describeFormError(reconcile.error)} />
        <Typography.Paragraph type="secondary">
          Marks selected recorded payments as bank/statement reconciled. Reconciled payments cannot
          be cancelled.
        </Typography.Paragraph>
        <Input
          maxLength={100}
          placeholder="Statement / settlement reference (optional)"
          value={reconcileRef}
          onChange={(e) => {
            setReconcileRef(e.target.value);
          }}
        />
      </Modal>
    </>
  );
}
