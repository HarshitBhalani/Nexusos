import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Alert, App, Button, Card, DatePicker, Empty, Form, Input, Modal, Select } from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDate } from '@/utils/dates';
import {
  deliveryApi,
  deliveryKeys,
  type DeliveryRun,
  type DeliveryRunStatus,
} from '../api/deliveryApi';
import { dispatchesApi, dispatchesKeys } from '../api/dispatchesApi';
import { DELIVERY_RUN_STATUS_META, DELIVERY_RUN_STATUS_OPTIONS } from '../model/labels';

const RUN_LIST: ListSpec = {
  filters: ['branch_id', 'status', 'from', 'to'],
  defaultSort: '-run_date',
};

export function DeliveryRunsPage() {
  const { message } = App.useApp();
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const list = useListState(RUN_LIST);
  const branches = useMyBranches();

  const [createOpen, setCreateOpen] = useState(false);
  const [selectedBranchId, setSelectedBranchId] = useState<string>('');
  const [idemKey, setIdemKey] = useState(() => crypto.randomUUID());
  const [modalError, setModalError] = useState<string | null>(null);
  const [form] = Form.useForm<{
    branch_id: string;
    driver_id: string;
    run_date?: Dayjs | null;
    dispatch_ids?: string[];
    notes?: string;
  }>();

  const runs = useQuery({
    queryKey: deliveryKeys.runs(list.apiParams),
    queryFn: () => deliveryApi.deliveryRuns(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const modalBranchId = selectedBranchId !== '' ? selectedBranchId : (branches.data?.[0]?.id ?? '');

  const branchDrivers = useQuery({
    queryKey: deliveryKeys.drivers({
      branch_id: modalBranchId,
      active: 'true',
      page_size: '100',
    }),
    queryFn: () =>
      deliveryApi.drivers({ branch_id: modalBranchId, active: 'true', page_size: '100' }),
    enabled: createOpen && modalBranchId !== '',
  });

  const pendingDispatches = useQuery({
    queryKey: dispatchesKeys.list({
      branch_id: modalBranchId,
      supply_status: 'in_transit,delivery_failed',
      page_size: '100',
    }),
    queryFn: () =>
      dispatchesApi.dispatches({
        branch_id: modalBranchId,
        supply_status: 'in_transit,delivery_failed',
        page_size: '100',
      }),
    enabled: createOpen && modalBranchId !== '',
  });

  const createMutation = useMutation({
    mutationFn: async () => {
      setModalError(null);
      const vals = await form.validateFields();
      return deliveryApi.createDeliveryRun(
        {
          branch_id: vals.branch_id,
          driver_id: vals.driver_id,
          run_date: vals.run_date ? vals.run_date.format('YYYY-MM-DD') : undefined,
          notes: vals.notes?.trim() ?? '',
          stops: (vals.dispatch_ids ?? []).map((dispatch_id, idx) => ({
            dispatch_id,
            sequence: idx + 1,
          })),
        },
        idemKey,
      );
    },
    onSuccess: async (run) => {
      setCreateOpen(false);
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      void message.success(`Delivery run ${run.number} created.`);
      void navigate(to(`delivery-runs/${run.id}`));
    },
    onError: (err) => {
      setIdemKey(crypto.randomUUID());
      setModalError(toApiError(err).message);
    },
  });

  const columns: NxColumn<DeliveryRun>[] = [
    {
      key: 'number',
      title: 'Run',
      sortKey: 'number',
      hideable: false,
      render: (r) => (
        <Link to={to(`delivery-runs/${r.id}`)} className="nx-mono">
          {r.number}
        </Link>
      ),
    },
    {
      key: 'run_date',
      title: 'Date',
      sortKey: 'run_date',
      render: (r) => formatDate(r.run_date),
    },
    {
      key: 'driver',
      title: 'Driver',
      render: (r) =>
        `${r.driver.name}${r.driver.vehicle_number ? ` · ${r.driver.vehicle_number}` : ''}`,
    },
    { key: 'branch', title: 'Branch', render: (r) => r.branch.name },
    {
      key: 'progress',
      title: 'Stops (del / fail / total)',
      render: (r) => `${r.delivered_count} / ${r.failed_count} / ${r.stop_count}`,
    },
    {
      key: 'status',
      title: 'Status',
      render: (r) => {
        const m = DELIVERY_RUN_STATUS_META[r.status];
        return <NxStatusBadge label={m.label} tone={m.tone} />;
      },
    },
  ];

  const branchOptions = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const fromVal = list.state.filters.from;
  const toVal = list.state.filters.to;
  const statusVal = list.state.filters.status as DeliveryRunStatus | undefined;

  return (
    <>
      <NxPageHeader
        title="Delivery runs"
        description="Assign drivers, schedule dispatch stops, print daily manifests and reconcile COD & returns."
        actions={
          <Can permission="orders.delivery.manage">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                const bid = branches.data?.[0]?.id ?? '';
                setSelectedBranchId(bid);
                setModalError(null);
                setIdemKey(crypto.randomUUID());
                form.setFieldsValue({
                  branch_id: bid,
                  run_date: dayjs(),
                  dispatch_ids: [],
                  notes: '',
                });
                setCreateOpen(true);
              }}
            >
              New delivery run
            </Button>
          </Can>
        }
      />

      <Card>
        <NxDataTable
          tableKey="orders.deliveryRuns"
          columns={columns}
          rowKey={(r) => r.id}
          list={list}
          page={runs.data}
          loading={runs.isFetching}
          error={runs.error}
          onRetry={() => {
            void runs.refetch();
          }}
          searchPlaceholder="Search run number, driver or vehicle"
          filters={
            <>
              <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
              <Select
                aria-label="Status"
                allowClear
                placeholder="All statuses"
                style={{ minWidth: 150 }}
                value={statusVal}
                options={DELIVERY_RUN_STATUS_OPTIONS}
                onChange={(v: DeliveryRunStatus | undefined) => {
                  list.update({ filters: { status: v ?? '' } });
                }}
              />
              <DatePicker.RangePicker
                aria-label="Run dates"
                value={[
                  fromVal !== undefined ? dayjs(fromVal) : null,
                  toVal !== undefined ? dayjs(toVal) : null,
                ]}
                onChange={(dates) => {
                  list.update({
                    filters: {
                      from: dates?.[0] ? dates[0].format('YYYY-MM-DD') : '',
                      to: dates?.[1] ? dates[1].format('YYYY-MM-DD') : '',
                    },
                  });
                }}
              />
            </>
          }
          empty={<Empty description="No delivery runs yet." />}
        />
      </Card>

      <Modal
        title="New delivery run"
        open={createOpen}
        onCancel={() => {
          setCreateOpen(false);
        }}
        onOk={() => {
          createMutation.mutate();
        }}
        confirmLoading={createMutation.isPending}
      >
        {modalError !== null && (
          <Alert type="error" showIcon title={modalError} style={{ marginBottom: 12 }} />
        )}
        <Form form={form} layout="vertical">
          <Form.Item
            label="Branch"
            name="branch_id"
            rules={[{ required: true, message: 'Choose a branch.' }]}
          >
            <Select
              aria-label="Branch"
              options={branchOptions}
              onChange={(v: string) => {
                setSelectedBranchId(v);
                form.setFieldsValue({ driver_id: undefined, dispatch_ids: [] });
              }}
            />
          </Form.Item>
          <Form.Item
            label="Driver"
            name="driver_id"
            rules={[{ required: true, message: 'Choose an active driver.' }]}
          >
            <Select
              aria-label="Driver"
              loading={branchDrivers.isFetching}
              options={(branchDrivers.data?.items ?? []).map((dr) => ({
                value: dr.id,
                label: `${dr.name} (${dr.phone})`,
              }))}
            />
          </Form.Item>
          <Form.Item label="Run date" name="run_date">
            <DatePicker style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item label="Dispatches (stops)" name="dispatch_ids">
            <Select
              mode="multiple"
              allowClear
              loading={pendingDispatches.isFetching}
              placeholder="Select in-transit or failed dispatches"
              options={(pendingDispatches.data?.items ?? []).map((d) => ({
                value: d.id,
                label: `${d.number} · ${d.customer.name}`,
              }))}
            />
          </Form.Item>
          <Form.Item label="Notes" name="notes">
            <Input />
          </Form.Item>
        </Form>
      </Modal>
    </>
  );
}
