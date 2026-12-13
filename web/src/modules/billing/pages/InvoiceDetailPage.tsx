import {
  CheckOutlined,
  CloseCircleOutlined,
  DeleteOutlined,
  DollarOutlined,
  EditOutlined,
  PrinterOutlined,
  RollbackOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  DatePicker,
  Descriptions,
  Flex,
  Form,
  Input,
  Modal,
  Skeleton,
  Table,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { PaperSelect, PrintArea } from '@/modules/pos/components/Receipt';
import { ReturnModal } from '@/modules/pos/components/ReturnModal';
import { usePaper } from '@/modules/pos/model/paper';
import { DocumentPrintButton } from '@/modules/printing';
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

type InvoiceModal = 'edit' | 'finalise' | 'discard' | 'cancel' | null;

function DraftAndCancelModals({
  inv,
  mode,
  canOverrideCredit,
  onClose,
}: {
  inv: InvoiceDetail;
  mode: Exclude<InvoiceModal, null>;
  canOverrideCredit: boolean;
  onClose: () => void;
}) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const [finKey] = useState(() => crypto.randomUUID());
  const [dueDate, setDueDate] = useState<Dayjs | null>(() =>
    inv.due_date === null ? null : dayjs(inv.due_date),
  );
  const [notes, setNotes] = useState(inv.notes);
  const [overrideCredit, setOverrideCredit] = useState(false);
  const [reason, setReason] = useState('');

  const mut = useMutation({
    mutationFn: async () => {
      if (mode === 'edit') {
        return billingApi.updateDraftInvoice(inv.id, {
          version: inv.version,
          due_date: dueDate === null ? null : dueDate.format('YYYY-MM-DD'),
          notes: notes.trim(),
        });
      }
      if (mode === 'finalise') {
        return billingApi.finaliseInvoice(
          inv.id,
          { version: inv.version, override_credit_limit: overrideCredit },
          finKey,
        );
      }
      if (mode === 'discard') {
        return billingApi.discardInvoice(inv.id, { version: inv.version, reason: reason.trim() });
      }
      return billingApi.requestCancellation(inv.id, {
        version: inv.version,
        reason: reason.trim(),
      });
    },
    onSuccess: async (res) => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      if (mode === 'cancel') {
        const c = res as { status: string };
        void message.success(
          c.status === 'review_required'
            ? 'Cancellation requested — queued for supply review.'
            : 'Cancellation requested — ready for approval.',
        );
        onClose();
        void navigate(to('billing/cancellations'));
        return;
      }
      const msgs = {
        edit: 'Draft updated.',
        finalise: 'Invoice finalised and posted to receivables.',
        discard: 'Draft discarded and order quantities released.',
      };
      void message.success(msgs[mode]);
      onClose();
    },
  });

  const titles = {
    edit: 'Edit draft invoice',
    finalise: 'Finalise invoice',
    discard: 'Discard draft invoice',
    cancel: `Request cancellation · ${inv.number ?? ''}`,
  };

  return (
    <Modal
      open
      title={titles[mode]}
      onCancel={onClose}
      okText={
        mode === 'edit'
          ? 'Save changes'
          : mode === 'finalise'
            ? 'Finalise invoice'
            : mode === 'discard'
              ? 'Discard draft'
              : 'Request cancellation'
      }
      okButtonProps={{
        danger: mode === 'discard' || mode === 'cancel',
        loading: mut.isPending,
        disabled: (mode === 'discard' || mode === 'cancel') && reason.trim() === '',
      }}
      onOk={() => {
        mut.mutate();
      }}
    >
      <Form layout="vertical">
        <FormAlert message={describeFormError(mut.error)} />
        {mode === 'edit' && (
          <>
            <Form.Item label="Due date">
              <DatePicker
                format="D MMM YYYY"
                style={{ width: '100%' }}
                value={dueDate}
                onChange={(d) => {
                  setDueDate(d);
                }}
              />
            </Form.Item>
            <Form.Item label="Notes">
              <Input.TextArea
                rows={3}
                maxLength={2000}
                value={notes}
                onChange={(e) => {
                  setNotes(e.target.value);
                }}
              />
            </Form.Item>
          </>
        )}
        {mode === 'finalise' && (
          <Flex vertical gap={12}>
            <Alert
              type="info"
              showIcon
              title={`Assigns an invoice number, checks credit terms, and posts ${formatMoney(inv.grand_total)} to ${customerOf(inv)}.`}
            />
            {canOverrideCredit && (
              <Checkbox
                checked={overrideCredit}
                onChange={(e) => {
                  setOverrideCredit(e.target.checked);
                }}
              >
                Override customer credit limit if exceeded
              </Checkbox>
            )}
          </Flex>
        )}
        {(mode === 'discard' || mode === 'cancel') && (
          <Form.Item label={mode === 'discard' ? 'Discard reason' : 'Cancellation reason'} required>
            <Input.TextArea
              rows={3}
              maxLength={500}
              placeholder="Explain why (stored in audit log)"
              value={reason}
              onChange={(e) => {
                setReason(e.target.value);
              }}
            />
          </Form.Item>
        )}
      </Form>
    </Modal>
  );
}

