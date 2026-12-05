import { PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Flex, Form, Modal, Skeleton, Table, Tabs, Tag, Typography } from 'antd';
import { useState } from 'react';
import { useParams } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { RecordStatus } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import { catalogApi, catalogKeys, type Product, type Variant } from '../api/catalogApi';
import { ProductImages } from '../components/ProductImages';
import { ProductFields } from '../components/ProductFields';
import { VariantFields } from '../components/VariantFields';
import { PRODUCT_FIELD_NAMES, toProductFields, type ProductFormValues } from '../model/productForm';
import {
  toVariantInput,
  VARIANT_FIELD_NAMES,
  variantAsInput,
  type VariantFormValues,
} from '../model/variantForm';

/** Keeps the detail cache fresh from a mutation's response and refreshes lists. */
function useProductCache(productId: string) {
  const queryClient = useQueryClient();
  return async (product?: Product) => {
    if (product !== undefined) {
      queryClient.setQueryData(catalogKeys.product(productId), product);
    } else {
      await queryClient.invalidateQueries({ queryKey: catalogKeys.product(productId) });
    }
    await queryClient.invalidateQueries({ queryKey: catalogKeys.productLists });
  };
}

function DetailsForm({ product, canManage }: { product: Product; canManage: boolean }) {
  const [form] = Form.useForm<ProductFormValues>();
  const { message } = App.useApp();
  const refresh = useProductCache(product.id);
  const archived = product.archived_at !== null;

  const save = useMutation({
    mutationFn: (values: ProductFormValues) =>
      catalogApi.updateProduct(product.id, {
        ...toProductFields(values),
        version: product.version,
      }),
    onSuccess: async (updated) => {
      void message.success('Product saved.');
      await refresh(updated);
      form.resetFields();
    },
    onError: async (error) => {
      if (toApiError(error).code === 'VERSION_CONFLICT') {
        void message.warning(describeFormError(error));
        await refresh();
        form.resetFields();
        return;
      }
      applyServerFieldErrors(form, error, PRODUCT_FIELD_NAMES);
    },
  });

  return (
    <Form<ProductFormValues>
      // Re-mount with fresh values whenever the server version changes.
      key={product.version}
      form={form}
      layout="vertical"
      requiredMark="optional"
      disabled={!canManage || archived || save.isPending}
      initialValues={{
        name: product.name,
        description: product.description,
        category_id: product.category?.id,
        brand_id: product.brand?.id,
        unit_id: product.unit.id,
        tax_class_id: product.tax_class?.id,
        track_stock: product.track_stock,
        status: product.status,
        has_variants: product.has_variants,
      }}
      onFinish={(values) => {
        save.mutate({ ...values, has_variants: product.has_variants });
      }}
    >
      <ProductFields />
      <FormAlert
        message={
          save.isError && toApiError(save.error).code !== 'VERSION_CONFLICT'
            ? describeFormError(save.error)
            : null
        }
      />
      {canManage && !archived && (
        <Flex justify="flex-end">
          <Button type="primary" htmlType="submit" loading={save.isPending}>
            Save changes
          </Button>
        </Flex>
      )}
    </Form>
  );
}

type VariantEditing = { variant: Variant | null } | null;

