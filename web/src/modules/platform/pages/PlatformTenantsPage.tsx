import { Button, Table, Tag, Typography } from 'antd';
import { Link } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { PAGE_SIZES, type ListSpec } from '@/components/tables/listState';
import { FilterSelect, NxFilterBar } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import {
  TENANT_STATUS_COLORS,
  usePlatformTenants,
  type PlatformTenantSummary,
} from '../api/platformApi';

const TENANT_LIST_SPEC: ListSpec = { defaultSort: '-created_at', filters: ['status'] };

const TENANT_STATUS_OPTIONS = [
  { label: 'Onboarding', value: 'onboarding' },
  { label: 'Active', value: 'active' },
  { label: 'Suspended', value: 'suspended' },
  { label: 'Closed', value: 'closed' },
];

export function PlatformTenantsPage() {
  const list = useListState(TENANT_LIST_SPEC);
  const query = usePlatformTenants(list.apiParams);

  if (query.isError) {
    return (
      <ApiErrorState
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
      />
    );
  }

  return (
    <div>
      <SettingsPageHeader
        title="Tenants directory"
        description="Metadata and status overview across registered businesses. Business data stays isolated unless an approved support grant exists."
      />

      <NxFilterBar list={list} searchPlaceholder="Search name, slug, city, or owner email…">
        <FilterSelect
          name="status"
          list={list}
          label="Status"
          options={TENANT_STATUS_OPTIONS}
          multiple
          width={180}
        />
      </NxFilterBar>

      <Table<PlatformTenantSummary>
        rowKey={(row) => row.id}
        loading={query.isPending}
        dataSource={query.data?.items ?? []}
        pagination={{
          current: query.data?.meta.page ?? list.state.page,
          pageSize: query.data?.meta.page_size ?? list.state.pageSize,
          total: query.data?.meta.total ?? 0,
          showSizeChanger: true,
          pageSizeOptions: [...PAGE_SIZES],
          onChange: (page, pageSize) => {
            list.update({ page, pageSize });
          },
        }}
        columns={[
          {
            title: 'Business',
            key: 'name',
            render: (_, row) => (
              <div>
                <Link to={`/platform/tenants/${row.id}`}>
                  <Typography.Text strong>{row.name}</Typography.Text>
                </Link>
                <div>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {row.slug}
                  </Typography.Text>
                </div>
              </div>
            ),
          },
          {
            title: 'Owner',
            key: 'owner',
            render: (_, row) => (
              <div>
                <Typography.Text>{row.owner_name}</Typography.Text>
                <div>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    {row.owner_email}
                  </Typography.Text>
                </div>
              </div>
            ),
          },
          {
            title: 'Status',
            dataIndex: 'status',
            key: 'status',
            render: (status: PlatformTenantSummary['status']) => (
              <Tag color={TENANT_STATUS_COLORS[status]}>{status}</Tag>
            ),
          },
          {
            title: 'Branches',
            dataIndex: 'branch_count',
            key: 'branch_count',
            align: 'right',
          },
          {
            title: 'Members',
            dataIndex: 'active_member_count',
            key: 'active_member_count',
            align: 'right',
          },
          {
            title: 'Onboarding',
            key: 'onboarding',
            render: (_, row) => `${row.completed_steps}/${row.total_steps} steps`,
          },
          {
            title: 'Actions',
            key: 'actions',
            align: 'right',
            render: (_, row) => (
              <Link to={`/platform/tenants/${row.id}`}>
                <Button size="small">Manage</Button>
              </Link>
            ),
          },
        ]}
      />
    </div>
  );
}
