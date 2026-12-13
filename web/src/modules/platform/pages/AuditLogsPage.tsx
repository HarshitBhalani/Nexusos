import { EyeOutlined } from '@ant-design/icons';
import { Button, DatePicker, Input, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import type { ListSpec } from '@/components/tables/listState';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { useListState } from '@/components/tables/useListState';
import { SettingsPageHeader } from '@/modules/settings/components/SettingsPageHeader';
import { ACTOR_TYPE_COLOR, useTenantAuditLogs, type AuditLogEntry } from '../api/platformApi';
import { AuditDiffDrawer } from '../components/AuditDiffDrawer';

const AUDIT_LIST_SPEC: ListSpec = {
  defaultSort: '-occurred_at',
  filters: ['actor_type', 'entity_type', 'actor', 'from', 'to'],
};

const ACTOR_TYPE_OPTIONS = [
  { label: 'User', value: 'user' },
  { label: 'Platform admin', value: 'platform_admin' },
  { label: 'Platform support', value: 'platform_support' },
  { label: 'System', value: 'system' },
];

export function AuditLogsPage() {
  const list = useListState(AUDIT_LIST_SPEC);
  const query = useTenantAuditLogs(list.apiParams);
  const [selected, setSelected] = useState<AuditLogEntry | null>(null);

  const columns: readonly NxColumn<AuditLogEntry>[] = [
    {
      key: 'occurred_at',
      title: 'When',
      sortKey: 'occurred_at',
      hideable: false,
      width: 180,
      render: (row) => new Date(row.occurred_at).toLocaleString(),
    },
    {
      key: 'actor_type',
      title: 'Origin',
      width: 130,
      render: (row) => <Tag color={ACTOR_TYPE_COLOR[row.actor_type]}>{row.actor_type}</Tag>,
    },
    {
      key: 'actor',
      title: 'Actor',
      width: 210,
      render: (row) => (
        <div>
          <Typography.Text>{row.actor_name ?? 'System'}</Typography.Text>
          {row.actor_email && (
            <div>
              <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                {row.actor_email}
              </Typography.Text>
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'action',
      title: 'Action',
      sortKey: 'action',
      hideable: false,
      width: 200,
      render: (row) => <Typography.Text code>{row.action}</Typography.Text>,
    },
    {
      key: 'entity_type',
      title: 'Entity',
      sortKey: 'entity_type',
      width: 150,
      render: (row) => row.entity_type,
    },
    {
      key: 'reason',
      title: 'Reason',
      render: (row) => row.reason ?? '—',
    },
    {
      key: 'inspect',
      title: 'Diff',
      width: 90,
      align: 'right',
      hideable: false,
      render: (row) => (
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
  ];

  const fromValue = list.state.filters['from'];
  const toValue = list.state.filters['to'];

  return (
    <div>
      <SettingsPageHeader
        title="Audit logs"
        description="Immutable record of changes across your business, including any approved platform support actions."
      />

      <NxDataTable
        tableKey="audit.logs"
        columns={columns}
        rowKey={(row) => row.id}
        list={list}
        page={query.data}
        loading={query.isPending}
        error={query.error}
        onRetry={() => {
          void query.refetch();
        }}
        searchPlaceholder="Search actions, entities, actors, reasons…"
        filters={
          <>
            <FilterSelect
              name="actor_type"
              list={list}
              label="Origin"
              options={ACTOR_TYPE_OPTIONS}
              multiple
              width={180}
            />
            <Input
              allowClear
              placeholder="Entity type (e.g. order)"
              aria-label="Entity type"
              value={list.state.filters['entity_type'] ?? ''}
              style={{ width: 170 }}
              onChange={(e) => {
                list.update({ filters: { entity_type: e.target.value.trim() } });
              }}
            />
            <Input
              allowClear
              placeholder="Actor email or ID"
              aria-label="Actor filter"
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
          </>
        }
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
