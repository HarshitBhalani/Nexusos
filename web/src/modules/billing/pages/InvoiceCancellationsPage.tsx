import { CheckOutlined, CloseOutlined, SafetyCertificateOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Empty,
  Flex,
  Form,
  Input,
  Modal,
  Radio,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { describeFormError } from '@/components/forms/formErrors';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { formatDateTime } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import { BILLING_PERM, billingApi, billingKeys, type InvoiceCancellation } from '../api/billingApi';
import { DocLink } from '../components/DocLinks';
import { BranchFilter } from '../components/filters';
import { CANCELLATION_STATUS, CHANNEL_LABELS, labelOf } from '../model/labels';

const CANCELLATION_LIST: ListSpec = {
  filters: ['branch_id', 'invoice_id', 'status'],
  defaultSort: '-requested_at',
};

type ActiveModal =
  | { kind: 'review'; row: InvoiceCancellation }
  | { kind: 'approve'; row: InvoiceCancellation }
  | { kind: 'reject'; row: InvoiceCancellation };

function CancellationModal({ action, onClose }: { action: ActiveModal; onClose: () => void }) {
  const { row, kind } = action;
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [form] = Form.useForm<{ note?: string }>();
  const [goodsRecovered, setGoodsRecovered] = useState(true);
  const [supplyStatus, setSupplyStatus] = useState<'not_supplied' | 'supplied' | undefined>();

  const mut = useMutation({
    mutationFn: (values: { note?: string }) => {
      if (kind === 'review') {
        return billingApi.reviewCancellation(row.id, {
          version: row.version,
          decision_note: values.note?.trim() ?? '',
          supply_facts_confirmed: {
            supply_status: supplyStatus ?? 'not_supplied',
            goods_recovered: supplyStatus === 'not_supplied' && goodsRecovered,
          },
        });
      }
      if (kind === 'approve') {
        return billingApi.approveCancellation(row.id, {
          version: row.version,
          reason: values.note?.trim(),
        });
      }
      return billingApi.rejectCancellation(row.id, {
        version: row.version,
        reason: values.note?.trim() ?? '',
      });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      const labels = {
        review:
          supplyStatus === 'supplied'
            ? 'Goods were supplied, so the request was closed. Issue a credit note instead.'
            : 'Supply review recorded; cancellation is ready to approve.',
        approve: 'Invoice cancelled and receivables reversed.',
        reject: 'Cancellation request rejected; invoice remains issued.',
      };
      void message.success(labels[kind]);
      onClose();
    },
  });

  const title =
    kind === 'review'
      ? `Review supply facts · ${row.invoice_number ?? ''}`
      : kind === 'approve'
        ? `Approve cancellation · ${row.invoice_number ?? ''}`
        : `Reject cancellation · ${row.invoice_number ?? ''}`;

  return (
    <Modal
      open
      title={title}
      onCancel={onClose}
      okText={
        kind === 'review'
          ? 'Confirm review'
          : kind === 'approve'
            ? 'Approve & cancel invoice'
            : 'Reject request'
      }
      okButtonProps={{
        danger: kind !== 'review',
        loading: mut.isPending,
        disabled: kind === 'review' && supplyStatus === undefined,
      }}
      onOk={() => {
        form.submit();
      }}
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={(values) => {
          mut.mutate(values);
        }}
      >
        <FormAlert message={describeFormError(mut.error)} />
        {kind === 'review' && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 12 }}
            title="Goods on this invoice may have left. Confirm what actually happened: supplied goods can only be corrected with a credit note."
          />
        )}
        {kind === 'approve' && (
          <Alert
            type="warning"
            showIcon
            style={{ marginBottom: 12 }}
            title={`Approving cancels invoice ${row.invoice_number ?? ''}, posts an AR reversal credit for ${formatMoney(row.grand_total)}, and releases invoiced quantities back onto orders.`}
          />
        )}
        {kind === 'review' && (
          <Flex vertical gap={8} style={{ marginBottom: 12 }}>
            <Radio.Group
              aria-label="Confirmed supply status"
              value={supplyStatus}
              onChange={(e) => {
                setSupplyStatus(e.target.value as 'not_supplied' | 'supplied');
              }}
            >
              <Flex vertical gap={4}>
                <Radio value="not_supplied">Not supplied: the customer never received the goods</Radio>
                <Radio value="supplied">Supplied: the customer received the goods</Radio>
              </Flex>
            </Radio.Group>
            {supplyStatus === 'not_supplied' && (
              <Checkbox
                checked={goodsRecovered}
                onChange={(e) => {
                  setGoodsRecovered(e.target.checked);
                }}
              >
                Goods are back with us
              </Checkbox>
            )}
          </Flex>
        )}
        <Form.Item
          name="note"
          label={kind === 'reject' ? 'Rejection reason' : 'Decision note (optional)'}
          rules={
            kind === 'reject'
              ? [{ required: true, message: 'Provide a reason for rejecting this request.' }]
              : []
          }
        >
          <Input.TextArea rows={3} maxLength={500} placeholder="Add context for audit log" />
        </Form.Item>
      </Form>
    </Modal>
  );
}