export function InvoiceDetailPage() {
  const { invoiceId = '' } = useParams();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const can = usePermissionIn();
  const [paper, setPaper] = usePaper();
  const [returning, setReturning] = useState(false);
  const [modal, setModal] = useState<InvoiceModal>(null);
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
  const isDraft = inv.status === 'draft';
  const payment = labelOf(PAYMENT_STATUS, inv.payment_status);
  const status = labelOf(INVOICE_STATUS, inv.status);
  const canManageDraft = isDraft && can(BILLING_PERM.invoiceManage, inv.branch.id);
  const canCancelInvoice =
    issued &&
    isZero(inv.amount_paid) &&
    isZero(inv.amount_credited) &&
    can(BILLING_PERM.invoiceCancel, inv.branch.id);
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
        title={`${DOC_KIND_LABELS[inv.doc_kind] ?? 'Invoice'} ${inv.number ?? inv.draft_ref ?? '(draft)'}`}
        extra={
          <>
            <NxStatusBadge label={status.label} tone={status.tone} />
            {issued && <NxStatusBadge label={payment.label} tone={payment.tone} />}
          </>
        }
        description={`${customerOf(inv)} · ${formatDate(inv.invoice_date)} · ${inv.branch.name}`}
        actions={
          <>
            {canManageDraft && (
              <>
                <Button
                  type="primary"
                  icon={<CheckOutlined />}
                  onClick={() => {
                    setModal('finalise');
                  }}
                >
                  Finalise
                </Button>
                <Button
                  icon={<EditOutlined />}
                  onClick={() => {
                    setModal('edit');
                  }}
                >
                  Edit draft
                </Button>
                <Button
                  danger
                  icon={<DeleteOutlined />}
                  onClick={() => {
                    setModal('discard');
                  }}
                >
                  Discard
                </Button>
              </>
            )}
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
            {canCancelInvoice && (
              <Button
                danger
                icon={<CloseCircleOutlined />}
                onClick={() => {
                  setModal('cancel');
                }}
              >
                Cancel invoice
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
                <DocumentPrintButton
                  docType="invoice"
                  docId={inv.id}
                  filename={`${inv.number ?? 'invoice'}.pdf`}
                />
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
      {isDraft && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title="Draft invoice — no official invoice number has been assigned and receivables remain unaffected until finalised."
        />
      )}
      {inv.status === 'discarded' && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title={`Discarded ${inv.discarded_at ? formatDateTime(inv.discarded_at) : ''}${inv.discard_reason ? `: ${inv.discard_reason}` : ''}`}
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
      {modal !== null && (
        <DraftAndCancelModals
          inv={inv}
          mode={modal}
          canOverrideCredit={can(BILLING_PERM.creditOverride, inv.branch.id)}
          onClose={() => {
            setModal(null);
          }}
        />
      )}
    </>
  );
}
