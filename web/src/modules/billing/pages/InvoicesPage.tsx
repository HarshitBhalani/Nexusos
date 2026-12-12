import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Checkbox, Empty, Typography } from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { formatDate } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type Invoice } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { DraftInvoiceModal } from '../components/DraftInvoiceModal';
import { BranchFilter, DateRangeFilter, LinkedFilterTag } from '../components/filters';
import {
  CHANNEL_LABELS,
  customerOf,
  INVOICE_STATUS,
  isOverdue,
  labelOf,
  PAYMENT_STATUS,
} from '../model/labels';

const INVOICE_LIST: ListSpec = {
  filters: [
    'branch_id',
    'customer_id',
    'pos_session_id',
    'status',
    'payment_status',
    'channel',
    'overdue',
    'from',
    'to',
  ],
  defaultSort: '-created_at',
};

const toOptions = (map: Readonly<Record<string, string | { label: string }>>) =>
  Object.entries(map).map(([value, l]) => ({
    value,
    label: typeof l === 'string' ? l : l.label,
  }));

export function InvoicesPage() {
  const list = useListState(INVOICE_LIST);
  const [draftOpen, setDraftOpen] = useState(false);
  const invoices = useQuery({
    queryKey: billingKeys.invoices(list.apiParams),
    queryFn: () => billingApi.invoices(list.apiParams),
    placeholderData: keepPreviousData,
  });
  const today = dayjs().format('YYYY-MM-DD');
  const firstCustomer = invoices.data?.items[0]?.customer?.name;

  const columns: NxColumn<Invoice>[] = [
    {
      key: 'number',
      title: 'Number',
      sortKey: 'number',
      hideable: false,
      render: (i) => (
        <DocLink type="invoice" id={i.id}>
          {i.number ?? i.draft_ref ?? 'Draft'}
        </DocLink>
      ),
    },
    {
      key: 'invoice_date',
      title: 'Date',
      sortKey: 'invoice_date',
      render: (i) => formatDate(i.invoice_date),
    },
    { key: 'customer', title: 'Customer', render: (i) => customerOf(i) },
    { key: 'branch', title: 'Branch', render: (i) => i.branch.name },
    {
      key: 'channel',
      title: 'Channel',
      defaultHidden: true,
      render: (i) => CHANNEL_LABELS[i.channel] ?? i.channel,
    },
    {
      key: 'grand_total',
      title: 'Total',
      sortKey: 'grand_total',
      align: 'right',
      render: (i) => formatMoney(i.grand_total),
    },
    {
      key: 'amount_due',
      title: 'Due',
      align: 'right',
      render: (i) => (isZero(i.amount_due) ? '—' : formatMoney(i.amount_due)),
    },
    {
      key: 'due_date',
      title: 'Due by',
      sortKey: 'due_date',
      render: (i) =>
        isOverdue(i, today) ? (
          <Typography.Text type="danger">{formatDate(i.due_date)} (overdue)</Typography.Text>
        ) : (
          formatDate(i.due_date)
        ),
    },
    {
      key: 'payment_status',
      title: 'Payment',
      render: (i) => {
        const s = labelOf(PAYMENT_STATUS, i.payment_status);
        return <NxStatusBadge label={s.label} tone={s.tone} />;
      },
    },
    {
      key: 'status',
      title: 'Status',
      defaultHidden: true,
      render: (i) => {
        const s = labelOf(INVOICE_STATUS, i.status);
        return <NxStatusBadge label={s.label} tone={s.tone} />;
      },
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Invoices"
        description="Every sale, from the till and bulk counters, with what is still due."
        actions={
          <Can permission={BILLING_PERM.invoiceManage}>
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                setDraftOpen(true);
              }}
            >
              New draft invoice
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable<Invoice>
          tableKey="billing.invoices"
          columns={columns}
          rowKey={(i) => i.id}
          list={list}
          page={invoices.data}
          loading={invoices.isFetching}
          error={invoices.error}
          onRetry={() => {
            void invoices.refetch();
          }}
          searchPlaceholder="Search number or customer"
          empty={<Empty description="No invoices match." />}
          filters={
            <>
              <LinkedFilterTag
                list={list}
                name="customer_id"
                label={`Customer: ${firstCustomer ?? 'selected'}`}
              />
              <LinkedFilterTag list={list} name="pos_session_id" label="Till session: selected" />
              <BranchFilter list={list} />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                multiple
                options={toOptions(INVOICE_STATUS)}
              />
              <FilterSelect
                list={list}
                name="payment_status"
                label="Payment"
                multiple
                options={toOptions(PAYMENT_STATUS)}
              />
              <FilterSelect
                list={list}
                name="channel"
                label="Channel"
                options={toOptions(CHANNEL_LABELS)}
                width={140}
              />
              <DateRangeFilter list={list} />
              <Checkbox
                checked={list.state.filters.overdue === 'true'}
                onChange={(e) => {
                  list.update({ filters: { overdue: e.target.checked ? 'true' : '' } });
                }}
              >
                Overdue only
              </Checkbox>
            </>
          }
        />
      </Card>
      {draftOpen && (
        <DraftInvoiceModal
          open={draftOpen}
          onClose={() => {
            setDraftOpen(false);
          }}
        />
      )}
    </>
  );
}
