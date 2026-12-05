import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Flex,
  Radio,
  Row,
  Segmented,
  Skeleton,
  Statistic,
  Steps,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDateTime } from '@/utils/dates';
import {
  DATA_KINDS,
  dataioApi,
  dataKeys,
  importRunning,
  type CommitMode,
  type ImportJob,
  type ImportRow,
  type ImportRowStatus,
} from '../api/dataioApi';
import { ImportStatusBadge, RowStatusBadge } from '../components/JobStatus';

const POLL_MS = 1500;
const ROW_PAGE_SIZE = 50;

type RowFilter = 'all' | ImportRowStatus;

function step(job: ImportJob): number {
  switch (job.status) {
    case 'queued':
    case 'validating':
      return 0;
    case 'validated':
      return 1;
    case 'committing':
      return 2;
    case 'completed':
      return 3;
    default:
      return job.validated_at === null ? 0 : 2;
  }
}

/** Where a committed row's record lives in the app. */
function targetPath(job: ImportJob, row: ImportRow): string | null {
  if (row.target_id === null) {
    return null;
  }
  switch (job.kind) {
    case 'products':
      return `catalog/products/${row.target_id}`;
    case 'customers':
      return `customers/${row.target_id}`;
    default:
      return null;
  }
}

function Values({ row }: { row: ImportRow }) {
  const entries = Object.entries(row.data).filter(([, value]) => value !== '');
  return (
    <Typography.Text style={{ fontSize: 12 }}>
      {entries.slice(0, 6).map(([key, value], index) => (
        <span key={key}>
          {index > 0 && ' · '}
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            {key}:
          </Typography.Text>{' '}
          {value}
        </span>
      ))}
      {entries.length > 6 && ` · +${String(entries.length - 6)} more`}
    </Typography.Text>
  );
}

