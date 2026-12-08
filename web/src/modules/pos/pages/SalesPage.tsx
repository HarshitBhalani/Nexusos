import { PrinterOutlined, RollbackOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Drawer, Empty, Flex, Segmented, Skeleton, Typography } from 'antd';
import { useState } from 'react';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermissionIn } from '@/hooks/usePermission';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  type Invoice,
} from '@/modules/billing/api/billingApi';
import { formatDateTime } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { PaperSelect, PrintArea, Receipt } from '../components/Receipt';
import { usePaper } from '../model/paper';
import { ReturnModal } from '../components/ReturnModal';

const SALES_LIST: ListSpec = {
  filters: ['created_by', 'payment_status'],
  defaultSort: '-created_at',
};

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';
const PAYMENT_STATUS: Readonly<Record<string, { label: string; tone: Tone }>> = {
  paid: { label: 'Paid', tone: 'success' },
  partial: { label: 'Part paid', tone: 'warning' },
  unpaid: { label: 'Unpaid', tone: 'danger' },
};

function SaleDrawer({ invoiceId, onClose }: { invoiceId: string; onClose: () => void }) {
  const [paper, setPaper] = usePaper();
  const [returning, setReturning] = useState(false);
  const can = usePermissionIn();
  const invoice = useQuery({
    queryKey: billingKeys.invoice(invoiceId),
    queryFn: () => billingApi.invoice(invoiceId),
  });
  const inv = invoice.data;
  const canReturn =
    inv !== undefined &&
    inv.status === 'finalised' &&
    can(BILLING_PERM.creditNote, inv.branch.id) &&
    inv.lines.some((l) => l.qty !== l.returned_qty);
  return (
    <Drawer
      open
      size={paper === 'a4' ? 760 : 440}
      title={inv === undefined ? 'Sale' : `Sale ${inv.number ?? ''}`}
      onClose={onClose}
      extra={
        inv !== undefined && (
          <Flex gap={8}>
            <PaperSelect value={paper} onChange={setPaper} />
            <Button
              icon={<PrinterOutlined />}
              onClick={() => {
                window.print();
              }}
            >
              Reprint
            </Button>
            {canReturn && (
              <Button
                icon={<RollbackOutlined />}
                onClick={() => {
                  setReturning(true);
                }}
              >
                Return items
              </Button>
            )}
          </Flex>
        )
      }
    >
      {invoice.isPending ? (
        <Skeleton active />
      ) : invoice.isError ? (
        <ApiErrorState error={invoice.error} onRetry={() => void invoice.refetch()} compact />
      ) : (
        <Flex vertical gap={12}>
          {invoice.data.credit_notes.length > 0 && (
            <Card size="small" title="Returns">
              {invoice.data.credit_notes.map((cn) => (
                <div key={cn.id}>
                  <span className="nx-mono">{cn.number}</span> · {formatMoney(cn.grand_total)} ·{' '}
                  {cn.reason}
                </div>
              ))}
            </Card>
          )}
          <Receipt invoice={invoice.data} paper={paper} />
          <PrintArea invoice={invoice.data} paper={paper} />
        </Flex>
      )}
      {returning && inv !== undefined && (
        <ReturnModal
          invoice={inv}
          onClose={() => {
            setReturning(false);
          }}
        />
      )}
    </Drawer>
  );
}

export function SalesPage() {
  const list = useListState(SALES_LIST);
  const [open, setOpen] = useState<string | null>(null);
  const mine = list.state.filters.created_by !== 'all';
  const rest = Object.fromEntries(
    Object.entries(list.apiParams).filter(([k]) => k !== 'created_by'),
  );
  const params: Record<string, string> = mine
    ? { ...rest, channel: 'retail', created_by: 'me' }
    : { ...rest, channel: 'retail' };
  const sales = useQuery({
    queryKey: billingKeys.invoices(params),
    queryFn: () => billingApi.invoices(params),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<Invoice>[] = [
    {
      key: 'number',
      title: 'Number',
      sortKey: 'number',
      hideable: false,
      render: (i) => (
        <Button
          type="link"
          size="small"
          className="nx-mono"
          onClick={() => {
            setOpen(i.id);
          }}
        >
          {i.number ?? '—'}
        </Button>
      ),
    },
    {
      key: 'created_at',
      title: 'When',
      sortKey: 'created_at',
      render: (i) => formatDateTime(i.created_at),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (i) => i.customer?.name ?? (i.customer_name === '' ? 'Walk-in' : i.customer_name),
    },
    { key: 'branch', title: 'Branch', defaultHidden: true, render: (i) => i.branch.name },
    { key: 'by', title: 'Cashier', defaultHidden: mine, render: (i) => i.created_by.name },
    {
      key: 'grand_total',
      title: 'Total',
      sortKey: 'grand_total',
      align: 'right',
      render: (i) => formatMoney(i.grand_total),
    },
    {
      key: 'payment_status',
      title: 'Payment',
      render: (i) => {
        const s = PAYMENT_STATUS[i.payment_status] ?? {
          label: i.payment_status,
          tone: 'neutral' as const,
        };
        return <NxStatusBadge label={s.label} tone={s.tone} />;
      },
    },
    {
      key: 'returns',
      title: 'Returned',
      align: 'right',
      render: (i) => (isZero(i.amount_credited) ? '—' : formatMoney(i.amount_credited)),
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Sales"
        description="Reprint a receipt or take items back with a credit note."
        actions={
          <Segmented
            aria-label="Whose sales"
            value={mine ? 'me' : 'all'}
            options={[
              { value: 'me', label: 'My sales' },
              { value: 'all', label: 'All sales I can see' },
            ]}
            onChange={(v) => {
              list.update({ filters: { created_by: v === 'all' ? 'all' : '' } });
            }}
          />
        }
      />
      <Card>
        <NxDataTable<Invoice>
          tableKey="pos.sales"
          columns={columns}
          rowKey={(i) => i.id}
          list={list}
          page={sales.data}
          loading={sales.isFetching}
          error={sales.error}
          onRetry={() => {
            void sales.refetch();
          }}
          searchPlaceholder="Search number or customer"
          empty={
            <Empty description="No sales yet.">
              <Typography.Text type="secondary">
                Sales you ring up at the till appear here.
              </Typography.Text>
            </Empty>
          }
          filters={
            <FilterSelect
              list={list}
              name="payment_status"
              label="Payment"
              multiple
              options={Object.entries(PAYMENT_STATUS).map(([value, s]) => ({
                value,
                label: s.label,
              }))}
            />
          }
        />
      </Card>
      {open !== null && (
        <SaleDrawer
          invoiceId={open}
          onClose={() => {
            setOpen(null);
          }}
        />
      )}
    </>
  );
}
