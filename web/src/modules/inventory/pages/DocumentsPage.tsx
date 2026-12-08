import { DownOutlined, PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Dropdown, Empty, Flex, Typography } from 'antd';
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
import { formatDate, formatDateTime } from '@/utils/dates';
import {
  DOC_STATUSES,
  DOC_TYPES,
  inventoryApi,
  inventoryKeys,
  type StockDocument,
} from '../api/inventoryApi';
import { DOC_STATUS_INFO, DOC_TYPE_INFO, docReference, PERM } from '../model/documents';

const DOC_LIST: ListSpec = { filters: ['type', 'status', 'branch_id'], defaultSort: '-created_at' };

const TYPE_OPTIONS = DOC_TYPES.map((t) => ({ value: t, label: DOC_TYPE_INFO[t].label }));
const STATUS_OPTIONS = DOC_STATUSES.map((s) => ({ value: s, label: DOC_STATUS_INFO[s].label }));

/** "New document" menu; each type opens the form. */
export function NewDocumentButton() {
  const navigate = useNavigate();
  const to = useWorkspacePath();
  return (
    <Can permission={PERM.manage}>
      <Dropdown
        trigger={['click']}
        menu={{
          items: DOC_TYPES.map((t) => ({
            key: t,
            label: (
              <Flex vertical style={{ maxWidth: 320 }}>
                <span>{DOC_TYPE_INFO[t].label}</span>
                <Typography.Text type="secondary" style={{ fontSize: 12, whiteSpace: 'normal' }}>
                  {DOC_TYPE_INFO[t].description}
                </Typography.Text>
              </Flex>
            ),
          })),
          onClick: ({ key }) => {
            void navigate(to(`inventory/documents/new?type=${key}`));
          },
        }}
      >
        <Button type="primary" icon={<PlusOutlined />}>
          New document <DownOutlined />
        </Button>
      </Dropdown>
    </Can>
  );
}

export function DocumentsPage() {
  const list = useListState(DOC_LIST);
  const to = useWorkspacePath();
  const branches = useMyBranches();
  const docs = useQuery({
    queryKey: inventoryKeys.documents(list.apiParams),
    queryFn: () => inventoryApi.documents(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<StockDocument>[] = [
    {
      key: 'number',
      title: 'Number',
      sortKey: 'number',
      hideable: false,
      render: (d) => (
        <Link to={to(`inventory/documents/${d.id}`)} className="nx-mono">
          {docReference(d)}
        </Link>
      ),
    },
    { key: 'type', title: 'Type', render: (d) => DOC_TYPE_INFO[d.type].label },
    {
      key: 'branch',
      title: 'Branch',
      render: (d) =>
        d.to_branch === null ? (
          d.branch.name
        ) : (
          <span>
            {d.type === 'request'
              ? `${d.branch.name} ← ${d.to_branch.name}`
              : `${d.branch.name} → ${d.to_branch.name}`}
          </span>
        ),
    },
    {
      key: 'document_date',
      title: 'Date',
      sortKey: 'document_date',
      render: (d) => formatDate(d.document_date),
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (d) => (
        <NxStatusBadge
          label={DOC_STATUS_INFO[d.status].label}
          tone={DOC_STATUS_INFO[d.status].tone}
        />
      ),
    },
    { key: 'lines', title: 'Items', align: 'right', render: (d) => String(d.line_count) },
    {
      key: 'reason',
      title: 'Reason',
      defaultHidden: true,
      render: (d) => (d.reason === '' ? '—' : d.reason),
    },
    { key: 'created_by', title: 'Created by', render: (d) => d.created_by.name },
    {
      key: 'created_at',
      title: 'Created',
      sortKey: 'created_at',
      defaultHidden: true,
      render: (d) => formatDateTime(d.created_at),
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Stock documents"
        description="Opening stock, adjustments, damage, production, transfers between branches and stock requests."
        actions={<NewDocumentButton />}
      />
      <Card>
        <NxDataTable<StockDocument>
          tableKey="inventory.documents"
          columns={columns}
          rowKey={(d) => d.id}
          list={list}
          page={docs.data}
          loading={docs.isFetching}
          error={docs.error}
          onRetry={() => {
            void docs.refetch();
          }}
          searchPlaceholder="Search by number"
          empty={<Empty description="No stock documents yet." />}
          filters={
            <>
              <FilterSelect list={list} name="type" label="Type" options={TYPE_OPTIONS} multiple />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                options={STATUS_OPTIONS}
                multiple
              />
              <FilterSelect
                list={list}
                name="branch_id"
                label="Branch"
                options={(branches.data ?? []).map((b) => ({ value: b.id, label: b.name }))}
                loading={branches.isPending}
              />
            </>
          }
        />
      </Card>
    </>
  );
}
