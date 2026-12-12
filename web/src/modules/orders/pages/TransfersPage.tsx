import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Empty, Form, Input, Modal, Segmented, Select, Space } from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import { ordersKeys } from '../api/ordersApi';
import {
  transfersApi,
  transfersKeys,
  type OrderTransfer,
  type TransferStatus,
} from '../api/transfersApi';
import { TRANSFER_STATUS_META, TRANSFER_STATUS_OPTIONS } from '../model/labels';

const TRANSFER_LIST: ListSpec = {
  filters: ['direction', 'status', 'branch_id'],
  defaultSort: '-requested_at',
};

export function TransfersPage() {
  const { message } = App.useApp();
  const to = useWorkspacePath();
  const qc = useQueryClient();
  const list = useListState(TRANSFER_LIST);
  const canTransfer = usePermission('orders.order.transfer');
  const myBranches = useMyBranches();
  const myBranchIds = new Set((myBranches.data ?? []).map((b) => b.id));

  const [rejectTarget, setRejectTarget] = useState<OrderTransfer | null>(null);
  const [rejectForm] = Form.useForm<{ reason: string }>();

  const transfers = useQuery({
    queryKey: transfersKeys.list(list.apiParams),
    queryFn: () => transfersApi.transfers(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const acceptMutation = useMutation({
    mutationFn: (tr: OrderTransfer) => transfersApi.acceptTransfer(tr.id, tr.version),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: transfersKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Transfer accepted and reservations moved (R5).');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const cancelMutation = useMutation({
    mutationFn: (tr: OrderTransfer) => transfersApi.cancelTransfer(tr.id, tr.version),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: transfersKeys.all });
      void message.success('Transfer request cancelled.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const rejectMutation = useMutation({
    mutationFn: async () => {
      if (rejectTarget === null) throw new Error('No transfer selected');
      const { reason } = await rejectForm.validateFields();
      return transfersApi.rejectTransfer(rejectTarget.id, rejectTarget.version, reason.trim());
    },
    onSuccess: async () => {
      setRejectTarget(null);
      rejectForm.resetFields();
      await qc.invalidateQueries({ queryKey: transfersKeys.all });
      void message.success('Transfer rejected.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const columns: NxColumn<OrderTransfer>[] = [
    {
      key: 'order',
      title: 'Order',
      hideable: false,
      render: (tr) => (
        <Link to={to(`orders/${tr.order_id}`)} className="nx-mono">
          {tr.order_number ?? tr.order_id}
        </Link>
      ),
    },
    {
      key: 'route',
      title: 'Route',
      render: (tr) => `${tr.from_branch.name} → ${tr.to_branch.name}`,
    },
    {
      key: 'reason',
      title: 'Reason',
      render: (tr) => tr.reason || '—',
    },
    {
      key: 'requested_at',
      title: 'Requested',
      sortKey: 'requested_at',
      render: (tr) => `${formatDateTime(tr.requested_at)} · ${tr.requested_by.name}`,
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (tr) => {
        const m = TRANSFER_STATUS_META[tr.status];
        return <NxStatusBadge label={m.label} tone={m.tone} />;
      },
    },
    {
      key: 'actions',
      title: '',
      render: (tr) => {
        if (!canTransfer || tr.status !== 'requested') {
          return tr.decision_note || null;
        }
        const canAcceptOrReject = myBranchIds.has(tr.to_branch.id);
        const canCancel = myBranchIds.has(tr.from_branch.id);
        return (
          <Space size={4}>
            {canAcceptOrReject && (
              <>
                <Button
                  size="small"
                  type="primary"
                  loading={acceptMutation.isPending}
                  onClick={() => {
                    acceptMutation.mutate(tr);
                  }}
                >
                  Accept
                </Button>
                <Button
                  size="small"
                  danger
                  onClick={() => {
                    setRejectTarget(tr);
                  }}
                >
                  Reject
                </Button>
              </>
            )}
            {canCancel && (
              <Button
                size="small"
                loading={cancelMutation.isPending}
                onClick={() => {
                  cancelMutation.mutate(tr);
                }}
              >
                Cancel
              </Button>
            )}
          </Space>
        );
      },
    },
  ];

  const dirVal = list.state.filters.direction ?? '';
  const statusVal = list.state.filters.status as TransferStatus | undefined;
  const branchOptions = (myBranches.data ?? []).map((b) => ({ value: b.id, label: b.name }));

  const filters = (
    <>
      <Segmented
        value={dirVal}
        options={[
          { label: 'All', value: '' },
          { label: 'Incoming', value: 'incoming' },
          { label: 'Outgoing', value: 'outgoing' },
        ]}
        onChange={(v) => {
          list.update({ filters: { direction: v } });
        }}
      />
      <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
      <Select
        aria-label="Status"
        allowClear
        placeholder="All statuses"
        style={{ minWidth: 150 }}
        value={statusVal}
        options={TRANSFER_STATUS_OPTIONS}
        onChange={(v: TransferStatus | undefined) => {
          list.update({ filters: { status: v ?? '' } });
        }}
      />
    </>
  );

  return (
    <>
      <NxPageHeader
        title="Order transfers"
        description="Incoming and outgoing branch transfer requests; accepting atomically moves order reservations (R3, R5)."
      />
      <Card>
        <NxDataTable
          tableKey="orders.transfers"
          columns={columns}
          rowKey={(tr) => tr.id}
          list={list}
          page={transfers.data}
          loading={transfers.isFetching}
          error={transfers.error}
          onRetry={() => {
            void transfers.refetch();
          }}
          searchPlaceholder="Search order number or reason"
          filters={filters}
          empty={<Empty description="No branch transfer requests yet." />}
        />
      </Card>

      <Modal
        title="Reject order transfer"
        open={rejectTarget !== null}
        onCancel={() => {
          setRejectTarget(null);
        }}
        onOk={() => {
          rejectMutation.mutate();
        }}
        confirmLoading={rejectMutation.isPending}
      >
        <Form form={rejectForm} layout="vertical">
          <Form.Item
            label="Reason for rejection"
            name="reason"
            rules={[{ required: true, message: 'Enter a rejection reason.' }]}
          >
            <Input.TextArea rows={3} maxLength={500} />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
