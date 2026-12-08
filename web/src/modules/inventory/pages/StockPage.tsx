import { HistoryOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Drawer,
  Empty,
  Flex,
  Form,
  Input,
  Modal,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermissionIn } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { catalogApi, catalogKeys } from '@/modules/catalog';
import { formatDateTime } from '@/utils/dates';
import { inventoryApi, inventoryKeys, type StockLevel } from '../api/inventoryApi';
import { BranchSelect } from '../components/BranchSelect';
import { useBranchParam } from '../components/useBranchParam';
import { formatQty, itemName } from '../model/format';
import { PERM } from '../model/documents';

const STOCK_LIST: ListSpec = {
  filters: ['branch_id', 'category_id', 'low_stock', 'in_stock'],
  defaultSort: 'product',
};

const YES = [{ value: 'true', label: 'Yes' }];

function ReorderModal({ level, onClose }: { level: StockLevel; onClose: () => void }) {
  const [form] = Form.useForm<{ reorder_level: string }>();
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const save = useMutation({
    mutationFn: (value: string) =>
      inventoryApi.setReorderLevels(level.branch.id, [
        { variant_id: level.variant.id, reorder_level: value === '' ? null : value },
      ]),
    onSuccess: async () => {
      void message.success('Reorder level saved.');
      await queryClient.invalidateQueries({ queryKey: inventoryKeys.all });
      onClose();
    },
    onError: (error) => {
      const unknown = applyServerFieldErrors(form, error, []);
      const first = unknown[0];
      if (first !== undefined) {
        form.setFields([{ name: 'reorder_level', errors: [first] }]);
      }
    },
  });
  return (
    <Modal
      open
      title={`Reorder level · ${itemName(level.variant)}`}
      okText="Save"
      onOk={() => {
        form.submit();
      }}
      confirmLoading={save.isPending}
      onCancel={onClose}
      destroyOnHidden
    >
      <Typography.Paragraph type="secondary">
        The item shows as low stock in {level.branch.name} when what is available falls to this
        level. Leave it empty for no alert.
      </Typography.Paragraph>
      <Form
        form={form}
        layout="vertical"
        initialValues={{ reorder_level: level.reorder_level ?? '' }}
        onFinish={(v) => {
          save.mutate(v.reorder_level.trim());
        }}
      >
        <Form.Item
          name="reorder_level"
          label={`Reorder level (${level.variant.unit.code})`}
          rules={[
            {
              validator: (_r, value: string | undefined) => {
                const v = (value ?? '').trim();
                return v !== '' && !/^[0-9]{1,10}(\.[0-9]{1,4})?$/.test(v)
                  ? Promise.reject(new Error('Enter a number like 10 or 2.5, or leave it empty.'))
                  : Promise.resolve();
              },
            },
          ]}
        >
          <Input inputMode="decimal" autoFocus />
        </Form.Item>
      </Form>
      {save.isError && toApiError(save.error).code !== 'VALIDATION_FAILED' && (
        <Alert type="error" showIcon title={describeFormError(save.error)} />
      )}
    </Modal>
  );
}

function VariantStockDrawer({ level, onClose }: { level: StockLevel; onClose: () => void }) {
  const levels = useQuery({
    queryKey: inventoryKeys.variantStock(level.variant.id),
    queryFn: () => inventoryApi.variantStock(level.variant.id),
  });
  return (
    <Drawer open title={itemName(level.variant)} onClose={onClose} size={520}>
      <Typography.Paragraph type="secondary">
        SKU <span className="nx-mono">{level.variant.sku}</span> in every branch you can see.
      </Typography.Paragraph>
      {levels.isError ? (
        <ApiErrorState error={levels.error} onRetry={() => void levels.refetch()} compact />
      ) : (
        <Table<StockLevel>
          size="small"
          rowKey={(l) => l.branch.id}
          loading={levels.isPending}
          dataSource={levels.data ?? []}
          pagination={false}
          columns={[
            { key: 'branch', title: 'Branch', render: (_v, l) => l.branch.name },
            {
              key: 'on_hand',
              title: 'On hand',
              align: 'right',
              render: (_v, l) => formatQty(l.on_hand, l.variant.unit.code),
            },
            {
              key: 'available',
              title: 'Available',
              align: 'right',
              render: (_v, l) => formatQty(l.available, l.variant.unit.code),
            },
            {
              key: 'low',
              title: '',
              render: (_v, l) =>
                l.low_stock ? <NxStatusBadge label="Low" tone="warning" /> : null,
            },
          ]}
        />
      )}
    </Drawer>
  );
}

