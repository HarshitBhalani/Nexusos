import { PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Empty, Typography } from 'antd';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { FilterSelect, NxFilterBar } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDate } from '@/utils/dates';
import { FINANCE_PERM, financeApi, financeKeys, type FinancialYear } from '../api/financeApi';
import { CreateFYModal } from '../components/FinancialYearModals';

const FY_LIST: ListSpec = {
  filters: ['status'],
  defaultSort: '-start_date',
};

const FY_STATUS_TONE = {
  open: { label: 'Open', tone: 'info' },
  closing: { label: 'Closing', tone: 'warning' },
  closed: { label: 'Closed', tone: 'success' },
} as const;

export function FinancialYearsPage() {
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const list = useListState(FY_LIST);
  const canCreate = usePermission(FINANCE_PERM.lock);
  const [createOpen, setCreateOpen] = useState(false);

  const years = useQuery({
    queryKey: financeKeys.financialYears(list.apiParams),
    queryFn: () => financeApi.financialYears(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<FinancialYear>[] = [
    {
      key: 'name',
      title: 'Financial year',
      hideable: false,
      sortKey: 'name',
      render: (fy) => (
        <Link to={to(`finance/financial-years/${fy.id}`)}>
          <Typography.Text strong>{fy.name}</Typography.Text>
        </Link>
      ),
    },
    {
      key: 'dates',
      title: 'Dates',
      sortKey: 'start_date',
      render: (fy) => `${formatDate(fy.start_date)} – ${formatDate(fy.end_date)}`,
    },
    {
      key: 'periods',
      title: 'Periods locked',
      render: (fy) => {
        const total = fy.open_periods + fy.locked_periods;
        return total === 0 ? 'None generated' : `${String(fy.locked_periods)} / ${String(total)}`;
      },
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (fy) => {
        const meta = FY_STATUS_TONE[fy.status];
        return <NxStatusBadge label={meta.label} tone={meta.tone} />;
      },
    },
    {
      key: 'closed_at',
      title: 'Closed',
      render: (fy) => (fy.closed_at === null ? '—' : formatDate(fy.closed_at)),
    },
  ];

  const createButton = canCreate ? (
    <Button
      type="primary"
      icon={<PlusOutlined />}
      onClick={() => {
        setCreateOpen(true);
      }}
    >
      New financial year
    </Button>
  ) : undefined;

  return (
    <>
      <NxPageHeader
        title="Financial years"
        description="Manage fiscal years, lock monthly accounting periods and run year-end closing."
        actions={createButton}
      />
      <Card>
        <NxDataTable<FinancialYear>
          tableKey="finance.financial_years"
          columns={columns}
          rowKey={(fy) => fy.id}
          list={list}
          page={years.data}
          loading={years.isPending}
          error={years.error}
          onRetry={() => void years.refetch()}
          searchPlaceholder="Search financial years"
          filters={
            <NxFilterBar list={list}>
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                options={[
                  { value: 'open', label: 'Open' },
                  { value: 'closing', label: 'Closing' },
                  { value: 'closed', label: 'Closed' },
                ]}
              />
            </NxFilterBar>
          }
          empty={<Empty description="No financial years yet.">{createButton}</Empty>}
        />
      </Card>

      {createOpen && (
        <CreateFYModal
          onCreated={(created) => {
            setCreateOpen(false);
            void navigate(to(`finance/financial-years/${created.id}`));
          }}
          onClose={() => {
            setCreateOpen(false);
          }}
        />
      )}
    </>
  );
}
