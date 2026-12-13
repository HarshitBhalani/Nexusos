import { Card, Col, Flex, Row, Statistic, Switch, Table, Tag, Typography } from 'antd';
import { Link } from 'react-router';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { PAGE_SIZES, type ListSpec } from '@/components/tables/listState';
import { FilterSelect, NxFilterBar } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import {
  TENANT_STATUS_COLORS,
  usePlatformOnboarding,
  type PlatformTenantSummary,
} from '../api/platformApi';

const ONBOARDING_LIST_SPEC: ListSpec = {
  defaultSort: '-created_at',
  filters: ['status', 'stalled_only'],
};

const STATUS_OPTIONS = [
  { label: 'Onboarding', value: 'onboarding' },
  { label: 'Active', value: 'active' },
  { label: 'Suspended', value: 'suspended' },
];

export function PlatformOnboardingPage() {
  const list = useListState(ONBOARDING_LIST_SPEC);
  const query = usePlatformOnboarding(list.apiParams);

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

  const summary = query.data?.data.summary;
  const items = query.data?.data.items ?? [];
  const stalledOnly = list.state.filters['stalled_only'] === 'true';

  return (
    <Flex vertical gap={16}>
      <SettingsPageHeader
        title="Onboarding monitor"
        description="Track businesses completing setup and spot onboarding queues stalled over 24 hours."
      />

      <Row gutter={[16, 16]}>
        <Col xs={12} md={6}>
          <Card>
            <Statistic title="Total tenants" value={summary?.total_tenants ?? 0} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card>
            <Statistic title="In onboarding" value={summary?.in_onboarding ?? 0} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card>
            <Statistic title="Launched" value={summary?.completed ?? 0} />
          </Card>
        </Col>
        <Col xs={12} md={6}>
          <Card>
            <Statistic
              title="Stalled > 24h"
              value={summary?.stalled_over_24h ?? 0}
              styles={{
                content: { color: (summary?.stalled_over_24h ?? 0) > 0 ? '#cf1322' : undefined },
              }}
            />
          </Card>
        </Col>
      </Row>

      <NxFilterBar list={list} searchPlaceholder="Search onboarding tenants or owners…">
        <FilterSelect
          name="status"
          list={list}
          label="Status (default: onboarding)"
          options={STATUS_OPTIONS}
          multiple
          width={210}
        />
        <Flex align="center" gap={8}>
          <Switch
            checked={stalledOnly}
            aria-label="Stalled over 24 hours only"
            onChange={(checked) => {
              list.update({ filters: { stalled_only: checked ? 'true' : '' } });
            }}
          />
          <Typography.Text>Stalled &gt; 24h only</Typography.Text>
        </Flex>
      </NxFilterBar>

      <Table<PlatformTenantSummary>
        rowKey={(row) => row.id}
        loading={query.isPending}
        dataSource={items}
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
              <Link to={`/platform/tenants/${row.id}`}>
                <Typography.Text strong>{row.name}</Typography.Text>
              </Link>
            ),
          },
          {
            title: 'Owner',
            key: 'owner',
            render: (_, row) => `${row.owner_name} (${row.owner_email})`,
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
            title: 'Steps',
            key: 'steps',
            render: (_, row) =>
              `${row.completed_steps}/${row.total_steps} done · ${row.skipped_steps} skipped`,
          },
          {
            title: 'Signed up',
            dataIndex: 'created_at',
            key: 'created_at',
            render: (val: string) => new Date(val).toLocaleString(),
          },
        ]}
      />
    </Flex>
  );
}
