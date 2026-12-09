import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Card, Empty } from 'antd';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { formatDate } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys, type CreditNote } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter, DateRangeFilter, LinkedFilterTag } from '../components/filters';

const CREDIT_NOTE_LIST: ListSpec = {
  filters: ['branch_id', 'customer_id', 'invoice_id', 'from', 'to'],
  defaultSort: '-created_at',
};

export function CreditNotesPage() {
  const list = useListState(CREDIT_NOTE_LIST);
  const notes = useQuery({
    queryKey: billingKeys.creditNotes(list.apiParams),
    queryFn: () => billingApi.creditNotes(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const first = notes.data?.items[0];

  const columns: NxColumn<CreditNote>[] = [
    {
      key: 'number',
      title: 'Number',
      sortKey: 'number',
      hideable: false,
      render: (n) => (
        <DocLink type="credit_note" id={n.id}>
          {n.number}
        </DocLink>
      ),
    },
    {
      key: 'credit_date',
      title: 'Date',
      sortKey: 'credit_date',
      render: (n) => formatDate(n.credit_date),
    },
    {
      key: 'invoice',
      title: 'Invoice',
      render: (n) => (
        <DocLink type="invoice" id={n.invoice.id}>
          {n.invoice.name}
        </DocLink>
      ),
    },
    { key: 'customer', title: 'Customer', render: (n) => n.customer?.name ?? 'Walk-in' },
    { key: 'branch', title: 'Branch', defaultHidden: true, render: (n) => n.branch.name },
    { key: 'reason', title: 'Reason', render: (n) => n.reason },
    {
      key: 'grand_total',
      title: 'Amount',
      sortKey: 'grand_total',
      align: 'right',
      render: (n) => formatMoney(n.grand_total),
    },
    {
      key: 'refunded',
      title: 'Refunded',
      align: 'right',
      render: (n) => (isZero(n.refunded) ? '—' : formatMoney(n.refunded)),
    },
    {
      key: 'kept',
      title: 'Kept on account',
      align: 'right',
      defaultHidden: true,
      render: (n) => (isZero(n.kept_on_account) ? '—' : formatMoney(n.kept_on_account)),
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Credit notes"
        description="Returns against invoices: what was taken back, refunded or kept on account."
      />
      <Card>
        <NxDataTable<CreditNote>
          tableKey="billing.credit-notes"
          columns={columns}
          rowKey={(n) => n.id}
          list={list}
          page={notes.data}
          loading={notes.isFetching}
          error={notes.error}
          onRetry={() => {
            void notes.refetch();
          }}
          searchPlaceholder="Search number or reason"
          empty={<Empty description="No credit notes match." />}
          filters={
            <>
              <LinkedFilterTag
                list={list}
                name="customer_id"
                label={`Customer: ${first?.customer?.name ?? 'selected'}`}
              />
              <LinkedFilterTag
                list={list}
                name="invoice_id"
                label={`Invoice: ${first?.invoice.name ?? 'selected'}`}
              />
              <BranchFilter list={list} />
              <DateRangeFilter list={list} />
            </>
          }
        />
      </Card>
    </>
  );
}
