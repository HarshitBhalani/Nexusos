import { EyeOutlined } from '@ant-design/icons';
import { Button, DatePicker, Input, Table, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { PAGE_SIZES, type ListSpec } from '@/components/tables/listState';
import { NxFilterBar } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { ACTOR_TYPE_COLOR, usePlatformAuditLogs, type AuditLogEntry } from '../api/platformApi';
import { AuditDiffDrawer } from '../components/AuditDiffDrawer';

const PLATFORM_AUDIT_SPEC: ListSpec = {
  defaultSort: '-occurred_at',
  filters: ['entity_type', 'actor', 'from', 'to'],
};

export function PlatformAuditLogsPage() {
  const list = useListState(PLATFORM_AUDIT_SPEC);
  const query = usePlatformAuditLogs(list.apiParams);
  const [selected, setSelected] = useState<AuditLogEntry | null>(null);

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

  const fromValue = list.state.filters['from'];
  const toValue = list.state.filters['to'];

  return (
    <div>
      <SettingsPageHeader
        title="Platform audit logs"
        description="Audit trail of platform admin and support actions (suspensions, resumes, support grants). Tenant internal logs remain isolated."
      />

      <NxFilterBar list={list} searchPlaceholder="Search platform actions or reasons…">
        <Input
          allowClear
          placeholder="Entity type"
          aria-label="Entity type"
          value={list.state.filters['entity_type'] ?? ''}
          style={{ width: 160 }}
          onChange={(e) => {
            list.update({ filters: { entity_type: e.target.value.trim() } });
          }}
        />
        <Input
          allowClear
          placeholder="Actor email or ID"
          aria-label="Actor"
          value={list.state.filters['actor'] ?? ''}
          style={{ width: 170 }}
          onChange={(e) => {
            list.update({ filters: { actor: e.target.value.trim() } });
          }}
        />
        <DatePicker.RangePicker
          aria-label="Date range"
          value={fromValue && toValue ? [dayjs(fromValue), dayjs(toValue)] : null}
          onChange={(dates) => {
            list.update({
              filters: {
                from: dates?.[0] ? dates[0].format('YYYY-MM-DD') : '',
                to: dates?.[1] ? dates[1].format('YYYY-MM-DD') : '',
              },
            });
          }}
        />
      </NxFilterBar>

      <Table<AuditLogEntry>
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
            title: 'When',
            dataIndex: 'occurred_at',
            key: 'occurred_at',
            render: (val: string) => new Date(val).toLocaleString(),
          },
          {
            title: 'Origin',
            dataIndex: 'actor_type',
            key: 'actor_type',
            render: (val: AuditLogEntry['actor_type']) => (
              <Tag color={ACTOR_TYPE_COLOR[val]}>{val}</Tag>
            ),
          },
          {
            title: 'Actor',
            key: 'actor',
            render: (_, row) => row.actor_email ?? row.actor_name ?? row.actor_id ?? 'System',
          },
          {
            title: 'Action',
            dataIndex: 'action',
            key: 'action',
            render: (val: string) => <Typography.Text code>{val}</Typography.Text>,
          },
          {
            title: 'Entity',
            dataIndex: 'entity_type',
            key: 'entity_type',
          },
          {
            title: 'Reason',
            dataIndex: 'reason',
            key: 'reason',
            render: (val?: string | null) => val ?? '—',
          },
          {
            title: 'Diff',
            key: 'diff',
            align: 'right',
            render: (_, row) => (
              <Button
                size="small"
                icon={<EyeOutlined />}
                onClick={() => {
                  setSelected(row);
                }}
              >
                Inspect
              </Button>
            ),
          },
        ]}
      />

      <AuditDiffDrawer
        entry={selected}
        onClose={() => {
          setSelected(null);
        }}
      />
    </div>
  );
}
