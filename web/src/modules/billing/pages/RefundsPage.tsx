import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Empty, Tag } from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type CustomerRefund } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter, DateRangeFilter } from '../components/filters';
import { IssueRefundModal } from '../components/IssueRefundModal';

const REFUND_LIST: ListSpec = {
  filters: ['branch_id', 'customer_id', 'payment_mode_id', 'standalone', 'from', 'to'],
  defaultSort: '-created_at',
};

export function RefundsPage() {
  const list = useListState(REFUND_LIST);
  const to = useWorkspacePath();
  const [openModal, setOpenModal] = useState(false);

  const refunds = useQuery({
    queryKey: billingKeys.refunds(list.apiParams),
    queryFn: () => billingApi.refunds(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const modes = useQuery({
    queryKey: billingKeys.allPaymentModes,
    queryFn: billingApi.allPaymentModes,
  });

  const columns: NxColumn<CustomerRefund>[] = [
    {
      key: 'refund_date',
      title: 'Date',
      sortKey: 'refund_date',
      hideable: false,
      render: (r) => formatDate(r.refund_date),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (r) =>
        r.customer === null ? (
          'Walk-in'
        ) : (
          <Link to={to(`customers/${r.customer.id}`)}>{r.customer.name}</Link>
        ),
    },
    {
      key: 'source',
      title: 'Source',
      render: (r) => {
        if (r.credit_note_id != null) {
          return (
            <DocLink type="credit_note" id={r.credit_note_id}>
              Credit note
            </DocLink>
          );
        }
        if (r.payment != null) {
          return (
            <DocLink type="payment" id={r.payment.id}>
              {r.payment.name || 'Receipt'}
            </DocLink>
          );
        }
        return <Tag>Advance credit</Tag>;
      },
    },
    { key: 'mode', title: 'Mode', render: (r) => r.payment_mode.name },
    { key: 'branch', title: 'Branch', render: (r) => r.branch.name },
    {
      key: 'amount',
      title: 'Amount',
      sortKey: 'amount',
      align: 'right',
      render: (r) => formatMoney(r.amount),
    },
    {
      key: 'reference',
      title: 'Reference',
      defaultHidden: true,
      render: (r) => (r.reference === '' ? '—' : r.reference),
    },
    {
      key: 'reason',
      title: 'Reason',
      render: (r) => (r.reason === '' ? '—' : r.reason),
    },
    { key: 'by', title: 'Issued by', defaultHidden: true, render: (r) => r.created_by.name },
  ];

  return (
    <>
      <NxPageHeader
        title="Refunds"
        description="Standalone customer advance refunds and credit-note payouts."
        actions={
          <Can permission={BILLING_PERM.refundCreate}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setOpenModal(true);
              }}
            >
              Issue refund
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable<CustomerRefund>
          tableKey="billing.refunds"
          columns={columns}
          rowKey={(r) => r.id}
          list={list}
          page={refunds.data}
          loading={refunds.isFetching}
          error={refunds.error}
          onRetry={() => {
            void refunds.refetch();
          }}
          searchPlaceholder="Search customer, receipt, reference or reason"
          empty={<Empty description="No refunds match." />}
          filters={
            <>
              <BranchFilter list={list} />
              <FilterSelect
                list={list}
                name="payment_mode_id"
                label="Mode"
                loading={modes.isPending}
                options={(modes.data ?? []).map((m) => ({ value: m.id, label: m.name }))}
                width={150}
              />
              <FilterSelect
                list={list}
                name="standalone"
                label="Type"
                options={[
                  { value: 'true', label: 'Standalone refunds' },
                  { value: 'false', label: 'Credit note payouts' },
                ]}
                width={170}
              />
              <DateRangeFilter list={list} label="Refund dates" />
            </>
          }
        />
      </Card>
      {openModal && (
        <IssueRefundModal
          open={openModal}
          onClose={() => {
            setOpenModal(false);
          }}
        />
      )}
    </>
  );
}
