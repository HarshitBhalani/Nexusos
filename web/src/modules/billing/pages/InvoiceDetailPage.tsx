import { DollarOutlined, PrinterOutlined, RollbackOutlined } from '@ant-design/icons';
import { useQuery } from '@tanstack/react-query';
import { Alert, Button, Card, Descriptions, Flex, Skeleton, Table, Typography } from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { PaperSelect, PrintArea } from '@/modules/pos/components/Receipt';
import { ReturnModal } from '@/modules/pos/components/ReturnModal';
import { usePaper } from '@/modules/pos/model/paper';
import { formatDate, formatDateTime } from '@/utils/dates';
import { cmp, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import {
  BILLING_PERM,
  billingApi,
  billingKeys,
  type InvoiceDetail,
  type InvoiceLine,
  type InvoicePayment,
} from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import {
  CHANNEL_LABELS,
  customerOf,
  DOC_KIND_LABELS,
  INVOICE_STATUS,
  isOverdue,
  labelOf,
  PAYMENT_SOURCE_LABELS,
  PAYMENT_STATUS,
} from '../model/labels';

const TAX_STATUS_LABELS: Readonly<Record<string, string>> = {
  signed_off: 'signed off',
  provisional: 'provisional',
  draft: 'draft',
  unresolved: 'unresolved',
};

function Totals({ inv }: { inv: InvoiceDetail }) {
  const rows: [string, string][] = [
    ['Taxable value', inv.subtotal],
    ...(isZero(inv.discount_total) ? [] : [['Discounts', inv.discount_total] as [string, string]]),
    ...(inv.inter_state
      ? [['IGST', inv.igst_total] as [string, string]]
      : [
          ['CGST', inv.cgst_total] as [string, string],
          ['SGST', inv.sgst_total] as [string, string],
        ]),
    ...(isZero(inv.cess_total) ? [] : [['Cess', inv.cess_total] as [string, string]]),
    ...(isZero(inv.round_off) ? [] : [['Round off', inv.round_off] as [string, string]]),
  ];
  return (
    <Descriptions column={1} size="small" bordered style={{ maxWidth: 420, marginLeft: 'auto' }}>
      {rows.map(([label, value]) => (
        <Descriptions.Item key={label} label={label}>
          {formatMoney(value)}
        </Descriptions.Item>
      ))}
      <Descriptions.Item label="Total">
        <Typography.Text strong>{formatMoney(inv.grand_total)}</Typography.Text>
      </Descriptions.Item>
      <Descriptions.Item label="Paid">{formatMoney(inv.amount_paid)}</Descriptions.Item>
      {!isZero(inv.amount_credited) && (
        <Descriptions.Item label="Credited (returns)">
          {formatMoney(inv.amount_credited)}
        </Descriptions.Item>
      )}
      <Descriptions.Item label="Due">
        <Typography.Text strong type={isZero(inv.amount_due) ? undefined : 'danger'}>
          {formatMoney(inv.amount_due)}
        </Typography.Text>
      </Descriptions.Item>
    </Descriptions>
  );
}

export function InvoiceDetailPage() {
  const { invoiceId = '' } = useParams();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const can = usePermissionIn();
  const [paper, setPaper] = usePaper();
  const [returning, setReturning] = useState(false);
  const invoice = useQuery({
    queryKey: billingKeys.invoice(invoiceId),
    queryFn: () => billingApi.invoice(invoiceId),
  });

  if (invoice.isPending) {
    return <Skeleton active paragraph={{ rows: 10 }} />;
  }
  if (invoice.isError) {
    return <ApiErrorState error={invoice.error} onRetry={() => void invoice.refetch()} />;
  }
  const inv = invoice.data;
  const issued = inv.status === 'finalised';
  const payment = labelOf(PAYMENT_STATUS, inv.payment_status);
  const status = labelOf(INVOICE_STATUS, inv.status);
  const canReturn =
    issued &&
    can(BILLING_PERM.creditNote, inv.branch.id) &&
    inv.lines.some((l) => cmp(l.returned_qty, l.qty) < 0);
  const canReceive =
    issued &&
    inv.customer !== null &&
    cmp(inv.amount_due, '0') > 0 &&
    can(BILLING_PERM.paymentRecord, inv.branch.id);
  const overdue = isOverdue(inv, dayjs().format('YYYY-MM-DD'));

  return (
    <>
      <NxPageHeader
        title={`${DOC_KIND_LABELS[inv.doc_kind] ?? 'Invoice'} ${inv.number ?? '(draft)'}`}
        extra={
          <>
            <NxStatusBadge label={status.label} tone={status.tone} />
            {issued && <NxStatusBadge label={payment.label} tone={payment.tone} />}
          </>
        }
        description={`${customerOf(inv)} · ${formatDate(inv.invoice_date)} · ${inv.branch.name}`}
        actions={
          <>
            {canReceive && inv.customer !== null && (
              <Button
                type="primary"
                icon={<DollarOutlined />}
                onClick={() => {
                  const customer = inv.customer;
                  if (customer === null) {
                    return;
                  }
                  const q = new URLSearchParams({
                    customer_id: customer.id,
                    customer_name: customer.name,
                    branch_id: inv.branch.id,
                    invoice_id: inv.id,
                  });
                  void navigate(`${to('billing/payments/new')}?${q.toString()}`);
                }}
              >
                Record payment
              </Button>
            )}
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
            {issued && (
              <>
                <PaperSelect value={paper} onChange={setPaper} />
                <Button
                  icon={<PrinterOutlined />}
                  onClick={() => {
                    window.print();
                  }}
                >
                  Print
                </Button>
              </>
            )}
          </>
        }
      />
      {overdue && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={`Overdue: ${formatMoney(inv.amount_due)} was due by ${formatDate(inv.due_date)}.`}
        />
      )}
      <Card title="Details" style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, sm: 2, lg: 3 }} size="small">
          <Descriptions.Item label="Customer">
            {inv.customer === null ? (
              customerOf(inv)
            ) : (
              <Link to={to(`customers/${inv.customer.id}`)}>{inv.customer.name}</Link>
            )}
          </Descriptions.Item>
          <Descriptions.Item label="Phone">{inv.customer_phone ?? '—'}</Descriptions.Item>
          <Descriptions.Item label="Customer GSTIN">
            <span className="nx-mono">{inv.customer_gstin ?? '—'}</span>
          </Descriptions.Item>
          <Descriptions.Item label="Invoice date">{formatDate(inv.invoice_date)}</Descriptions.Item>
          <Descriptions.Item label="Due by">{formatDate(inv.due_date)}</Descriptions.Item>
          <Descriptions.Item label="Channel">
            {CHANNEL_LABELS[inv.channel] ?? inv.channel}
          </Descriptions.Item>
          <Descriptions.Item label="Branch">
            {inv.branch.name} ({inv.branch.code})
          </Descriptions.Item>
          <Descriptions.Item label="Our GSTIN">
            <span className="nx-mono">{inv.supplier_gstin ?? '—'}</span>
          </Descriptions.Item>
          <Descriptions.Item label="Place of supply">
            {inv.place_of_supply_state} {inv.inter_state ? '(inter-state)' : '(intra-state)'}
          </Descriptions.Item>
          <Descriptions.Item label="Prices">
            {inv.pricing_tax_mode === 'inclusive' ? 'Include tax' : 'Exclude tax'}
          </Descriptions.Item>
          <Descriptions.Item label="Tax rules">
            {inv.tax_rule_version} (
            {TAX_STATUS_LABELS[inv.tax_validation_status] ?? inv.tax_validation_status})
          </Descriptions.Item>
          <Descriptions.Item label="Billed by">{inv.created_by.name}</Descriptions.Item>
          <Descriptions.Item label="Issued">{formatDateTime(inv.finalised_at)}</Descriptions.Item>
          {inv.pos_session_id !== null && (
            <Descriptions.Item label="Till session">
              <Link to={`${to('billing/till-sessions')}?session=${inv.pos_session_id}`}>
                View session
              </Link>
            </Descriptions.Item>
          )}
          <Descriptions.Item label="Notes">{inv.notes === '' ? '—' : inv.notes}</Descriptions.Item>
        </Descriptions>
        {inv.declaration !== '' && (
          <Typography.Paragraph type="secondary" style={{ marginTop: 12, marginBottom: 0 }}>
            {inv.declaration}
          </Typography.Paragraph>
        )}
      </Card>
      <Card title="Items" style={{ marginBottom: 16 }}>
        <Table<InvoiceLine>
          rowKey="position"
          size="small"
          pagination={false}
          dataSource={inv.lines}
          scroll={{ x: 900 }}
          columns={[
            {
              title: 'Item',
              key: 'item',
              render: (_, l) => (
                <Flex vertical>
                  <span>{l.name}</span>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {l.sku}
                    {l.hsn_code === null ? '' : ` · HSN ${l.hsn_code}`}
                  </Typography.Text>
                </Flex>
              ),
            },
            {
              title: 'Qty',
              key: 'qty',
              align: 'right',
              render: (_, l) => (
                <>
                  {l.qty} {l.unit.code}
                  {!isZero(l.returned_qty) && (
                    <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12 }}>
                      {l.returned_qty} returned
                    </Typography.Text>
                  )}
                </>
              ),
            },
            {
              title: 'Rate',
              key: 'rate',
              align: 'right',
              render: (_, l) => formatMoney(l.unit_price),
            },
            {
              title: 'Discount',
              key: 'discount',
              align: 'right',
              render: (_, l) => (isZero(l.discount) ? '—' : formatMoney(l.discount)),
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
              render: (_, l) => `${formatMoney(l.tax_total)} (${l.tax_rate}%)`,
            },
            {
              title: 'Amount',
              key: 'total',
              align: 'right',
              render: (_, l) => formatMoney(l.line_total),
            },
          ]}
        />
        <div style={{ marginTop: 16 }}>
          <Totals inv={inv} />
        </div>
      </Card>
      <Card title="Payments" style={{ marginBottom: 16 }}>
        <Table<InvoicePayment>
          rowKey={(p) => p.payment_id}
          size="small"
          pagination={false}
          dataSource={inv.payments}
          locale={{ emptyText: 'Nothing paid yet.' }}
          columns={[
            {
              title: 'Number',
              key: 'number',
              render: (_, p) => (
                <DocLink type="payment" id={p.payment_id}>
                  {p.number ?? PAYMENT_SOURCE_LABELS[p.source] ?? 'Payment'}
                </DocLink>
              ),
            },
            { title: 'Date', key: 'date', render: (_, p) => formatDate(p.received_on) },
            { title: 'Mode', key: 'mode', render: (_, p) => p.payment_mode.name },
            {
              title: 'Reference',
              key: 'ref',
              render: (_, p) => (p.reference === '' ? '—' : p.reference),
            },
            {
              title: 'Applied',
              key: 'amount',
              align: 'right',
              render: (_, p) => formatMoney(p.amount),
            },
          ]}
        />
      </Card>
      {inv.credit_notes.length > 0 && (
        <Card title="Credit notes" style={{ marginBottom: 16 }}>
          <Table
            rowKey="id"
            size="small"
            pagination={false}
            dataSource={inv.credit_notes}
            columns={[
              {
                title: 'Number',
                key: 'number',
                render: (_, cn) => (
                  <DocLink type="credit_note" id={cn.id}>
                    {cn.number}
                  </DocLink>
                ),
              },
              { title: 'Date', key: 'date', render: (_, cn) => formatDate(cn.credit_date) },
              { title: 'Reason', key: 'reason', render: (_, cn) => cn.reason },
              {
                title: 'Amount',
                key: 'amount',
                align: 'right',
                render: (_, cn) => formatMoney(cn.grand_total),
              },
            ]}
          />
        </Card>
      )}
      {issued && <PrintArea invoice={inv} paper={paper} />}
      {returning && (
        <ReturnModal
          invoice={inv}
          onClose={() => {
            setReturning(false);
          }}
        />
      )}
    </>
  );
}
