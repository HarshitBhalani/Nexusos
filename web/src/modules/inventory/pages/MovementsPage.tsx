import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Card, DatePicker, Empty, Flex, Tag, Typography } from 'antd';
import dayjs from 'dayjs';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { formatDateTime } from '@/utils/dates';
import { inventoryApi, inventoryKeys, MOVEMENT_TYPES, type Movement } from '../api/inventoryApi';
import { BranchSelect } from '../components/BranchSelect';
import { formatQty, formatSignedQty, itemName } from '../model/format';
import { MOVEMENT_LABELS } from '../model/documents';
import { useBranchParam } from '../components/useBranchParam';

const MOVEMENT_LIST: ListSpec = {
  filters: ['branch_id', 'variant_id', 'type', 'from', 'to'],
  defaultSort: '-occurred_at',
};

const TYPE_OPTIONS = MOVEMENT_TYPES.map((t) => ({ value: t, label: MOVEMENT_LABELS[t] }));
const DAY = 'YYYY-MM-DD';

function SourceLink({ m }: { m: Movement }) {
  const to = useWorkspacePath();
  if (m.source.type === 'stock_document') {
    return (
      <Link to={to(`inventory/documents/${m.source.id}`)} className="nx-mono">
        {m.source.number ?? 'Document'}
      </Link>
    );
  }
  if (m.source.type === 'invoice' || m.source.type === 'credit_note') {
    return (
      <span className="nx-mono">
        {m.source.number ?? (m.source.type === 'invoice' ? 'Invoice' : 'Credit note')}
      </span>
    );
  }
  return <span>{m.source.number ?? m.source.type}</span>;
}

export function MovementsPage() {
  const list = useListState(MOVEMENT_LIST);
  const branchId = useBranchParam(list);
  const movements = useQuery({
    queryKey: inventoryKeys.movements(list.apiParams),
    queryFn: () => inventoryApi.movements(list.apiParams),
    enabled: branchId !== undefined,
    placeholderData: keepPreviousData,
  });
  const { from, to: until, variant_id: variantId } = list.state.filters;
  const filteredItem = variantId === undefined ? null : movements.data?.items[0]?.variant;

  const columns: NxColumn<Movement>[] = [
    {
      key: 'occurred_at',
      title: 'When',
      sortKey: 'occurred_at',
      render: (m) => formatDateTime(m.occurred_at),
    },
    {
      key: 'item',
      title: 'Item',
      hideable: false,
      render: (m) => (
        <Flex vertical>
          <span>{itemName(m.variant)}</span>
          <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
            {m.variant.sku}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      key: 'type',
      title: 'Movement',
      render: (m) => (MOVEMENT_LABELS as Readonly<Record<string, string>>)[m.type] ?? m.type,
    },
    {
      key: 'qty',
      title: 'Quantity',
      align: 'right',
      render: (m) => (
        <Typography.Text type={m.qty.startsWith('-') ? 'danger' : 'success'}>
          {formatSignedQty(m.qty, m.variant.unit.code)}
        </Typography.Text>
      ),
    },
    {
      key: 'balance_after',
      title: 'Balance after',
      align: 'right',
      render: (m) => formatQty(m.balance_after, m.variant.unit.code),
    },
    { key: 'source', title: 'Document', render: (m) => <SourceLink m={m} /> },
    { key: 'posted_by', title: 'By', render: (m) => m.posted_by?.name ?? '—' },
  ];

  return (
    <>
      <NxPageHeader
        title="Stock movements"
        description="Every change to stock, newest first. Movements are never edited or deleted."
        actions={
          <BranchSelect
            value={branchId}
            width={240}
            onChange={(id) => {
              list.update({ filters: { branch_id: id } });
            }}
          />
        }
      />
      <Card>
        <NxDataTable<Movement>
          tableKey="inventory.movements"
          columns={columns}
          rowKey={(m) => m.id}
          list={list}
          page={movements.data}
          loading={movements.isFetching || branchId === undefined}
          error={movements.error}
          onRetry={() => {
            void movements.refetch();
          }}
          searchPlaceholder="Search item, SKU or barcode"
          empty={<Empty description="No stock has moved in this branch yet." />}
          filters={
            <>
              {variantId !== undefined && (
                <Tag
                  closable
                  onClose={() => {
                    list.update({ filters: { variant_id: '' } });
                  }}
                >
                  Item:{' '}
                  {filteredItem === null || filteredItem === undefined
                    ? 'selected'
                    : filteredItem.sku}
                </Tag>
              )}
              <FilterSelect
                list={list}
                name="type"
                label="Movement"
                options={TYPE_OPTIONS}
                multiple
                width={220}
              />
              <DatePicker.RangePicker
                aria-label="Dates"
                format="D MMM YYYY"
                allowEmpty={[true, true]}
                value={[
                  from === undefined ? null : dayjs(from),
                  until === undefined ? null : dayjs(until),
                ]}
                disabledDate={(d) => d.isAfter(dayjs(), 'day')}
                onChange={(range) => {
                  list.update({
                    filters: {
                      from: range?.[0]?.format(DAY) ?? '',
                      to: range?.[1]?.format(DAY) ?? '',
                    },
                  });
                }}
              />
            </>
          }
        />
      </Card>
    </>
  );
}
