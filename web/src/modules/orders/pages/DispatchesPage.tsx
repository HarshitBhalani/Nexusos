import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, DatePicker, Empty, Select } from 'antd';
import dayjs from 'dayjs';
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
import { formatDateTime } from '@/utils/dates';
import {
  dispatchesApi,
  dispatchesKeys,
  type Dispatch,
  type DispatchSupplyStatus,
} from '../api/dispatchesApi';
import { DISPATCH_SUPPLY_META, DISPATCH_SUPPLY_OPTIONS } from '../model/labels';

const DISPATCH_LIST: ListSpec = {
  filters: ['branch_id', 'supply_status', 'from', 'to'],
  defaultSort: '-dispatched_at',
};

export function DispatchesPage() {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const list = useListState(DISPATCH_LIST);
  const branches = useMyBranches();

  const dispatches = useQuery({
    queryKey: dispatchesKeys.list(list.apiParams),
    queryFn: () => dispatchesApi.dispatches(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<Dispatch>[] = [
    {
      key: 'number',
      title: 'Dispatch',
      sortKey: 'number',
      hideable: false,
      render: (d) => (
        <Link to={to(`dispatches/${d.id}`)} className="nx-mono">
          {d.number}
        </Link>
      ),
    },
    {
      key: 'dispatched_at',
      title: 'Dispatched at',
      sortKey: 'dispatched_at',
      render: (d) => formatDateTime(d.dispatched_at),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (d) => d.customer.name,
    },
    {
      key: 'branch',
      title: 'Branch',
      render: (d) => d.branch.name,
    },
    {
      key: 'invoice',
      title: 'Invoice',
      render: (d) =>
        d.invoice_id !== null ? (
          <Link to={to(`billing/invoices/${d.invoice_id}`)} className="nx-mono">
            {d.invoice_number ?? d.invoice_id}
          </Link>
        ) : (
          'Already invoiced'
        ),
    },
    {
      key: 'supply_status',
      title: 'Supply status',
      sortKey: 'supply_status',
      render: (d) => {
        const m = DISPATCH_SUPPLY_META[d.supply_status];
        return <NxStatusBadge label={m.label} tone={m.tone} />;
      },
    },
  ];

  const branchOptions = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const fromVal = list.state.filters.from;
  const toVal = list.state.filters.to;
  const supplyVal = list.state.filters.supply_status as DispatchSupplyStatus | undefined;

  const filters = (
    <>
      <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
      <Select
        aria-label="Supply status"
        allowClear
        placeholder="All supply statuses"
        style={{ minWidth: 170 }}
        value={supplyVal}
        options={DISPATCH_SUPPLY_OPTIONS}
        onChange={(v: DispatchSupplyStatus | undefined) => {
          list.update({ filters: { supply_status: v ?? '' } });
        }}
      />
      <DatePicker.RangePicker
        aria-label="Dispatch dates"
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
  );

  return (
    <>
      <NxPageHeader
        title="Dispatches"
        description="Goods leaving the warehouse (full, partial, or consolidated same-customer orders) and legal-point invoices."
        actions={
          <Can permission="orders.dispatch.manage">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                void navigate(to('dispatches/new'));
              }}
            >
              New dispatch
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable
          tableKey="orders.dispatches"
          columns={columns}
          rowKey={(d) => d.id}
          list={list}
          page={dispatches.data}
          loading={dispatches.isFetching}
          error={dispatches.error}
          onRetry={() => {
            void dispatches.refetch();
          }}
          searchPlaceholder="Search dispatch or customer"
          filters={filters}
          empty={
            <Empty description="No dispatches yet.">
              <Can permission="orders.dispatch.manage">
                <Button
                  type="primary"
                  onClick={() => {
                    void navigate(to('dispatches/new'));
                  }}
                >
                  Create first dispatch
                </Button>
              </Can>
            </Empty>
          }
        />
      </Card>
    </>
  );
}