function VariantModal({
  product,
  variant,
  onClose,
}: {
  product: Product;
  variant: Variant | null;
  onClose: () => void;
}) {
  const [form] = Form.useForm<VariantFormValues>();
  const { message } = App.useApp();
  const refresh = useProductCache(product.id);
  const named = product.has_variants;

  const save = useMutation({
    mutationFn: (values: VariantFormValues) =>
      variant === null
        ? catalogApi.addVariant(product.id, toVariantInput(values, named))
        : catalogApi.updateVariant(product.id, variant.id, {
            ...toVariantInput(values, named),
            attributes: variant.attributes,
            version: variant.version,
          }),
    onSuccess: async (updated) => {
      void message.success(variant === null ? 'Variant added.' : 'Variant saved.');
      await refresh(updated);
      onClose();
    },
    onError: async (error) => {
      const apiError = toApiError(error);
      if (apiError.code === 'VERSION_CONFLICT') {
        void message.warning(describeFormError(error));
        await refresh();
        onClose();
        return;
      }
      if (apiError.code === 'DUPLICATE_SKU' || apiError.code === 'DUPLICATE_BARCODE') {
        form.setFields([
          {
            name: apiError.code === 'DUPLICATE_SKU' ? 'sku' : 'barcode',
            errors: [apiError.message],
          },
        ]);
        return;
      }
      applyServerFieldErrors(form, error, VARIANT_FIELD_NAMES);
    },
  });

  return (
    <Modal
      open
      width={760}
      title={
        variant === null ? 'Add variant' : `Edit ${variant.name === '' ? 'variant' : variant.name}`
      }
      okText={variant === null ? 'Add variant' : 'Save variant'}
      confirmLoading={save.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<VariantFormValues>
        form={form}
        layout="vertical"
        requiredMark="optional"
        disabled={save.isPending}
        initialValues={
          variant === null
            ? { status: 'active', standard_price: '' }
            : {
                name: variant.name,
                sku: variant.sku,
                barcode: variant.barcode ?? undefined,
                standard_price: variant.standard_price,
                mrp: variant.mrp ?? undefined,
                cost_price: variant.cost_price ?? undefined,
                status: variant.status,
              }
        }
        onFinish={(values) => {
          save.mutate(values);
        }}
      >
        <VariantFields path={[]} named={named} showStatus />
        <FormAlert
          message={
            save.isError &&
            ![
              'VERSION_CONFLICT',
              'DUPLICATE_SKU',
              'DUPLICATE_BARCODE',
              'VALIDATION_FAILED',
            ].includes(toApiError(save.error).code)
              ? describeFormError(save.error)
              : null
          }
        />
      </Form>
    </Modal>
  );
}

function VariantsTab({ product, canManage }: { product: Product; canManage: boolean }) {
  const { message } = App.useApp();
  const refresh = useProductCache(product.id);
  const [editing, setEditing] = useState<VariantEditing>(null);
  const canSeeCost = usePermission('products.cost.view');
  const archived = product.archived_at !== null;
  const editable = canManage && !archived;

  const act = useMutation({
    mutationFn: ({
      variant,
      action,
    }: {
      variant: Variant;
      action: 'archive' | 'restore' | 'default';
    }) => {
      switch (action) {
        case 'archive':
          return catalogApi.archiveVariant(product.id, variant.id);
        case 'restore':
          return catalogApi.restoreVariant(product.id, variant.id);
        default:
          return catalogApi.updateVariant(product.id, variant.id, {
            ...variantAsInput(variant),
            is_default: true,
            version: variant.version,
          });
      }
    },
    onSuccess: async (updated) => {
      await refresh(updated);
    },
    onError: async (error) => {
      void message.error(describeFormError(error));
      await refresh();
    },
  });

  return (
    <>
      {editable && product.has_variants && (
        <Flex justify="flex-end" style={{ marginBottom: 12 }}>
          <Button
            icon={<PlusOutlined />}
            onClick={() => {
              setEditing({ variant: null });
            }}
          >
            Add variant
          </Button>
        </Flex>
      )}
      <Table<Variant>
        rowKey="id"
        pagination={false}
        dataSource={product.variants}
        scroll={{ x: 'max-content' }}
        columns={[
          ...(product.has_variants
            ? [
                {
                  title: 'Variant',
                  key: 'name',
                  render: (_: unknown, v: Variant) => (
                    <>
                      {v.name} {v.is_default && <Tag color="blue">Default</Tag>}
                    </>
                  ),
                },
              ]
            : []),
          { title: 'SKU', key: 'sku', render: (_, v) => <span className="nx-mono">{v.sku}</span> },
          {
            title: 'Barcode',
            key: 'barcode',
            render: (_, v) => <span className="nx-mono">{v.barcode ?? '—'}</span>,
          },
          {
            title: 'Price',
            key: 'price',
            align: 'right',
            render: (_, v) => <NxMoney value={v.standard_price} />,
          },
          { title: 'MRP', key: 'mrp', align: 'right', render: (_, v) => <NxMoney value={v.mrp} /> },
          ...(canSeeCost
            ? [
                {
                  title: 'Cost',
                  key: 'cost',
                  align: 'right' as const,
                  render: (_: unknown, v: Variant) => <NxMoney value={v.cost_price} />,
                },
              ]
            : []),
          {
            title: 'Status',
            key: 'status',
            render: (_, v) => <RecordStatus status={v.status} archivedAt={v.archived_at} />,
          },
          ...(editable
            ? [
                {
                  title: <span className="nx-sr-only">Actions</span>,
                  key: 'actions',
                  render: (_: unknown, v: Variant) => {
                    const label = v.name === '' ? product.name : v.name;
                    if (v.archived_at !== null) {
                      return (
                        <Button
                          size="small"
                          aria-label={`Restore ${label}`}
                          loading={act.isPending && act.variables.variant.id === v.id}
                          onClick={() => {
                            act.mutate({ variant: v, action: 'restore' });
                          }}
                        >
                          Restore
                        </Button>
                      );
                    }
                    return (
                      <Flex gap={4}>
                        <Button
                          size="small"
                          aria-label={`Edit ${label}`}
                          onClick={() => {
                            setEditing({ variant: v });
                          }}
                        >
                          Edit
                        </Button>
                        {product.has_variants && !v.is_default && (
                          <>
                            <Button
                              size="small"
                              aria-label={`Make ${label} the default`}
                              onClick={() => {
                                act.mutate({ variant: v, action: 'default' });
                              }}
                            >
                              Make default
                            </Button>
                            <Button
                              size="small"
                              danger
                              aria-label={`Archive ${label}`}
                              onClick={() => {
                                act.mutate({ variant: v, action: 'archive' });
                              }}
                            >
                              Archive
                            </Button>
                          </>
                        )}
                      </Flex>
                    );
                  },
                },
              ]
            : []),
        ]}
      />
      {editing !== null && (
        <VariantModal
          product={product}
          variant={editing.variant}
          onClose={() => {
            setEditing(null);
          }}
        />
      )}
    </>
  );
}

export function ProductDetailPage() {
  const { productId = '' } = useParams();
  const { message, modal } = App.useApp();
  const canManage = usePermission('products.product.manage');
  const refresh = useProductCache(productId);
  const product = useQuery({
    queryKey: catalogKeys.product(productId),
    queryFn: () => catalogApi.product(productId),
  });

  const archive = useMutation({
    mutationFn: (restore: boolean) =>
      restore ? catalogApi.restoreProduct(productId) : catalogApi.archiveProduct(productId),
    onSuccess: async (_data, restore) => {
      void message.success(restore ? 'Product restored.' : 'Product archived.');
      await refresh();
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });

  if (product.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (product.isError) {
    return (
      <ApiErrorState
        error={product.error}
        onRetry={() => {
          void product.refetch();
        }}
      />
    );
  }
  const p = product.data;
  const archived = p.archived_at !== null;

  return (
    <>
      <NxPageHeader
        title={p.name}
        extra={<RecordStatus status={p.status} archivedAt={p.archived_at} />}
        description={
          <Typography.Text type="secondary">
            {p.unit.code}
            {p.category !== null && ` · ${p.category.name}`}
            {p.brand !== null && ` · ${p.brand.name}`} · Updated {formatDateTime(p.updated_at)}
          </Typography.Text>
        }
        actions={
          <Can permission="products.product.manage">
            {archived ? (
              <Button
                loading={archive.isPending}
                onClick={() => {
                  archive.mutate(true);
                }}
              >
                Restore product
              </Button>
            ) : (
              <Button
                danger
                loading={archive.isPending}
                onClick={() => {
                  modal.confirm({
                    title: `Archive ${p.name}?`,
                    content:
                      'It disappears from lists, search and barcode lookup. Its codes stay reserved and you can restore it later.',
                    okText: 'Archive',
                    okButtonProps: { danger: true },
                    onOk: () => archive.mutateAsync(false),
                  });
                }}
              >
                Archive
              </Button>
            )}
          </Can>
        }
      />
      <Card>
        <Tabs
          items={[
            {
              key: 'details',
              label: 'Details',
              children: <DetailsForm product={p} canManage={canManage} />,
            },
            {
              key: 'variants',
              label: p.has_variants ? `Variants (${String(p.variants.length)})` : 'Price and codes',
              children: <VariantsTab product={p} canManage={canManage} />,
            },
            {
              key: 'images',
              label: 'Images',
              children: <ProductImages productId={p.id} editable={canManage && !archived} />,
            },
          ]}
        />
      </Card>
    </>
  );
}
