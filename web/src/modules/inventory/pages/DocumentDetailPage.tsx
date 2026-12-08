import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Flex,
  Form,
  Input,
  Modal,
  Skeleton,
  Table,
  Typography,
} from 'antd';
import { useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDate, formatDateTime } from '@/utils/dates';
import {
  inventoryApi,
  inventoryKeys,
  shortagesOf,
  type DocLine,
  type Shortage,
  type StockDocument,
} from '../api/inventoryApi';
import {
  availableActions,
  chooseDirection,
  DOC_STATUS_INFO,
  DOC_TYPE_INFO,
  docReference,
  type DocAction,
} from '../model/documents';
import { formatQty, itemName } from '../model/format';

const ACTION_LABELS: Readonly<Record<DocAction, string>> = {
  edit: 'Edit',
  delete: 'Delete draft',
  post: 'Post',
  dispatch: 'Dispatch',
  submit: 'Send request',
  receive: 'Receive',
  fulfil: 'Send stock',
  reject: 'Decline',
  cancel: 'Withdraw request',
};

/** What confirming each action does, in plain words. */
function confirmText(d: StockDocument, action: DocAction): string {
  switch (action) {
    case 'post':
      return `Stock in ${d.branch.name} changes now and the document gets its number. A posted document can't be edited or deleted; correct mistakes with an adjustment.`;
    case 'dispatch':
      return `Stock leaves ${d.branch.name} now and is in transit until ${d.to_branch?.name ?? 'the other branch'} receives it.`;
    case 'receive':
      return `The items are added to ${d.to_branch?.name ?? 'your branch'}'s stock.`;
    case 'submit':
      return `${d.to_branch?.name ?? 'The other branch'} will see the request and can send the stock or decline.`;
    case 'cancel':
      return 'The request is withdrawn. The other branch can no longer answer it.';
    case 'fulfil':
      return 'A transfer draft with the requested items is created in your branch. Check the quantities, then dispatch it.';
    case 'delete':
      return d.request === null
        ? 'The draft is removed for good.'
        : 'The draft is removed and the request goes back to waiting for a reply.';
    default:
      return '';
  }
}

function ShortageTable({ lines }: { lines: readonly Shortage[] }) {
  return (
    <Table<Shortage>
      size="small"
      rowKey={(l) => l.sku}
      pagination={false}
      dataSource={[...lines]}
      columns={[
        { key: 'item', title: 'Item', render: (_v, l) => `${l.name} (${l.sku})` },
        {
          key: 'on_hand',
          title: 'On hand',
          align: 'right',
          render: (_v, l) => formatQty(l.on_hand),
        },
        {
          key: 'requested',
          title: 'Taking out',
          align: 'right',
          render: (_v, l) => formatQty(l.requested),
        },
      ]}
    />
  );
}

