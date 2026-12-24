import { DollarOutlined, EyeOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import {
  Button,
  Card,
  Checkbox,
  DatePicker,
  Drawer,
  Empty,
  Flex,
  Skeleton,
  Statistic,
  Table,
  Tag,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate } from '@/utils/dates';
import { isNegative, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  type AgeingInvoice,
  type CustomerAgeingRow,
} from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter } from '../components/filters';
import { AGEING_BUCKET_LABELS } from '../model/labels';

const AGEING_LIST: ListSpec = {
  filters: ['branch_id', 'as_of', 'only_overdue'],
  defaultSort: '-outstanding',
};

function AgeingDrawer({
  customerId,
  asOf,
  branchId,
  onClose,
}: {
  customerId: string;
  asOf: string | undefined;
  branchId: string | undefined;
  onClose: () => void;
}) {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const canRecord = usePermission(BILLING_PERM.paymentRecord);

  const params: Record<string, string> = {};
  if (asOf !== undefined && asOf !== '') {
    params.as_of = asOf;
  }
  if (branchId !== undefined && branchId !== '') {
    params.branch_id = branchId;
  }

  const detail = useQuery({
    queryKey: billingKeys.customerAgeing(customerId, params),
    queryFn: () => billingApi.customerAgeing(customerId, params),
  });

  const d = detail.data;

  return (
    <Drawer
      open
      size="large"
      title={d === undefined ? 'Customer ageing' : `Ageing · ${d.summary.customer.name}`}
      onClose={onClose}
      extra={
        d !== undefined &&
        canRecord && (
          <Button
            type="primary"
            icon={<DollarOutlined />}
            onClick={() => {
              const q = new URLSearchParams({
                customer_id: d.summary.customer.id,
                customer_name: d.summary.customer.name,
              });
              void navigate(`${to('billing/payments/new')}?${q.toString()}`);
            }}
          >
            Record payment
          </Button>
        )
      }
    >
      {detail.isPending && <Skeleton active paragraph={{ rows: 8 }} />}
      {detail.isError && (
        <ApiErrorState error={detail.error} onRetry={() => void detail.refetch()} />
      )}
      {d !== undefined && (
        <Flex vertical gap={16}>
          <Flex gap={24} wrap>
            <Statistic title="Total invoice due" value={formatMoney(d.summary.total_due)} />
            <Statistic
              title="Unallocated receipts"
              value={formatMoney(d.summary.unallocated_payments)}
            />
            <Statistic
              title="Net outstanding"
              value={
                isNegative(d.summary.outstanding)
                  ? `${formatMoney(d.summary.outstanding.slice(1))} cr`
                  : formatMoney(d.summary.outstanding)
              }
            />
          </Flex>
          <Table<AgeingInvoice>
            rowKey="id"
            size="small"
            pagination={false}
            dataSource={d.invoices}
            locale={{ emptyText: 'No open invoices as of this date.' }}
            columns={[
              {
                title: 'Invoice',
                key: 'num',
                render: (_, i) => (
                  <DocLink type="invoice" id={i.id}>
                    {i.number || i.id.slice(0, 8)}
                  </DocLink>
                ),
              },
              {
                title: 'Due by',
                key: 'due',
                render: (_, i) => formatDate(i.due_date ?? i.invoice_date),
              },
              {
                title: 'Bucket',
                key: 'bucket',
                render: (_, i) => (
                  <Tag color={i.days_past_due > 0 ? 'red' : 'blue'}>
                    {AGEING_BUCKET_LABELS[i.bucket] ?? i.bucket}
                    {i.days_past_due > 0 ? ` (${String(i.days_past_due)}d)` : ''}
                  </Tag>
                ),
              },
              {
                title: 'Due amount',
                key: 'due_amt',
                align: 'right',
                render: (_, i) => formatMoney(i.amount_due),
              },
            ]}
          />
        </Flex>
      )}
    </Drawer>
  );
}

