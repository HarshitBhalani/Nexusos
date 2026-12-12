import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Checkbox, DatePicker, Empty, Select, Space, Tag } from 'antd';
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
import { formatDate } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import {
  quotationsApi,
  quotationsKeys,
  type Quotation,
  type QuotationStatus,
} from '../api/quotationsApi';
import {
  QUOTATION_STATUS_META,
  QUOTATION_STATUS_OPTIONS,
  quotationCustomerName,
  quotationLabel,
} from '../model/labels';

const QUOTATION_LIST: ListSpec = {
  filters: ['branch_id', 'status', 'from', 'to', 'created_by'],
  defaultSort: '-created_at',
};

export function QuotationsPage() {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const list = useListState(QUOTATION_LIST);
  const branches = useMyBranches();

  const quotations = useQuery({
    queryKey: quotationsKeys.list(list.apiParams),
    queryFn: () => quotationsApi.quotations(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<Quotation>[] = [
    {
      key: 'number',
      title: 'Quotation',
      sortKey: 'number',
      hideable: false,
      render: (q) => (
        <Link to={to(`quotations/${q.id}`)} className="nx-mono">
          {quotationLabel(q)}
        </Link>
      ),
    },
    {
      key: 'quotation_date',
      title: 'Date',
      sortKey: 'quotation_date',
      render: (q) => formatDate(q.quotation_date),
    },
    {
      key: 'valid_until',
      title: 'Valid until',
      sortKey: 'valid_until',
      render: (q) => formatDate(q.valid_until),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (q) => quotationCustomerName(q),
    },
    {
      key: 'branch',
      title: 'Branch',
      render: (q) => q.branch.name,
    },
    {
      key: 'grand_total',
      title: 'Total',
      sortKey: 'grand_total',
      align: 'right',
      render: (q) => formatMoney(q.grand_total),
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (q) => {
        const m = QUOTATION_STATUS_META[q.status];
        return (
          <Space size={4}>
            <NxStatusBadge label={m.label} tone={m.tone} />
            {q.expired && q.status !== 'expired' && <Tag color="gold">Expired</Tag>}
          </Space>
        );
      },
    },
  ];

  const branchOptions = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const fromVal = list.state.filters.from;
  const toVal = list.state.filters.to;
  const statusVal = list.state.filters.status as QuotationStatus | undefined;

  const filters = (
    <>
      <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
      <Select
        aria-label="Status"
        allowClear
        placeholder="All statuses"
        style={{ minWidth: 160 }}
        value={statusVal}
        options={QUOTATION_STATUS_OPTIONS}
        onChange={(v: QuotationStatus | undefined) => {
          list.update({ filters: { status: v ?? '' } });
        }}
      />
      <DatePicker.RangePicker
        aria-label="Quotation dates"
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
      <Checkbox
        checked={list.state.filters.created_by === 'me'}
        onChange={(e) => {
          list.update({ filters: { created_by: e.target.checked ? 'me' : '' } });
        }}
      >
        My quotations
      </Checkbox>
    </>
  );

  return (
    <>
      <NxPageHeader
        title="Quotations"
        description="Draft, send, approve and convert price-locked bulk quotes into orders (R4)."
        actions={
          <Can permission="orders.quotation.manage">
            <Button
              type="primary"
              icon={<PlusOutlined />}
              onClick={() => {
                void navigate(to('quotations/new'));
              }}
            >
              New quotation
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable
          tableKey="quotations.list"
          columns={columns}
          rowKey={(q) => q.id}
          list={list}
          page={quotations.data}
          loading={quotations.isFetching}
          error={quotations.error}
          onRetry={() => {
            void quotations.refetch();
          }}
          searchPlaceholder="Search quotation number or customer"
          filters={filters}
          empty={
            <Empty description="No quotations yet.">
              <Can permission="orders.quotation.manage">
                <Button
                  type="primary"
                  onClick={() => {
                    void navigate(to('quotations/new'));
                  }}
                >
                  Create first quotation
                </Button>
              </Can>
            </Empty>
          }
        />
      </Card>
    </>
  );
}
