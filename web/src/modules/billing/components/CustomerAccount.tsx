import { DollarOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import {
  Button,
  Card,
  DatePicker,
  Descriptions,
  Flex,
  Skeleton,
  Statistic,
  Table,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate } from '@/utils/dates';
import { isNegative, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type LedgerLine } from '../api/billingApi';
import { LEDGER_DOC_LABELS } from '../model/labels';
import { DocLink } from './DocLinks';

const DAY = 'YYYY-MM-DD';

/** A balance as owed (positive) or held in advance (negative). */
function Balance({ value }: { value: string }) {
  if (isNegative(value)) {
    return <Typography.Text type="success">{formatMoney(value.slice(1))} advance</Typography.Text>;
  }
  return <>{formatMoney(value)}</>;
}

function Summary({ customerId, customerName }: { customerId: string; customerName: string }) {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const canRecord = usePermission(BILLING_PERM.paymentRecord);
  const account = useQuery({
    queryKey: billingKeys.account(customerId),
    queryFn: () => billingApi.account(customerId),
  });
  if (account.isPending) {
    return <Skeleton active paragraph={{ rows: 2 }} />;
  }
  if (account.isError) {
    return <ApiErrorState error={account.error} onRetry={() => void account.refetch()} compact />;
  }
  const a = account.data;
  const invoicesLink = (extra: string) =>
    `${to('billing/invoices')}?customer_id=${encodeURIComponent(customerId)}${extra}`;
  return (
    <Flex vertical gap={16}>
      <Flex gap={32} wrap align="flex-start">
        <Statistic
          title="Outstanding"
          value={
            isNegative(a.outstanding)
              ? formatMoney(a.outstanding.slice(1))
              : formatMoney(a.outstanding)
          }
          suffix={isNegative(a.outstanding) ? 'advance' : undefined}
        />
        <Statistic
          title="Available credit"
          value={a.available_credit === null ? 'No limit' : formatMoney(a.available_credit)}
        />
        <div>
          <Typography.Text type="secondary">Open invoices</Typography.Text>
          <div>
            <Link to={invoicesLink('&payment_status=unpaid,partial')}>
              {String(a.open_invoices.count)} · {formatMoney(a.open_invoices.amount_due)}
            </Link>
          </div>
        </div>
        <div>
          <Typography.Text type="secondary">Overdue</Typography.Text>
          <div>
            {a.overdue_invoices.count === 0 ? (
              'None'
            ) : (
              <Link to={invoicesLink('&overdue=true')}>
                <Typography.Text type="danger">
                  {String(a.overdue_invoices.count)} · {formatMoney(a.overdue_invoices.amount_due)}
                </Typography.Text>
              </Link>
            )}
          </div>
        </div>
        {canRecord && (
          <Button
            icon={<DollarOutlined />}
            style={{ marginLeft: 'auto' }}
            onClick={() => {
              const q = new URLSearchParams({
                customer_id: customerId,
                customer_name: customerName,
              });
              void navigate(`${to('billing/payments/new')}?${q.toString()}`);
            }}
          >
            Record payment
          </Button>
        )}
      </Flex>
      <Descriptions size="small" column={{ xs: 1, sm: 2, lg: 4 }}>
        <Descriptions.Item label="Credit limit">
          {a.credit_limit === null ? 'No limit' : formatMoney(a.credit_limit)}
        </Descriptions.Item>
        <Descriptions.Item label="Credit days">{a.credit_days ?? '—'}</Descriptions.Item>
        <Descriptions.Item label="Opening balance">
          <Balance value={a.opening_balance} />
        </Descriptions.Item>
        {a.group !== null && (
          <Descriptions.Item label={`Group ${a.group.name}`}>
            <Balance value={a.group.outstanding} /> owed
            {a.group.available_credit === null
              ? ''
              : ` · ${formatMoney(a.group.available_credit)} available`}
          </Descriptions.Item>
        )}
      </Descriptions>
      <CustomerAgeingStrip customerId={customerId} />
    </Flex>
  );
}

function CustomerAgeingStrip({ customerId }: { customerId: string }) {
  const ageing = useQuery({
    queryKey: billingKeys.customerAgeing(customerId, {}),
    queryFn: () => billingApi.customerAgeing(customerId),
  });
  const s = ageing.data?.summary;
  if (s === undefined || s.invoice_count === 0) {
    return null;
  }
  return (
    <Descriptions size="small" column={{ xs: 2, sm: 3, lg: 6 }} title="Ageing breakdown">
      <Descriptions.Item label="Current">{formatMoney(s.current)}</Descriptions.Item>
      <Descriptions.Item label="1–30d">{formatMoney(s.days_1_30)}</Descriptions.Item>
      <Descriptions.Item label="31–60d">{formatMoney(s.days_31_60)}</Descriptions.Item>
      <Descriptions.Item label="61–90d">{formatMoney(s.days_61_90)}</Descriptions.Item>
      <Descriptions.Item label="90+d">{formatMoney(s.days_90_plus)}</Descriptions.Item>
      <Descriptions.Item label="Unallocated">
        {formatMoney(s.unallocated_payments)}
      </Descriptions.Item>
    </Descriptions>
  );
}

function StatementTable({ customerId }: { customerId: string }) {
  const [range, setRange] = useState<{ from: string; to: string }>(() => ({
    from: dayjs().subtract(3, 'month').startOf('month').format(DAY),
    to: dayjs().format(DAY),
  }));
  const statement = useQuery({
    queryKey: billingKeys.ledger(customerId, range),
    queryFn: () => billingApi.ledger(customerId, range),
  });
  const s = statement.data;
  return (
    <Flex vertical gap={12}>
      <Flex gap={12} align="center" wrap>
        <Typography.Text strong>Statement</Typography.Text>
        <DatePicker.RangePicker
          aria-label="Statement period"
          format="D MMM YYYY"
          allowClear={false}
          value={[dayjs(range.from), dayjs(range.to)]}
          onChange={(r) => {
            const from = r?.[0];
            const until = r?.[1];
            if (from !== null && from !== undefined && until !== null && until !== undefined) {
              setRange({ from: from.format(DAY), to: until.format(DAY) });
            }
          }}
        />
      </Flex>
      {statement.isError ? (
        <ApiErrorState error={statement.error} onRetry={() => void statement.refetch()} compact />
      ) : (
        <Table<LedgerLine>
          rowKey="id"
          size="small"
          loading={statement.isPending}
          pagination={(s?.entries.length ?? 0) > 50 ? { pageSize: 50 } : false}
          dataSource={s?.entries ?? []}
          locale={{ emptyText: 'Nothing in this period.' }}
          title={() =>
            s === undefined ? null : (
              <Flex justify="space-between">
                <span>Opening balance on {formatDate(s.from)}</span>
                <Balance value={s.opening_balance} />
              </Flex>
            )
          }
          footer={() =>
            s === undefined ? null : (
              <Flex justify="space-between" wrap gap={12}>
                <span>
                  Debits {formatMoney(s.total_debit)} · Credits {formatMoney(s.total_credit)}
                </span>
                <span>
                  Closing balance on {formatDate(s.to)}:{' '}
                  <Typography.Text strong>
                    <Balance value={s.closing_balance} />
                  </Typography.Text>
                </span>
              </Flex>
            )
          }
          columns={[
            { title: 'Date', key: 'date', render: (_, l) => formatDate(l.entry_date) },
            {
              title: 'Document',
              key: 'doc',
              render: (_, l) => (
                <>
                  {LEDGER_DOC_LABELS[l.doc_type] ?? l.doc_type}{' '}
                  <DocLink type={l.doc_type} id={l.doc_id}>
                    {l.doc_number}
                  </DocLink>
                </>
              ),
            },
            { title: 'Branch', key: 'branch', render: (_, l) => l.branch.name },
            {
              title: 'Debit',
              key: 'debit',
              align: 'right',
              render: (_, l) => (isZero(l.debit) ? '' : formatMoney(l.debit)),
            },
            {
              title: 'Credit',
              key: 'credit',
              align: 'right',
              render: (_, l) => (isZero(l.credit) ? '' : formatMoney(l.credit)),
            },
            {
              title: 'Balance',
              key: 'balance',
              align: 'right',
              render: (_, l) => <Balance value={l.balance} />,
            },
          ]}
        />
      )}
    </Flex>
  );
}

/** Balance, credit and statement for one customer (receivables.ledger.view). */
export function CustomerAccount({
  customerId,
  customerName,
}: {
  customerId: string;
  customerName: string;
}) {
  return (
    <Card title="Account" style={{ marginBottom: 16 }}>
      <Flex vertical gap={24}>
        <Summary customerId={customerId} customerName={customerName} />
        <StatementTable customerId={customerId} />
      </Flex>
    </Card>
  );
}
