import { useQuery } from '@tanstack/react-query';
import { Card, Descriptions, Skeleton, Table, Typography } from 'antd';
import { Link, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate, formatDateTime } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { PAYMENT_SOURCE_LABELS } from '../model/labels';

export function PaymentDetailPage() {
  const { paymentId = '' } = useParams();
  const to = useWorkspacePath();
  const payment = useQuery({
    queryKey: billingKeys.payment(paymentId),
    queryFn: () => billingApi.payment(paymentId),
  });
  if (payment.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (payment.isError) {
    return <ApiErrorState error={payment.error} onRetry={() => void payment.refetch()} />;
  }
  const p = payment.data;
  const allocations = p.allocations ?? [];
  return (
    <>
      <NxPageHeader
        title={`${PAYMENT_SOURCE_LABELS[p.source] ?? 'Payment'} ${p.number ?? ''}`}
        description={`${formatMoney(p.amount)} by ${p.payment_mode.name} on ${formatDate(p.received_on)}`}
      />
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
          <Descriptions.Item label="Notes">{p.notes === '' ? '—' : p.notes}</Descriptions.Item>
        </Descriptions>
      </Card>
      <Card title="Applied to invoices">
        <Table
          rowKey={(a) => a.invoice.id}
          size="small"
          pagination={false}
          dataSource={allocations}
          locale={{ emptyText: 'Not applied to any invoice; it is held as an advance.' }}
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
        {!isZero(p.unallocated_amount) && (
          <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
            {formatMoney(p.unallocated_amount)} is held on the customer&apos;s account as an
            advance.
          </Typography.Paragraph>
        )}
      </Card>
    </>
  );
}
