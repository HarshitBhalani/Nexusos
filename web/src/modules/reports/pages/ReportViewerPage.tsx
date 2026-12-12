import { ArrowLeftOutlined, ExportOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Col, Empty, Row, Skeleton, Statistic, Typography } from 'antd';
import { useMemo, useState } from 'react';
import { Link, useParams } from 'react-router';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import type { Page } from '@/services/api';
import { formatDate } from '@/utils/dates';
import {
  REPORT_PERM,
  reportsApi,
  reportsKeys,
  type ColumnSpec,
  type ReportDefinition,
} from '../api/reportsApi';
import { ReportExportModal, ReportFilterBar } from '../components/ReportFilters';

const REPORT_LIST: ListSpec = {
  filters: [
    'branch_id',
    'customer_id',
    'group_id',
    'payment_mode_id',
    'from',
    'to',
    'channel',
    'doc_kind',
    'status',
    'supply_status',
    'overdue_only',
    'low_stock_only',
    'late',
  ],
  defaultSort: '',
};

type ReportRow = Record<string, unknown>;

function renderCell(col: ColumnSpec, raw: unknown) {
  if (raw === null || raw === undefined || raw === '') {
    return '—';
  }
  const str =
    typeof raw === 'string' || typeof raw === 'number' || typeof raw === 'boolean'
      ? String(raw)
      : '';
  if (str === '') {
    return '—';
  }
  switch (col.type) {
    case 'money':
      return <NxMoney value={str} />;
    case 'date':
      return formatDate(str);
    case 'boolean':
      return str === 'true' ? 'Yes' : 'No';
    default:
      return str;
  }
}

function humanizeTotalKey(key: string, colsByKey: ReadonlyMap<string, ColumnSpec>): string {
  const col = colsByKey.get(key);
  if (col !== undefined) {
    return col.label;
  }
  switch (key) {
    case 'cgst':
      return 'CGST';
    case 'sgst':
      return 'SGST';
    case 'igst':
      return 'IGST';
    case 'invoice_count':
      return 'Invoices';
    case 'receipt_count':
      return 'Receipts';
    case 'customer_count':
      return 'Customers';
    case 'order_count':
      return 'Orders';
    case 'late_count':
      return 'Late orders';
    case 'total_on_hand':
      return 'Total on hand';
    case 'total_stock_value':
      return 'Selling value';
    case 'total_cost_value':
      return 'Cost value';
    default:
      return key.replaceAll('_', ' ').replace(/\b\w/g, (ch) => ch.toUpperCase());
  }
}

function isCountOrQtyKey(key: string): boolean {
  return (
    key.endsWith('_count') ||
    key.endsWith('_qty') ||
    key.includes('qty') ||
    key.includes('on_hand') ||
    key === 'invoices'
  );
}

function renderTotalValue(key: string, val: unknown, colsByKey: ReadonlyMap<string, ColumnSpec>) {
  const str = typeof val === 'string' || typeof val === 'number' ? String(val) : '—';
  const colType = colsByKey.get(key)?.type;
  if (
    typeof val === 'number' ||
    colType === 'integer' ||
    colType === 'number' ||
    isCountOrQtyKey(key)
  ) {
    return <span>{str}</span>;
  }
  if (colType === 'money' || /^-?\d+(\.\d+)?$/.test(str)) {
    return <NxMoney value={str} />;
  }
  return <span>{str}</span>;
}

function buildColumns(def: ReportDefinition): NxColumn<ReportRow>[] {
  const sortable = new Set(def.sorts);
  return def.columns.map((col, idx) => ({
    key: col.key,
    title: col.label,
    align: col.align === 'right' ? 'right' : 'left',
    hideable: idx > 0,
    sortKey: sortable.has(col.key) ? col.key : undefined,
    render: (row) => renderCell(col, row[col.key]),
  }));
}

export function ReportViewerPage() {
  const { reportKey = '' } = useParams();
  const to = useWorkspacePath();
  const list = useListState(REPORT_LIST);
  const canExport = usePermission(REPORT_PERM.export);
  const [exportOpen, setExportOpen] = useState(false);

  const run = useQuery({
    queryKey: reportsKeys.run(reportKey, list.apiParams),
    queryFn: () => reportsApi.run(reportKey, list.apiParams),
    enabled: reportKey !== '',
    placeholderData: keepPreviousData,
  });

  const def = run.data?.data.report;

  const columns = useMemo(() => (def === undefined ? [] : buildColumns(def)), [def]);

  const colsByKey = useMemo(() => {
    const map = new Map<string, ColumnSpec>();
    for (const c of def?.columns ?? []) {
      map.set(c.key, c);
    }
    return map;
  }, [def]);

  const pageData: Page<ReportRow> | undefined = useMemo(() => {
    if (run.data === undefined) {
      return undefined;
    }
    return {
      items: run.data.data.rows.map((row, idx) => ({ ...row, _row_key: String(idx) })),
      meta: run.data.meta,
    };
  }, [run.data]);

  if (run.isPending && def === undefined) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (run.isError && def === undefined) {
    return <ApiErrorState error={run.error} onRetry={() => void run.refetch()} />;
  }
  if (def === undefined) {
    return <Empty description="Report not found." />;
  }

  const totalsEntries = Object.entries(run.data?.data.totals ?? {});
  const hasSearch = def.filters.some((f) => f.type === 'search');

  return (
    <>
      <NxPageHeader
        title={def.name}
        description={def.description}
        actions={
          <>
            <Link to={to('reports')}>
              <Button icon={<ArrowLeftOutlined />}>All reports</Button>
            </Link>
            {canExport && (
              <Button
                type="primary"
                icon={<ExportOutlined />}
                onClick={() => {
                  setExportOpen(true);
                }}
              >
                Export
              </Button>
            )}
          </>
        }
      />

      {totalsEntries.length > 0 && (
        <Card style={{ marginBottom: 16 }}>
          <Row gutter={[16, 16]}>
            {totalsEntries.map(([k, v]) => (
              <Col key={k} xs={12} sm={8} md={6} lg={4}>
                <Statistic
                  title={humanizeTotalKey(k, colsByKey)}
                  valueRender={() => renderTotalValue(k, v, colsByKey)}
                />
              </Col>
            ))}
          </Row>
        </Card>
      )}

      <Card>
        <NxDataTable<ReportRow>
          tableKey={`reports.${def.key}`}
          columns={columns}
          rowKey={(row) => (typeof row._row_key === 'string' ? row._row_key : '')}
          list={list}
          page={pageData}
          loading={run.isFetching}
          error={run.error}
          onRetry={() => void run.refetch()}
          searchable={hasSearch}
          searchPlaceholder={def.filters.find((f) => f.type === 'search')?.label ?? 'Search'}
          filters={
            def.filters.some((f) => f.type !== 'search') ? (
              <ReportFilterBar reportKey={def.key} filters={def.filters} list={list} />
            ) : undefined
          }
          empty={
            <Empty
              description={
                <Typography.Text type="secondary">No rows match these filters.</Typography.Text>
              }
            />
          }
        />
      </Card>

      {exportOpen && (
        <ReportExportModal
          reportKey={def.key}
          reportName={def.name}
          params={list.apiParams}
          onClose={() => {
            setExportOpen(false);
          }}
        />
      )}
    </>
  );
}
