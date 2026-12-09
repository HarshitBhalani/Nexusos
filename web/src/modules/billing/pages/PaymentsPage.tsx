import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Checkbox, Empty } from 'antd';
import { useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type Payment } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter, DateRangeFilter, LinkedFilterTag } from '../components/filters';
import { PAYMENT_SOURCE_LABELS } from '../model/labels';

const PAYMENT_LIST: ListSpec = {
  filters: ['branch_id', 'customer_id', 'payment_mode_id', 'source', 'unallocated', 'from', 'to'],
  defaultSort: '-created_at',
};

export function PaymentsPage() {
  const list = useListState(PAYMENT_LIST);
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const payments = useQuery({
    queryKey: billingKeys.payments(list.apiParams),
    queryFn: () => billingApi.payments(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const modes = useQuery({
    queryKey: billingKeys.allPaymentModes,
    queryFn: billingApi.allPaymentModes,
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
    </>
  );
}
