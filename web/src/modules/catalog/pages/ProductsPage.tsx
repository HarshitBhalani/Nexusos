import { PictureOutlined, PlusOutlined } from '@ant-design/icons';
import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Empty, Flex, Typography } from 'antd';
import { Link, useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { ArchiveScopeSelect } from '@/components/tables/ArchiveScopeSelect';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { apiUrl } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import { catalogApi, catalogKeys, type ProductListItem } from '../api/catalogApi';
import { useCatalogLookups } from '../api/useCatalogLookups';

const PRODUCT_LIST: ListSpec = {
  filters: ['category_id', 'brand_id', 'tax_class_id', 'status', 'archived', 'include_archived'],
  defaultSort: 'name',
};

const STATUS_OPTIONS = [
  { value: 'active', label: 'Active' },
  { value: 'inactive', label: 'Inactive' },
];

function useProductColumns(): NxColumn<ProductListItem>[] {
  const to = useWorkspacePath();
  return [
    {
      key: 'image',
      title: 'Image',
      width: 64,
      render: (p) =>
        p.primary_image === null ? (
          <span className="nx-thumb" aria-hidden style={{ display: 'grid', placeItems: 'center' }}>
            <PictureOutlined style={{ color: 'var(--nx-color-text-muted)' }} />
          </span>
        ) : (
          <img className="nx-thumb" src={apiUrl(p.primary_image.url)} alt="" loading="lazy" />
        ),
    },
    {
      key: 'name',
      title: 'Name',
      sortKey: 'name',
      hideable: false,
      render: (p) => (
        <Flex vertical>
          <Link to={to(`catalog/products/${p.id}`)}>{p.name}</Link>
          {p.has_variants && (
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              {p.variant_count} variant{p.variant_count === 1 ? '' : 's'}
            </Typography.Text>
          )}
        </Flex>
      ),
    },
    {
      key: 'sku',
      title: 'SKU',
      sortKey: 'sku',
      render: (p) => <span className="nx-mono">{p.default_variant.sku}</span>,
    },
    {
      key: 'barcode',
      title: 'Barcode',
      defaultHidden: true,
      render: (p) => <span className="nx-mono">{p.default_variant.barcode ?? '—'}</span>,
    },
    { key: 'category', title: 'Category', render: (p) => p.category?.name ?? '—' },
    { key: 'brand', title: 'Brand', render: (p) => p.brand?.name ?? '—' },
    { key: 'unit', title: 'Unit', defaultHidden: true, render: (p) => p.unit.code },
    {
      key: 'tax_class',
      title: 'Tax class',
      defaultHidden: true,
      render: (p) => p.tax_class?.name ?? '—',
    },
    {
      key: 'price',
      title: 'Price',
      sortKey: 'standard_price',
      align: 'right',
      render: (p) => <NxMoney value={p.default_variant.standard_price} />,
    },
    {
      key: 'mrp',
      title: 'MRP',
      align: 'right',
      defaultHidden: true,
      render: (p) => <NxMoney value={p.default_variant.mrp} />,
    },
    {
      key: 'status',
      title: 'Status',
      render: (p) => <RecordStatus status={p.status} archivedAt={p.archived_at} />,
    },
    {
      key: 'updated_at',
      title: 'Updated',
      sortKey: 'updated_at',
      defaultHidden: true,
      render: (p) => formatDateTime(p.updated_at),
    },
  ];
}

export function ProductsPage() {
  const list = useListState(PRODUCT_LIST);
  const lookups = useCatalogLookups();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const columns = useProductColumns();
  const products = useQuery({
    queryKey: catalogKeys.products(list.apiParams),
    queryFn: () => catalogApi.products(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const create = () => {
    void navigate(to('catalog/products/new'));
  };

  return (
    <>
      <NxPageHeader
        title="Products"
        description="Everything you sell, with variants, prices and images."
        actions={
          <Can permission="products.product.manage">
            <Button type="primary" icon={<PlusOutlined />} onClick={create}>
              New product
            </Button>
          </Can>
        }
      />
      <Card>
        <NxDataTable<ProductListItem>
          tableKey="catalog.products"
          columns={columns}
          rowKey={(p) => p.id}
          list={list}
          page={products.data}
          loading={products.isFetching}
          error={products.error}
          onRetry={() => {
            void products.refetch();
          }}
          searchPlaceholder="Search name, SKU or barcode"
          empty={
            <Empty description="No products yet.">
              <Can permission="products.product.manage">
                <Button type="primary" onClick={create}>
                  Create your first product
                </Button>
              </Can>
            </Empty>
          }
          filters={
            <>
              <FilterSelect
                list={list}
                name="category_id"
                label="Category"
                options={lookups.categoryOptions}
                loading={lookups.categories.isPending}
                width={200}
              />
              <FilterSelect
                list={list}
                name="brand_id"
                label="Brand"
                options={lookups.brandOptions}
                loading={lookups.brands.isPending}
              />
              <FilterSelect
                list={list}
                name="tax_class_id"
                label="Tax class"
                options={lookups.taxClassOptions}
                loading={lookups.taxClasses.isPending}
              />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                options={STATUS_OPTIONS}
                multiple
                width={160}
              />
              <ArchiveScopeSelect list={list} />
            </>
          }
        />
      </Card>
    </>
  );
}
