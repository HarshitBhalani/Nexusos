import { useQuery } from '@tanstack/react-query';
import { Flex, Select, Typography } from 'antd';
import { useEffect, useState } from 'react';
import { catalogApi, catalogKeys, type ProductListItem } from '@/modules/catalog';
import type { PricedVariant } from '../api/pricingApi';

const SEARCH_DELAY_MS = 300;

/** Searches live products by name, SKU or barcode; products with variants need a second choice. */
export function VariantPicker({
  value = null,
  onChange,
  disabled = false,
  id,
}: {
  value?: PricedVariant | null;
  onChange?: (variant: PricedVariant | null) => void;
  disabled?: boolean;
  id?: string;
}) {
  const [text, setText] = useState('');
  const [q, setQ] = useState('');
  const [product, setProduct] = useState<ProductListItem | null>(null);

  useEffect(() => {
    const timer = setTimeout(() => {
      setQ(text.trim());
    }, SEARCH_DELAY_MS);
    return () => {
      clearTimeout(timer);
    };
  }, [text]);

  const params = { q, page_size: '20', sort: 'name' };
  const products = useQuery({
    queryKey: catalogKeys.products(params),
    queryFn: () => catalogApi.products(params),
    enabled: q !== '',
    staleTime: 30_000,
  });
  const detail = useQuery({
    queryKey: catalogKeys.product(product?.id ?? ''),
    queryFn: () => catalogApi.product(product?.id ?? ''),
    enabled: product?.has_variants === true,
  });

  const items = products.data?.items ?? [];
  const chooseProduct = (productId: string | undefined) => {
    const chosen = items.find((p) => p.id === productId) ?? null;
    setProduct(chosen);
    if (chosen === null || chosen.has_variants) {
      onChange?.(null);
      return;
    }
    onChange?.({
      id: chosen.default_variant.id,
      product_id: chosen.id,
      product_name: chosen.name,
      name: '',
      sku: chosen.default_variant.sku,
      unit_code: chosen.unit.code,
    });
  };

  const variants = (detail.data?.variants ?? []).filter((v) => v.archived_at === null);
  return (
    <Flex vertical gap={8}>
      <Select
        id={id}
        showSearch={{ filterOption: false, onSearch: setText, searchValue: text }}
        allowClear
        disabled={disabled}
        placeholder="Search products by name, SKU or barcode"
        aria-label="Product"
        loading={products.isFetching}
        value={product?.id ?? (value === null ? undefined : value.product_id)}
        notFoundContent={
          q === '' ? 'Type to search.' : products.isFetching ? 'Searching…' : 'No products found.'
        }
        options={
          items.length === 0 && value !== null && product === null
            ? [{ value: value.product_id, label: value.product_name }]
            : items.map((p) => ({
                value: p.id,
                label: p.has_variants
                  ? `${p.name} (${String(p.variant_count)} variants)`
                  : `${p.name} · ${p.default_variant.sku}`,
              }))
        }
        onChange={chooseProduct}
        onClear={() => {
          chooseProduct(undefined);
        }}
      />
      {product?.has_variants === true && (
        <Select
          aria-label="Variant"
          placeholder="Choose the variant"
          loading={detail.isPending}
          disabled={disabled}
          value={value?.id}
          options={variants.map((v) => ({ value: v.id, label: `${v.name} · ${v.sku}` }))}
          onChange={(variantId: string) => {
            const v = variants.find((x) => x.id === variantId);
            if (v !== undefined && detail.data !== undefined) {
              onChange?.({
                id: v.id,
                product_id: detail.data.id,
                product_name: detail.data.name,
                name: v.name,
                sku: v.sku,
                unit_code: detail.data.unit.code,
              });
            }
          }}
        />
      )}
      {value !== null && (
        <Typography.Text type="secondary">
          SKU <span className="nx-mono">{value.sku}</span> · priced per {value.unit_code}
        </Typography.Text>
      )}
    </Flex>
  );
}