function RejectModal({ doc, onClose }: { doc: StockDocument; onClose: () => void }) {
  const [form] = Form.useForm<{ reason: string }>();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const reject = useMutation({
    mutationFn: (reason: string) => inventoryApi.reject(doc.id, reason),
    onSuccess: async () => {
      void message.success('Request declined.');
      await queryClient.invalidateQueries({ queryKey: inventoryKeys.all });
      onClose();
    },
  });
  return (
    <Modal
      open
      title={`Decline ${docReference(doc)}`}
      okText="Decline request"
      okButtonProps={{ danger: true }}
      confirmLoading={reject.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={(v) => {
          reject.mutate(v.reason.trim());
        }}
      >
        <Form.Item
          name="reason"
          label="Why can't you send it?"
          rules={[
            { required: true, whitespace: true, message: 'Say why, so the other branch knows.' },
            { max: 500 },
          ]}
        >
          <Input.TextArea autoSize={{ minRows: 2 }} autoFocus />
        </Form.Item>
      </Form>
      {reject.isError && <Alert type="error" showIcon title={describeFormError(reject.error)} />}
    </Modal>
  );
}

function useDocumentAction(doc: StockDocument) {
  const queryClient = useQueryClient();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { message } = App.useApp();
  const [warning, setWarning] = useState<{ action: 'post' | 'dispatch'; lines: Shortage[] } | null>(
    null,
  );
  const run = useMutation({
    mutationFn: async ({
      action,
      allowNegative = false,
    }: {
      action: DocAction;
      allowNegative?: boolean;
    }) => {
      switch (action) {
        case 'post':
          return inventoryApi.post(doc.id, allowNegative);
        case 'dispatch':
          return inventoryApi.dispatch(doc.id, allowNegative);
        case 'receive':
          return inventoryApi.receive(doc.id);
        case 'submit':
          return inventoryApi.submit(doc.id);
        case 'cancel':
          return inventoryApi.cancel(doc.id);
        case 'fulfil':
          return inventoryApi.fulfil(doc.id);
        case 'delete':
          await inventoryApi.remove(doc.id);
          return null;
        default:
          return null;
      }
    },
    onSuccess: async (result, { action }) => {
      setWarning(null);
      await queryClient.invalidateQueries({ queryKey: inventoryKeys.all });
      if (action === 'delete') {
        void message.success('Draft deleted.');
        void navigate(to('inventory/documents'));
      } else if (action === 'fulfil' && result !== null) {
        void message.success('Transfer draft created. Check it, then dispatch.');
        void navigate(to(`inventory/documents/${result.id}`));
      } else {
        void message.success(`${ACTION_LABELS[action]}: done.`);
      }
    },
    onError: (error, { action }) => {
      const e = toApiError(error);
      if (e.code === 'NEGATIVE_STOCK_WARNING' && (action === 'post' || action === 'dispatch')) {
        setWarning({ action, lines: shortagesOf(e.details) });
      }
    },
  });
  return { run, warning, setWarning };
}

function ActionError({ error }: { error: unknown }) {
  const e = toApiError(error);
  if (e.code === 'NEGATIVE_STOCK_WARNING') {
    return null;
  }
  let extra: ReactNode = null;
  if (e.code === 'INSUFFICIENT_STOCK') {
    extra = <ShortageTable lines={shortagesOf(e.details)} />;
  } else if (e.code === 'OPENING_STOCK_EXISTS') {
    const skus = Array.isArray(e.details?.skus) ? (e.details.skus as unknown[]).map(String) : [];
    extra = skus.length > 0 ? <span className="nx-mono">{skus.join(', ')}</span> : null;
  }
  return (
    <Alert
      type="error"
      showIcon
      style={{ marginBottom: 16 }}
      title={describeFormError(error)}
      description={extra}
    />
  );
}

function DocumentView({ doc }: { doc: StockDocument }) {
  const can = usePermissionIn();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const { modal } = App.useApp();
  const { run, warning, setWarning } = useDocumentAction(doc);
  const [rejecting, setRejecting] = useState(false);
  const actions = availableActions(doc).filter((a) => can(a.permission, a.branchId));
  const status = DOC_STATUS_INFO[doc.status];
  const info = DOC_TYPE_INFO[doc.type];

  const trigger = (action: DocAction) => {
    if (action === 'edit') {
      void navigate(to(`inventory/documents/${doc.id}/edit`));
      return;
    }
    if (action === 'reject') {
      setRejecting(true);
      return;
    }
    modal.confirm({
      title: `${ACTION_LABELS[action]} ${docReference(doc)}?`,
      content: confirmText(doc, action),
      okText: ACTION_LABELS[action],
      okButtonProps: { danger: action === 'delete' || action === 'cancel' },
      onOk: () => run.mutateAsync({ action }).catch(() => undefined),
    });
  };

  const second =
    doc.to_branch === null
      ? null
      : doc.type === 'request'
        ? { label: 'Asked from', value: doc.to_branch.name }
        : { label: 'Sent to', value: doc.to_branch.name };
  const showDirection = chooseDirection(doc.type);

  return (
    <>
      <NxPageHeader
        title={
          <span>
            {info.label} <span className="nx-mono">{docReference(doc)}</span>
          </span>
        }
        extra={<NxStatusBadge label={status.label} tone={status.tone} />}
        description={info.description}
        actions={actions.map((a) => (
          <Button
            key={a.action}
            type={
              a.action === 'edit' ||
              a.action === 'delete' ||
              a.action === 'cancel' ||
              a.action === 'reject'
                ? 'default'
                : 'primary'
            }
            danger={a.action === 'delete' || a.action === 'reject'}
            loading={run.isPending && run.variables.action === a.action}
            onClick={() => {
              trigger(a.action);
            }}
          >
            {ACTION_LABELS[a.action]}
          </Button>
        ))}
      />
      {run.isError && <ActionError error={run.error} />}
      {doc.status === 'rejected' && (
        <Alert
          type="warning"
          showIcon
          style={{ marginBottom: 16 }}
          title={`Declined by ${doc.decided_by?.name ?? 'the other branch'}`}
          description={doc.decision_note}
        />
      )}
      <Card style={{ marginBottom: 16 }}>
        <Descriptions column={{ xs: 1, md: 3 }} size="small">
          <Descriptions.Item label="Branch">{doc.branch.name}</Descriptions.Item>
          {second !== null && (
            <Descriptions.Item label={second.label}>{second.value}</Descriptions.Item>
          )}
          <Descriptions.Item label="Date">{formatDate(doc.document_date)}</Descriptions.Item>
          {doc.reason !== '' && <Descriptions.Item label="Reason">{doc.reason}</Descriptions.Item>}
          {doc.notes !== '' && <Descriptions.Item label="Notes">{doc.notes}</Descriptions.Item>}
          <Descriptions.Item label="Created">
            {doc.created_by.name}, {formatDateTime(doc.created_at)}
          </Descriptions.Item>
          {doc.posted_by !== null && (
            <Descriptions.Item
              label={
                doc.type === 'transfer' ? 'Dispatched' : doc.type === 'request' ? 'Sent' : 'Posted'
              }
            >
              {doc.posted_by.name}, {formatDateTime(doc.posted_at)}
            </Descriptions.Item>
          )}
          {doc.received_by !== null && (
            <Descriptions.Item label="Received">
              {doc.received_by.name}, {formatDateTime(doc.received_at)}
            </Descriptions.Item>
          )}
          {doc.request !== null && (
            <Descriptions.Item label="Answers request">
              <Link to={to(`inventory/documents/${doc.request.id}`)} className="nx-mono">
                {doc.request.number ?? 'Request'}
              </Link>
            </Descriptions.Item>
          )}
          {doc.fulfilment !== null && (
            <Descriptions.Item label="Answered with">
              <Link to={to(`inventory/documents/${doc.fulfilment.id}`)} className="nx-mono">
                {doc.fulfilment.number ?? 'Transfer draft'}
              </Link>
            </Descriptions.Item>
          )}
        </Descriptions>
      </Card>
      <Card title={`Items (${String(doc.lines?.length ?? doc.line_count)})`}>
        <Table<DocLine>
          size="small"
          rowKey={(l) => l.id}
          pagination={false}
          dataSource={doc.lines ?? []}
          locale={{ emptyText: 'No items yet. Edit the draft to add some.' }}
          columns={[
            {
              key: 'item',
              title: 'Item',
              render: (_v, l) => (
                <Flex vertical>
                  <span>{itemName(l.variant)}</span>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {l.variant.sku}
                  </Typography.Text>
                </Flex>
              ),
            },
            ...(showDirection
              ? [
                  {
                    key: 'direction',
                    title: doc.type === 'production' ? 'Made / used' : 'Add / remove',
                    render: (_v: unknown, l: DocLine) =>
                      doc.type === 'production'
                        ? l.direction === 'in'
                          ? 'Made'
                          : 'Used'
                        : l.direction === 'in'
                          ? 'Add'
                          : 'Remove',
                  },
                ]
              : []),
            {
              key: 'qty',
              title: 'Quantity',
              align: 'right',
              render: (_v, l) => formatQty(l.qty, l.variant.unit.code),
            },
            { key: 'note', title: 'Note', render: (_v, l) => (l.note === '' ? '—' : l.note) },
          ]}
        />
      </Card>
      {warning !== null && (
        <Modal
          open
          title="Some items will go below zero"
          okText={warning.action === 'post' ? 'Post anyway' : 'Dispatch anyway'}
          okButtonProps={{ danger: true }}
          confirmLoading={run.isPending}
          onOk={() => {
            run.mutate({ action: warning.action, allowNegative: true });
          }}
          onCancel={() => {
            setWarning(null);
            run.reset();
          }}
        >
          <Typography.Paragraph>
            {doc.branch.name} doesn't have enough of these items. You can go ahead if the count is
            wrong and will be corrected later.
          </Typography.Paragraph>
          <ShortageTable lines={warning.lines} />
        </Modal>
      )}
      {rejecting && (
        <RejectModal
          doc={doc}
          onClose={() => {
            setRejecting(false);
          }}
        />
      )}
    </>
  );
}

export function DocumentDetailPage() {
  const { documentId = '' } = useParams();
  const doc = useQuery({
    queryKey: inventoryKeys.document(documentId),
    queryFn: () => inventoryApi.document(documentId),
  });
  if (doc.isPending) {
    return <Skeleton active />;
  }
  if (doc.isError) {
    return <ApiErrorState error={doc.error} onRetry={() => void doc.refetch()} />;
  }
  return <DocumentView doc={doc.data} />;
}