export function AgeingPage() {
  const list = useListState(AGEING_LIST);
  const to = useWorkspacePath();
  const [inspectId, setInspectId] = useState<string | null>(null);

  const ageing = useQuery({
    queryKey: billingKeys.ageing(list.apiParams),
    queryFn: () => billingApi.ageingPage(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const report = ageing.data?.report;
  const paged =
    ageing.data === undefined
      ? undefined
      : { items: ageing.data.report.customers, meta: ageing.data.meta };

  const moneyCell = (val: string, danger = false) =>
    isZero(val) ? (
      '—'
    ) : danger ? (
      <Typography.Text type="danger">{formatMoney(val)}</Typography.Text>
    ) : (
      formatMoney(val)
    );

  const columns: NxColumn<CustomerAgeingRow>[] = [
    {
      key: 'customer',
      title: 'Customer',
      sortKey: 'name',
      hideable: false,
      render: (r) => <Link to={to(`customers/${r.customer.id}`)}>{r.customer.name}</Link>,
    },
    {
      key: 'current',
      title: 'Current',
      align: 'right',
      render: (r) => moneyCell(r.current),
    },
    {
      key: 'days_1_30',
      title: '1–30d',
      align: 'right',
      render: (r) => moneyCell(r.days_1_30),
    },
    {
      key: 'days_31_60',
      title: '31–60d',
      align: 'right',
      render: (r) => moneyCell(r.days_31_60),
    },
    {
      key: 'days_61_90',
      title: '61–90d',
      align: 'right',
      render: (r) => moneyCell(r.days_61_90, true),
    },
    {
      key: 'days_90_plus',
      title: '90+d',
      sortKey: 'days_90_plus',
      align: 'right',
      render: (r) => moneyCell(r.days_90_plus, true),
    },
    {
      key: 'total_due',
      title: 'Invoice due',
      sortKey: 'total_due',
      align: 'right',
      render: (r) => formatMoney(r.total_due),
    },
    {
      key: 'unallocated',
      title: 'Unallocated',
      align: 'right',
      render: (r) => moneyCell(r.unallocated_payments),
    },
    {
      key: 'outstanding',
      title: 'Net AR',
      sortKey: 'outstanding',
      align: 'right',
      render: (r) =>
        isNegative(r.outstanding) ? (
          <Typography.Text type="success">{formatMoney(r.outstanding.slice(1))} cr</Typography.Text>
        ) : (
          formatMoney(r.outstanding)
        ),
    },
    {
      key: 'inspect',
      title: '',
      render: (r) => (
        <Button
          size="small"
          icon={<EyeOutlined />}
          onClick={() => {
            setInspectId(r.customer.id);
          }}
        >
          Invoices ({r.invoice_count})
        </Button>
      ),
    },
  ];

  return (
    <>
      <NxPageHeader
        title="AR ageing"
        description={
          report === undefined
            ? 'Open customer receivables bucketed by days past due.'
            : `Open receivables as of ${formatDate(report.as_of)}.`
        }
      />
      {report !== undefined && (
        <Card style={{ marginBottom: 16 }}>
          <Flex gap={32} wrap>
            <Statistic title="Current" value={formatMoney(report.totals.current)} />
            <Statistic title="1–30 days" value={formatMoney(report.totals.days_1_30)} />
            <Statistic title="31–60 days" value={formatMoney(report.totals.days_31_60)} />
            <Statistic title="61–90 days" value={formatMoney(report.totals.days_61_90)} />
            <Statistic title="90+ days" value={formatMoney(report.totals.days_90_plus)} />
            <Statistic title="Total invoice due" value={formatMoney(report.totals.total_due)} />
          </Flex>
        </Card>
      )}
      <Card>
        <NxDataTable<CustomerAgeingRow>
          tableKey="billing.ageing"
          columns={columns}
          rowKey={(r) => r.customer.id}
          list={list}
          page={paged}
          loading={ageing.isFetching}
          error={ageing.error}
          onRetry={() => {
            void ageing.refetch();
          }}
          searchPlaceholder="Search customer name"
          empty={<Empty description="No open receivables match." />}
          filters={
            <>
              <BranchFilter list={list} />
              <DatePicker
                aria-label="As of date"
                format="D MMM YYYY"
                placeholder="As of date"
                // Ageing uses current balances: it can project ahead, not rebuild the past.
                disabledDate={(d) => d.isBefore(dayjs(), 'day')}
                value={
                  list.state.filters.as_of === undefined ? null : dayjs(list.state.filters.as_of)
                }
                onChange={(d) => {
                  list.update({ filters: { as_of: d?.format('YYYY-MM-DD') ?? '' } });
                }}
              />
              <Checkbox
                checked={list.state.filters.only_overdue === 'true'}
                onChange={(e) => {
                  list.update({ filters: { only_overdue: e.target.checked ? 'true' : '' } });
                }}
              >
                Overdue only
              </Checkbox>
            </>
          }
        />
      </Card>
      {inspectId !== null && (
        <AgeingDrawer
          customerId={inspectId}
          asOf={list.state.filters.as_of}
          branchId={list.state.filters.branch_id}
          onClose={() => {
            setInspectId(null);
          }}
        />
      )}
    </>
  );
}
