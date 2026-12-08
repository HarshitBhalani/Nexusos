import { BarcodeOutlined } from '@ant-design/icons';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Card, Empty, Flex, Input, List, Modal, Spin, Typography, type InputRef } from 'antd';
import { forwardRef, useEffect, useState } from 'react';
import { catalogApi, catalogKeys, type Product, type ProductListItem } from '@/modules/catalog';
import { formatMoney } from '@/utils/money';
import type { CartItem } from '../model/cart';

const SEARCH_DELAY_MS = 250;

function fromList(p: ProductListItem): CartItem {
  return {
    variantId: p.default_variant.id,
    sku: p.default_variant.sku,
    name: p.name,
    unitCode: p.unit.code,
    decimals: p.unit.decimals_allowed,
  };
}

function fromVariant(p: Product, variantId: string): CartItem | null {
  const v = p.variants.find((x) => x.id === variantId);
  return v === undefined
    ? null
    : {
        variantId: v.id,
        sku: v.sku,
        name: v.name === '' ? p.name : `${p.name} — ${v.name}`,
        unitCode: p.unit.code,
        decimals: p.unit.decimals_allowed,
      };
}

function VariantChooser({
  productId,
  onPick,
  onClose,
}: {
  productId: string;
  onPick: (item: CartItem) => void;
  onClose: () => void;
}) {
  const product = useQuery({
    queryKey: catalogKeys.product(productId),
    queryFn: () => catalogApi.product(productId),
  });
  const variants = (product.data?.variants ?? []).filter(
    (v) => v.archived_at === null && v.status === 'active',
  );
  return (
    <Modal open title={product.data?.name ?? 'Choose a variant'} footer={null} onCancel={onClose}>
      {product.isPending ? (
        <Spin />
      ) : (
        <List
          dataSource={variants}
          locale={{ emptyText: 'No active variants.' }}
          renderItem={(v) => (
            <List.Item
              style={{ cursor: 'pointer' }}
              onClick={() => {
                const item = product.data === undefined ? null : fromVariant(product.data, v.id);
                if (item !== null) {
                  onPick(item);
                }
              }}
              extra={formatMoney(v.standard_price)}
            >
              <List.Item.Meta
                title={v.name}
                description={<span className="nx-mono">{v.sku}</span>}
              />
            </List.Item>
          )}
        />
      )}
    </Modal>
  );
}

/**
 * Search by name, SKU or barcode. A scanner types the code and presses Enter: an exact
 * barcode or SKU match goes straight into the cart.
 */
export const ProductSearch = forwardRef<InputRef, { onAdd: (item: CartItem) => void }>(
  function ProductSearch({ onAdd }, ref) {
    const [text, setText] = useState('');
    const [q, setQ] = useState('');
    const [choosing, setChoosing] = useState<string | null>(null);
    const queryClient = useQueryClient();
    const { message } = App.useApp();

    useEffect(() => {
      const timer = setTimeout(() => {
        setQ(text.trim());
      }, SEARCH_DELAY_MS);
      return () => {
        clearTimeout(timer);
      };
    }, [text]);

    const params = { q, page_size: '12', sort: 'name', status: 'active' };
    const products = useQuery({
      queryKey: catalogKeys.products(params),
      queryFn: () => catalogApi.products(params),
      enabled: q !== '',
      staleTime: 60_000,
    });

    const pick = (p: ProductListItem) => {
      if (p.has_variants) {
        setChoosing(p.id);
        return;
      }
      onAdd(fromList(p));
      setText('');
      setQ('');
    };

    /** Enter: an exact code match is added at once (scanner); otherwise the only result. */
    const scan = async () => {
      const code = text.trim();
      if (code === '') {
        return;
      }
      const scanParams = { q: code, page_size: '12', sort: 'name', status: 'active' };
      const found = await queryClient.query({
        queryKey: catalogKeys.products(scanParams),
        queryFn: () => catalogApi.products(scanParams),
        staleTime: 60_000,
      });
      const lower = code.toLowerCase();
      const direct = found.items.find(
        (p) =>
          !p.has_variants &&
          (p.default_variant.barcode === code || p.default_variant.sku.toLowerCase() === lower),
      );
      if (direct !== undefined) {
        pick(direct);
        return;
      }
      for (const p of found.items.filter((x) => x.has_variants)) {
        const detail = await queryClient.query({
          queryKey: catalogKeys.product(p.id),
          queryFn: () => catalogApi.product(p.id),
          staleTime: 60_000,
        });
        const v = detail.variants.find(
          (x) => x.archived_at === null && (x.barcode === code || x.sku.toLowerCase() === lower),
        );
        const item = v === undefined ? null : fromVariant(detail, v.id);
        if (item !== null) {
          onAdd(item);
          setText('');
          setQ('');
          return;
        }
      }
      const only = found.items.length === 1 ? found.items[0] : undefined;
      if (only !== undefined) {
        pick(only);
      } else if (found.items.length === 0) {
        void message.warning(`Nothing matches "${code}".`);
      }
    };

    const items = products.data?.items ?? [];
    return (
      <Flex vertical gap={12}>
        <Input
          ref={ref}
          size="large"
          allowClear
          prefix={<BarcodeOutlined />}
          placeholder="Scan a barcode or search items (F2)"
          aria-label="Search items"
          value={text}
          onChange={(e) => {
            setText(e.target.value);
          }}
          onPressEnter={() => {
            void scan();
          }}
        />
        {q === '' ? (
          <Typography.Text type="secondary">
            Scan or type to find items. Scanning the same item again adds one more.
          </Typography.Text>
        ) : products.isFetching && items.length === 0 ? (
          <Spin />
        ) : items.length === 0 ? (
          <Empty description="No items found." image={Empty.PRESENTED_IMAGE_SIMPLE} />
        ) : (
          <Flex wrap gap={8}>
            {items.map((p) => (
              <Card
                key={p.id}
                size="small"
                hoverable
                role="button"
                aria-label={`Add ${p.name}`}
                style={{ width: 168 }}
                onClick={() => {
                  pick(p);
                }}
              >
                <Typography.Text strong ellipsis={{ tooltip: p.name }}>
                  {p.name}
                </Typography.Text>
                <div>
                  <Typography.Text type="secondary" className="nx-mono" style={{ fontSize: 12 }}>
                    {p.has_variants ? `${String(p.variant_count)} variants` : p.default_variant.sku}
                  </Typography.Text>
                </div>
                {!p.has_variants && <div>{formatMoney(p.default_variant.standard_price)}</div>}
              </Card>
            ))}
          </Flex>
        )}
        {choosing !== null && (
          <VariantChooser
            productId={choosing}
            onPick={(item) => {
              onAdd(item);
              setChoosing(null);
              setText('');
              setQ('');
            }}
            onClose={() => {
              setChoosing(null);
            }}
          />
        )}
      </Flex>
    );
  },
);
