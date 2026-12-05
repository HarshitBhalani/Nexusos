import { UploadOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Empty } from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDateTime } from '@/utils/dates';
import { DATA_KINDS, dataioApi, dataKeys, importRunning, type ImportJob } from '../api/dataioApi';
import { ImportStatusBadge } from '../components/JobStatus';
import { useImportableKinds } from '../api/useImportableKinds';
import { NewImportModal } from '../components/NewImportModal';

const IMPORT_LIST: ListSpec = { filters: ['kind'], defaultSort: '-created_at' };
const KIND_OPTIONS = Object.entries(DATA_KINDS).map(([value, info]) => ({
  value,
  label: info.label,
}));

function useColumns(): NxColumn<ImportJob>[] {
  const to = useWorkspacePath();
  return [
    {
      key: 'file',
      title: 'File',
      hideable: false,
      render: (j) => <Link to={to(`data/imports/${j.id}`)}>{j.filename}</Link>,
    },
    { key: 'kind', title: 'Records', render: (j) => DATA_KINDS[j.kind].label },
    { key: 'status', title: 'Status', render: (j) => <ImportStatusBadge status={j.status} /> },
    { key: 'rows', title: 'Rows', align: 'right', render: (j) => j.total_rows },
    { key: 'errors', title: 'With errors', align: 'right', render: (j) => j.error_rows },
    { key: 'committed', title: 'Imported', align: 'right', render: (j) => j.committed_rows },
    {
      key: 'created_at',
      title: 'Started',
      sortKey: 'created_at',
      render: (j) => formatDateTime(j.created_at),
    },
  ];
}

export function ImportsPage() {
  const list = useListState(IMPORT_LIST);
  const columns = useColumns();
  const kinds = useImportableKinds();
  const [open, setOpen] = useState(false);
  const imports = useQuery({
    queryKey: dataKeys.imports(list.apiParams),
    queryFn: () => dataioApi.imports(list.apiParams),
    placeholderData: keepPreviousData,
    // Keep statuses moving while any job on the page is running.
    refetchInterval: (query) =>
      query.state.data?.items.some((j) => importRunning(j.status)) === true ? 2000 : false,
  });
  const start =
    kinds.length === 0 ? undefined : (
      <Button
        type="primary"
        icon={<UploadOutlined />}
        onClick={() => {
          setOpen(true);
        }}
      >
        New import
      </Button>
    );

  return (
    <>
      <NxPageHeader
        title="Imports"
        description="Bring products, customers and prices in from a spreadsheet. Your imports are visible only to you."
        actions={start}
      />
      <Card>
        <NxDataTable<ImportJob>
          tableKey="dataio.imports"
          columns={columns}
          rowKey={(j) => j.id}
          list={list}
          page={imports.data}
          loading={imports.isPending}
          error={imports.error}
          onRetry={() => void imports.refetch()}
          searchable={false}
          filters={<FilterSelect list={list} name="kind" label="Records" options={KIND_OPTIONS} />}
          empty={<Empty description="No imports yet.">{start}</Empty>}
        />
      </Card>
      {open && (
        <NewImportModal
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </>
  );
}