export function StockPage() {
  const list = useListState(STOCK_LIST);
  const branchId = useBranchParam(list);
  const to = useWorkspacePath();
  const can = usePermissionIn();
  const branches = useMyBranches();
  const [reorder, setReorder] = useState<StockLevel | null>(null);
  const [spread, setSpread] = useState<StockLevel | null>(null);
  const stock = useQuery({
    queryKey: inventoryKeys.stock(list.apiParams),
    queryFn: () => inventoryApi.stock(list.apiParams),
    enabled: branchId !== undefined,
    placeholderData: keepPreviousData,
  });
  const categories = useQuery({
    queryKey: catalogKeys.categories(false),
    queryFn: () => catalogApi.categories(false),
    staleTime: 60_000,
  });
  const canReorder = branchId !== undefined && can(PERM.reorder, branchId);

  const columns: NxColumn<StockLevel>[] = [
    {
      key: 'product',
      title: 'Item',
      sortKey: 'product',
      hideable: false,
      render: (l) => (
        <Flex vertical>
          <Link to={to(`catalog/products/${l.variant.product_id}`)}>{itemName(l.variant)}</Link>
          <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
            {l.variant.sku}
          </Typography.Text>
        </Flex>
      ),
    },
    {
      key: 'on_hand',
      title: 'On hand',
      sortKey: 'on_hand',
      align: 'right',
      render: (l) => formatQty(l.on_hand, l.variant.unit.code),
    },
    {
      key: 'reserved',
      title: 'Reserved',
      align: 'right',
      defaultHidden: true,
      render: (l) => formatQty(l.reserved, l.variant.unit.code),
    },
    {
      key: 'available',
      title: 'Available',
      sortKey: 'available',
      align: 'right',
      render: (l) => (
        <Typography.Text type={l.available.startsWith('-') ? 'danger' : undefined}>
          {formatQty(l.available, l.variant.unit.code)}
        </Typography.Text>
      ),
    },
    {
      key: 'reorder_level',
      title: 'Reorder level',
      align: 'right',
      render: (l) => {
        const text =
          l.reorder_level === null ? '—' : formatQty(l.reorder_level, l.variant.unit.code);
        return canReorder ? (
          <Button
            type="link"
            size="small"
            aria-label={`Reorder level of ${l.variant.sku}`}
            onClick={() => {
              setReorder(l);
            }}
          >
            {l.reorder_level === null ? 'Set' : text}
          </Button>
        ) : (
          text
        );
      },
    },
    {
      key: 'low_stock',
      title: 'Status',
      render: (l) =>
        l.available.startsWith('-') ? (
          <NxStatusBadge label="Below zero" tone="danger" />
        ) : l.low_stock ? (
          <NxStatusBadge label="Low stock" tone="warning" />
        ) : null,
    },
    {
      key: 'updated_at',
      title: 'Last change',
      defaultHidden: true,
      render: (l) => formatDateTime(l.updated_at),
    },
    {
      key: 'actions',
      title: '',
      hideable: false,
      render: (l) => (
        <Flex gap={4}>
          <Link
            to={to(`inventory/movements?branch_id=${l.branch.id}&variant_id=${l.variant.id}`)}
            aria-label={`Movements of ${l.variant.sku}`}
          >
            <HistoryOutlined /> Movements
          </Link>
          <Button
            type="link"
            size="small"
            onClick={() => {
              setSpread(l);
            }}
          >
            All branches
          </Button>
        </Flex>
      ),
    },
  ];

  const noBranches = branches.isSuccess && branches.data.length === 0;
  return (
    <>
      <NxPageHeader
        title="Stock"
        description="What each branch has on hand and available, with low-stock alerts."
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
        {noBranches ? (
          <Empty description="You don't have access to any branch." />
        ) : (
          <NxDataTable<StockLevel>
            tableKey="inventory.stock"
            columns={columns}
            rowKey={(l) => l.variant.id}
            list={list}
            page={stock.data}
            loading={stock.isFetching || branchId === undefined}
            error={stock.error}
            onRetry={() => {
              void stock.refetch();
            }}
            searchPlaceholder="Search item, SKU or barcode"
            empty={<Empty description="No stock-tracked items yet." />}
            filters={
              <>
                <FilterSelect
                  list={list}
                  name="category_id"
                  label="Category"
                  options={(categories.data ?? []).map((c) => ({ value: c.id, label: c.name }))}
                  loading={categories.isPending}
                />
                <FilterSelect
                  list={list}
                  name="low_stock"
                  label="Low stock"
                  options={YES}
                  width={140}
                />
                <FilterSelect
                  list={list}
                  name="in_stock"
                  label="In stock"
                  options={YES}
                  width={130}
                />
              </>
            }
          />
        )}
      </Card>
      {reorder !== null && (
        <ReorderModal
          level={reorder}
          onClose={() => {
            setReorder(null);
          }}
        />
      )}
      {spread !== null && (
        <VariantStockDrawer
          level={spread}
          onClose={() => {
            setSpread(null);
          }}
        />
      )}
    </>
  );
}
