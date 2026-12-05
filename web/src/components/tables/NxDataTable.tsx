import { Button, Empty, Table, type TableColumnType } from 'antd';
import { useEffect, useMemo, type ReactNode } from 'react';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import type { Page } from '@/services/api';
import { ColumnSettings } from './ColumnSettings';
import { resolveLayout, type ColumnLayoutItem } from './columnLayout';
import { hasActiveFilters, PAGE_SIZES, sortFor, sortOrderOf } from './listState';
import { NxFilterBar } from './NxFilterBar';
import { SavedViews } from './SavedViews';
import type { ListController } from './useListState';
import { useTablePreferences } from './useTablePreferences';

export interface NxColumn<T> {
  /** Stable key (lower snake case); also the key saved in preferences. */
  key: string;
  title: string;
  render: (row: T) => ReactNode;
  /** The API sort field. Only columns with a sortKey are sortable (matches the server allowlist). */
  sortKey?: string;
  width?: number;
  align?: 'left' | 'right' | 'center';
  /** Columns that identify a row can't be hidden. Default true. */
  hideable?: boolean;
  defaultHidden?: boolean;
}

export interface NxDataTableProps<T> {
  /** Preference key, e.g. `catalog.products`. */
  tableKey: string;
  columns: readonly NxColumn<T>[];
  rowKey: (row: T) => string;
  list: ListController;
  page: Page<T> | undefined;
  loading: boolean;
  error: unknown;
  onRetry: () => void;
  searchPlaceholder?: string;
  /** False when the list endpoint has no `q` parameter. */
  searchable?: boolean;
  /** Filter controls shown next to the search box. */
  filters?: ReactNode;
  /** What to show when there are no rows and no filters (e.g. a "create" call to action). */
  empty?: ReactNode;
  /** Row selection with a bulk action bar. */
  selection?: {
    selected: readonly string[];
    onChange: (keys: string[]) => void;
    actions: ReactNode;
  };
}

/**
 * Server-paginated table (docs/03 "Tables"): URL-synced page, sort, search and filters; per-user
 * column visibility and order; saved views; loading, empty and error states.
 */
export function NxDataTable<T extends object>({
  tableKey,
  columns,
  rowKey,
  list,
  page,
  loading,
  error,
  onRetry,
  searchPlaceholder,
  searchable,
  filters,
  empty,
  selection,
}: NxDataTableProps<T>) {
  const { preferences, loaded, save } = useTablePreferences(tableKey);
  const layout = useMemo(
    () => resolveLayout(columns, preferences.columns),
    [columns, preferences.columns],
  );
  const titles = useMemo(() => Object.fromEntries(columns.map((c) => [c.key, c.title])), [columns]);
  const fixed = useMemo(
    () => new Set(columns.filter((c) => c.hideable === false).map((c) => c.key)),
    [columns],
  );

  // A filter change can leave the URL on a page that no longer exists.
  const totalPages = page?.meta.total_pages;
  const { update } = list;
  const currentPage = list.state.page;
  useEffect(() => {
    if (totalPages !== undefined && totalPages > 0 && currentPage > totalPages) {
      update({ page: totalPages }, { replace: true });
    }
  }, [totalPages, currentPage, update]);

  const saveLayout = (next: ColumnLayoutItem[]) => {
    save.mutate({ columns: next, saved_views: preferences.saved_views });
  };

  const byKey = new Map(columns.map((c) => [c.key, c]));
  const antColumns: TableColumnType<T>[] = layout.flatMap((item) => {
    const column = byKey.get(item.key);
    if (column === undefined || !item.visible) {
      return [];
    }
    return [
      {
        key: column.key,
        title: column.title,
        align: column.align,
        width: item.width ?? column.width,
        render: (_value: unknown, row: T) => column.render(row),
        sorter: column.sortKey !== undefined,
        sortOrder:
          column.sortKey === undefined ? undefined : sortOrderOf(list.state.sort, column.sortKey),
        sortDirections: ['ascend', 'descend'],
      },
    ];
  });

  const filtered = hasActiveFilters(list.state);
  const emptyContent = filtered ? (
    <Empty description="No results match these filters.">
      <Button onClick={list.reset}>Clear filters</Button>
    </Empty>
  ) : (
    (empty ?? <Empty description="Nothing here yet." />)
  );

  return (
    <>
      <NxFilterBar
        list={list}
        searchPlaceholder={searchPlaceholder}
        searchable={searchable}
        tools={
          <>
            <SavedViews
              list={list}
              preferences={preferences}
              saving={save.isPending || !loaded}
              onSave={(input) => {
                save.mutate(input);
              }}
            />
            <ColumnSettings
              layout={layout}
              titles={titles}
              fixed={fixed}
              disabled={!loaded}
              onChange={saveLayout}
              onReset={() => {
                save.mutate({ columns: [], saved_views: preferences.saved_views });
              }}
            />
          </>
        }
      >
        {filters}
      </NxFilterBar>
      {selection !== undefined && selection.selected.length > 0 && (
        <div className="nx-bulk-bar" role="region" aria-label="Bulk actions">
          <span>{selection.selected.length} selected</span>
          {selection.actions}
          <Button
            type="link"
            onClick={() => {
              selection.onChange([]);
            }}
          >
            Clear selection
          </Button>
        </div>
      )}
      {error !== null && error !== undefined && page === undefined ? (
        <ApiErrorState error={error} compact showNavigation={false} onRetry={onRetry} />
      ) : (
        <Table<T>
          rowKey={rowKey}
          sticky
          size="middle"
          loading={loading}
          dataSource={page?.items}
          columns={antColumns}
          scroll={{ x: 'max-content' }}
          locale={{ emptyText: loading ? ' ' : emptyContent }}
          rowSelection={
            selection === undefined
              ? undefined
              : {
                  selectedRowKeys: [...selection.selected],
                  onChange: (keys) => {
                    selection.onChange(keys.map(String));
                  },
                }
          }
          pagination={{
            current: list.state.page,
            pageSize: list.state.pageSize,
            total: page?.meta.total ?? 0,
            pageSizeOptions: PAGE_SIZES.map(String),
            showSizeChanger: true,
            showTotal: (total, [from, to]) => `${from}–${to} of ${total}`,
          }}
          onChange={(pagination, _filters, sorter, extra) => {
            if (extra.action === 'sort') {
              const s = Array.isArray(sorter) ? sorter[0] : sorter;
              const column = columns.find((c) => c.key === s?.columnKey);
              if (column?.sortKey !== undefined) {
                list.update({ sort: sortFor(column.sortKey, s?.order) });
              }
              return;
            }
            if (extra.action === 'paginate') {
              const size = pagination.pageSize ?? list.state.pageSize;
              list.update(
                size === list.state.pageSize
                  ? { page: pagination.current ?? 1 }
                  : { pageSize: size },
              );
            }
          }}
        />
      )}
    </>
  );
}