function CommitPanel({ job }: { job: ImportJob }) {
  const canUpdate = usePermission(DATA_KINDS[job.kind].updatePermission);
  const [mode, setMode] = useState<CommitMode>('skip_duplicates');
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const valid = job.create_rows + job.update_rows;
  const commit = useMutation({
    mutationFn: () => dataioApi.commit(job.id, mode),
    onSuccess: async (updated) => {
      queryClient.setQueryData(dataKeys.import(job.id), updated);
      await queryClient.invalidateQueries({ queryKey: dataKeys.importLists });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  const writes = mode === 'update_existing' ? valid : job.create_rows;

  if (valid === 0) {
    return (
      <Alert
        type="error"
        showIcon
        title="No row can be imported."
        description="Fix the errors below in your file and start a new import."
      />
    );
  }
  return (
    <Card title="Confirm the import" style={{ marginBottom: 16 }}>
      {job.update_rows > 0 && (
        <Radio.Group
          value={mode}
          onChange={(event) => {
            setMode(event.target.value as CommitMode);
          }}
          style={{ display: 'flex', flexDirection: 'column', gap: 8, marginBottom: 16 }}
        >
          <Radio value="skip_duplicates">
            Only add new records; leave the {job.update_rows} existing one
            {job.update_rows === 1 ? '' : 's'} unchanged
          </Radio>
          <Radio value="update_existing" disabled={!canUpdate}>
            Also update the {job.update_rows} existing record{job.update_rows === 1 ? '' : 's'}{' '}
            (empty cells keep the current value)
            {!canUpdate && ' — you do not have permission to update them'}
          </Radio>
        </Radio.Group>
      )}
      <Flex align="center" gap={12} wrap>
        <Button
          type="primary"
          loading={commit.isPending}
          disabled={writes === 0}
          onClick={() => {
            commit.mutate();
          }}
        >
          Import {writes} row{writes === 1 ? '' : 's'}
        </Button>
        {job.error_rows > 0 && (
          <Typography.Text type="secondary">
            {job.error_rows} row{job.error_rows === 1 ? '' : 's'} with errors will be left out.
          </Typography.Text>
        )}
      </Flex>
    </Card>
  );
}

export function ImportDetailPage() {
  const { importId = '' } = useParams();
  const to = useWorkspacePath();
  const [filter, setFilter] = useState<RowFilter>('all');
  const [page, setPage] = useState(1);

  const job = useQuery({
    queryKey: dataKeys.import(importId),
    queryFn: () => dataioApi.import(importId),
    refetchInterval: (query) =>
      query.state.data !== undefined && importRunning(query.state.data.status) ? POLL_MS : false,
  });
  const status = job.data?.status;
  const rowParams: Record<string, string> = {
    page: String(page),
    page_size: String(ROW_PAGE_SIZE),
    ...(filter === 'all' ? {} : { status: filter }),
  };
  const rows = useQuery({
    // The status is part of the key so rows refresh as the job moves on.
    queryKey: [...dataKeys.rows(importId, rowParams), status],
    queryFn: () => dataioApi.rows(importId, rowParams),
    enabled: status !== undefined && status !== 'queued' && status !== 'validating',
    placeholderData: keepPreviousData,
  });

  if (job.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (job.isError) {
    return <ApiErrorState error={job.error} onRetry={() => void job.refetch()} />;
  }
  const j = job.data;
  const running = importRunning(j.status);

  return (
    <>
      <NxPageHeader
        title={j.filename}
        extra={<ImportStatusBadge status={j.status} />}
        description={`${DATA_KINDS[j.kind].label} · started ${formatDateTime(j.created_at)}`}
      />
      <Card style={{ marginBottom: 16 }}>
        <Steps
          current={step(j)}
          status={j.status === 'failed' ? 'error' : running ? 'process' : undefined}
          items={[
            { title: 'Check rows' },
            { title: 'Review' },
            { title: 'Import' },
            { title: 'Done' },
          ]}
        />
      </Card>
      {j.status === 'failed' && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title="The import stopped"
          description={j.error ?? 'Unknown error.'}
        />
      )}
      {running && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title={
            j.status === 'committing'
              ? 'Importing rows. You can leave this page; the import continues.'
              : 'Checking every row. This page updates by itself.'
          }
        />
      )}
      <Row gutter={16} style={{ marginBottom: 16 }}>
        {[
          ['Rows', j.total_rows],
          ['With errors', j.error_rows],
          ['New', j.create_rows],
          ['Existing', j.update_rows],
          ['Imported', j.committed_rows],
          ['Skipped', j.skipped_rows],
          ['Failed', j.failed_rows],
        ].map(([title, value]) => (
          <Col key={String(title)} xs={12} sm={6} md={3}>
            <Card size="small">
              <Statistic title={title} value={value} />
            </Card>
          </Col>
        ))}
      </Row>
      {j.status === 'validated' && <CommitPanel job={j} />}
      {j.status === 'completed' && (
        <Alert
          type={j.failed_rows > 0 ? 'warning' : 'success'}
          showIcon
          style={{ marginBottom: 16 }}
          title={`Imported ${String(j.committed_rows)} row${j.committed_rows === 1 ? '' : 's'}${
            j.skipped_rows > 0 ? `, skipped ${String(j.skipped_rows)}` : ''
          }${j.failed_rows > 0 ? `, ${String(j.failed_rows)} failed (see the messages below)` : ''}.`}
        />
      )}
      <Card
        title="Rows"
        extra={
          <Segmented<RowFilter>
            value={filter}
            onChange={(value) => {
              setFilter(value);
              setPage(1);
            }}
            options={[
              { value: 'all', label: 'All' },
              { value: 'error', label: 'Errors' },
              { value: 'valid', label: 'Ready' },
              { value: 'committed', label: 'Imported' },
              { value: 'skipped', label: 'Skipped' },
              { value: 'failed', label: 'Failed' },
            ]}
          />
        }
      >
        {rows.isError ? (
          <ApiErrorState
            error={rows.error}
            compact
            showNavigation={false}
            onRetry={() => void rows.refetch()}
          />
        ) : (
          <Table<ImportRow>
            rowKey="row_no"
            size="small"
            loading={rows.isFetching || (rows.isPending && !running)}
            dataSource={rows.data?.items}
            scroll={{ x: 'max-content' }}
            locale={{ emptyText: running ? 'Rows appear once they are checked.' : 'No rows.' }}
            pagination={{
              current: page,
              pageSize: ROW_PAGE_SIZE,
              total: rows.data?.meta.total ?? 0,
              showSizeChanger: false,
              onChange: setPage,
            }}
            columns={[
              { title: 'Row', key: 'row', width: 70, render: (_, r) => r.row_no },
              {
                title: 'Status',
                key: 'status',
                render: (_, r) => <RowStatusBadge status={r.status} />,
              },
              {
                title: 'Action',
                key: 'action',
                render: (_, r) => {
                  const path = targetPath(j, r);
                  const label =
                    r.action === 'create' ? 'New' : r.action === 'update' ? 'Existing' : '—';
                  return path === null ? label : <Link to={to(path)}>{label}</Link>;
                },
              },
              { title: 'Values', key: 'values', render: (_, r) => <Values row={r} /> },
              {
                title: 'Problems',
                key: 'problems',
                render: (_, r) => {
                  const problems = Object.entries(r.errors);
                  if (problems.length === 0 && r.message === null) {
                    return '—';
                  }
                  return (
                    <Flex vertical>
                      {problems.map(([field, problem]) => (
                        <Typography.Text key={field} type="danger" style={{ fontSize: 12 }}>
                          {`${field}: ${problem}`}
                        </Typography.Text>
                      ))}
                      {r.message !== null && (
                        <Typography.Text
                          type={r.status === 'failed' ? 'danger' : 'secondary'}
                          style={{ fontSize: 12 }}
                        >
                          {r.message}
                        </Typography.Text>
                      )}
                    </Flex>
                  );
                },
              },
            ]}
          />
        )}
      </Card>
    </>
  );
}