export function InvoiceCancellationsPage() {
  const list = useListState(CANCELLATION_LIST);
  const can = usePermissionIn();
  const to = useWorkspacePath();
  const [active, setActive] = useState<ActiveModal | null>(null);

  const cancellations = useQuery({
    queryKey: billingKeys.cancellations(list.apiParams),
    queryFn: () => billingApi.cancellations(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<InvoiceCancellation>[] = [
    {
      key: 'invoice',
      title: 'Invoice',
      hideable: false,
      render: (c) => (
        <DocLink type="invoice" id={c.invoice_id}>
          {c.invoice_number ?? c.invoice_id.slice(0, 8)}
        </DocLink>
      ),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (c) =>
        c.customer === null ? (
          c.customer_name
        ) : (
          <Link to={to(`customers/${c.customer.id}`)}>{c.customer.name}</Link>
        ),
    },
    { key: 'branch', title: 'Branch', render: (c) => c.branch.name },
    {
      key: 'channel',
      title: 'Channel',
      defaultHidden: true,
      render: (c) => CHANNEL_LABELS[c.channel] ?? c.channel,
    },
    {
      key: 'grand_total',
      title: 'Amount',
      align: 'right',
      render: (c) => formatMoney(c.grand_total),
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (c) => {
        const s = labelOf(CANCELLATION_STATUS, c.status);
        return <NxStatusBadge label={s.label} tone={s.tone} />;
      },
    },
    {
      key: 'reason',
      title: 'Reason',
      render: (c) => (
        <Typography.Text ellipsis={{ tooltip: c.reason }} style={{ maxWidth: 220 }}>
          {c.reason}
        </Typography.Text>
      ),
    },
    {
      key: 'requested_at',
      title: 'Requested',
      sortKey: 'requested_at',
      render: (c) => formatDateTime(c.requested_at),
    },
    {
      key: 'actions',
      title: 'Actions',
      render: (c) => (
        <Flex gap={6}>
          {c.status === 'review_required' && can(BILLING_PERM.invoiceReview, c.branch.id) && (
            <Button
              size="small"
              icon={<SafetyCertificateOutlined />}
              onClick={() => {
                setActive({ kind: 'review', row: c });
              }}
            >
              Review
            </Button>
          )}
          {c.status === 'requested' && can(BILLING_PERM.invoiceCancel, c.branch.id) && (
            <>
              <Button
                size="small"
                type="primary"
                danger
                icon={<CheckOutlined />}
                onClick={() => {
                  setActive({ kind: 'approve', row: c });
                }}
              >
                Approve
              </Button>
              <Button
                size="small"
                icon={<CloseOutlined />}
                onClick={() => {
                  setActive({ kind: 'reject', row: c });
                }}
              >
                Reject
              </Button>
            </>
          )}
        </Flex>
      ),
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Invoice cancellations"
        description="Pending and completed cancellation requests for unsettled invoices, with supply-fact review when goods moved."
      />
      <Card>
        <NxDataTable<InvoiceCancellation>
          tableKey="billing.cancellations"
          columns={columns}
          rowKey={(c) => c.id}
          list={list}
          page={cancellations.data}
          loading={cancellations.isFetching}
          error={cancellations.error}
          onRetry={() => {
            void cancellations.refetch();
          }}
          empty={<Empty description="No cancellation requests match." />}
          filters={
            <>
              <BranchFilter list={list} />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                multiple
                options={Object.entries(CANCELLATION_STATUS).map(([value, meta]) => ({
                  value,
                  label: meta.label,
                }))}
              />
            </>
          }
        />
      </Card>
      {active !== null && (
        <CancellationModal
          action={active}
          onClose={() => {
            setActive(null);
          }}
        />
      )}
    </>
  );
}
