import { useQuery } from '@tanstack/react-query';
import { Card, Descriptions, Flex, Skeleton, Table, Typography } from 'antd';
import { Link, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate, formatDateTime } from '@/utils/dates';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';

export function CreditNoteDetailPage() {
  const { creditNoteId = '' } = useParams();
  const to = useWorkspacePath();
  const note = useQuery({
    queryKey: billingKeys.creditNote(creditNoteId),
    queryFn: () => billingApi.creditNote(creditNoteId),
  });
  if (note.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (note.isError) {
    return <ApiErrorState error={note.error} onRetry={() => void note.refetch()} />;
  }
  const n = note.data;
  const taxRows: [string, string][] = [
    ['Taxable value', n.subtotal],
    ['CGST', n.cgst_total],
    ['SGST', n.sgst_total],
    ['IGST', n.igst_total],
    ['Cess', n.cess_total],
    ['Round off', n.round_off],
  ];
  return (
    <>
      <NxPageHeader
        title={`Credit note ${n.number}`}
        description={`${formatMoney(n.grand_total)} on ${formatDate(n.credit_date)} · ${n.reason}`}
      />
      <Card title="Details" style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, sm: 2, lg: 3 }} size="small">
          <Descriptions.Item label="Invoice">
            <DocLink type="invoice" id={n.invoice.id}>
              {n.invoice.name}
            </DocLink>
          </Descriptions.Item>
          <Descriptions.Item label="Customer">
            {n.customer === null ? (
              'Walk-in'
            ) : (
              <Link to={to(`customers/${n.customer.id}`)}>{n.customer.name}</Link>
            )}
          </Descriptions.Item>
          <Descriptions.Item label="Branch">
            {n.branch.name} ({n.branch.code})
          </Descriptions.Item>
          <Descriptions.Item label="Reason">{n.reason}</Descriptions.Item>
          <Descriptions.Item label="Issued by">
            {n.created_by.name}, {formatDateTime(n.created_at)}
          </Descriptions.Item>
        </Descriptions>
      </Card>
      <Card title="Items returned" style={{ marginBottom: 16 }}>
        <Table
          rowKey="position"
          size="small"
          pagination={false}
          dataSource={n.lines ?? []}
          columns={[
            {
              title: 'Item',
              key: 'item',
              render: (_, l) => (
                <Flex vertical>
                  <span>{l.name}</span>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {l.sku}
                  </Typography.Text>
                </Flex>
              ),
            },
            { title: 'Qty', key: 'qty', align: 'right', render: (_, l) => l.qty },
            {
              title: 'Back to stock',
              key: 'restock',
              render: (_, l) => (l.restock ? 'Yes' : 'No (damaged or not resellable)'),
            },
            {
              title: 'Taxable',
              key: 'taxable',
              align: 'right',
              render: (_, l) => formatMoney(l.taxable_value),
            },
            {
              title: 'Tax',
              key: 'tax',
              align: 'right',
              render: (_, l) => formatMoney(l.tax_total),
            },
            {
              title: 'Amount',
              key: 'total',
              align: 'right',
              render: (_, l) => formatMoney(l.line_total),
            },
          ]}
        />
      </Card>
      <Flex gap={16} wrap>
        <Card title="Totals" style={{ flex: '1 1 320px' }}>
          <Descriptions column={1} size="small" bordered>
            {taxRows
              .filter(([label, value]) => label === 'Taxable value' || !isZero(value))
              .map(([label, value]) => (
                <Descriptions.Item key={label} label={label}>
                  {formatMoney(value)}
                </Descriptions.Item>
              ))}
            <Descriptions.Item label="Total">
              <Typography.Text strong>{formatMoney(n.grand_total)}</Typography.Text>
            </Descriptions.Item>
          </Descriptions>
        </Card>
        <Card title="Where the money went" style={{ flex: '1 1 320px' }}>
          <Descriptions column={1} size="small" bordered>
            <Descriptions.Item label="Taken off the invoice">
              {formatMoney(n.applied_to_invoice)}
            </Descriptions.Item>
            <Descriptions.Item label="Refunded">{formatMoney(n.refunded)}</Descriptions.Item>
            <Descriptions.Item label="Kept on account">
              {formatMoney(n.kept_on_account)}
            </Descriptions.Item>
            {(n.refunds ?? []).map((r, i) => (
              <Descriptions.Item key={`${r.payment_mode.id}-${String(i)}`} label="Refund">
                {r.payment_mode.name} {formatMoney(r.amount)}
                {r.reference === '' ? '' : ` · ${r.reference}`}
              </Descriptions.Item>
            ))}
          </Descriptions>
        </Card>
      </Flex>
    </>
  );
}
