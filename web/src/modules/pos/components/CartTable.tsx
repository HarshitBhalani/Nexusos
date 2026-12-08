import { DeleteOutlined, EditOutlined, MinusOutlined, PlusOutlined } from '@ant-design/icons';
import { Button, Flex, Form, Input, Modal, Radio, Table, Tag, Typography } from 'antd';
import { useState } from 'react';
import type { InvoiceLine, Quote } from '@/modules/billing/api/billingApi';
import { add, cmp, isDecimal, isZero, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { validQty, type CartLine } from '../model/cart';

interface LineEditValues {
  discountKind: 'amount' | 'percent';
  discount: string;
  price: string;
}

function LineEditModal({
  line,
  quoted,
  canDiscount,
  canOverride,
  onSave,
  onClose,
}: {
  line: CartLine;
  quoted: InvoiceLine | undefined;
  canDiscount: boolean;
  canOverride: boolean;
  onSave: (patch: Pick<CartLine, 'unitPrice' | 'discount'>) => void;
  onClose: () => void;
}) {
  const [form] = Form.useForm<LineEditValues>();
  return (
    <Modal
      open
      title={line.name}
      okText="Apply"
      onCancel={onClose}
      onOk={() => {
        form.submit();
      }}
      destroyOnHidden
    >
      <Form<LineEditValues>
        form={form}
        layout="vertical"
        initialValues={{
          discountKind: line.discount?.kind ?? 'percent',
          discount: line.discount?.value ?? '',
          price: line.unitPrice ?? '',
        }}
        onFinish={(v) => {
          const discount = v.discount.trim();
          const price = v.price.trim().replace(/,/g, '');
          onSave({
            discount: discount === '' ? undefined : { kind: v.discountKind, value: discount },
            unitPrice: price === '' ? undefined : price,
          });
        }}
      >
        {canOverride && (
          <Form.Item
            name="price"
            label="Price per unit"
            extra={
              quoted === undefined
                ? 'Leave empty to use the normal price.'
                : `Normal price ${formatMoney(quoted.price_overridden ? quoted.standard_price : quoted.unit_price)}. Leave empty to use it. Changes are recorded.`
            }
            rules={[
              {
                validator: (_r, value: string | undefined) => {
                  const v = (value ?? '').trim().replace(/,/g, '');
                  return v === '' || (/^[0-9]{1,12}(\.[0-9]{1,2})?$/.test(v) && !isZero(v))
                    ? Promise.resolve()
                    : Promise.reject(new Error('Enter a price like 120 or 99.50.'));
                },
              },
            ]}
          >
            <Input inputMode="decimal" prefix="₹" />
          </Form.Item>
        )}
        {canDiscount && (
          <>
            <Form.Item name="discountKind" label="Discount">
              <Radio.Group
                optionType="button"
                options={[
                  { value: 'percent', label: '%' },
                  { value: 'amount', label: '₹ off the line' },
                ]}
              />
            </Form.Item>
            <Form.Item
              name="discount"
              dependencies={['discountKind']}
              rules={[
                ({ getFieldValue }) => ({
                  validator: (_r, value: string | undefined) => {
                    const v = (value ?? '').trim();
                    if (v === '') {
                      return Promise.resolve();
                    }
                    if (!/^[0-9]{1,12}(\.[0-9]{1,2})?$/.test(v)) {
                      return Promise.reject(new Error('Enter a number like 10 or 25.50.'));
                    }
                    if (getFieldValue('discountKind') === 'percent' && cmp(v, '100') > 0) {
                      return Promise.reject(new Error('A percentage can be at most 100.'));
                    }
                    return Promise.resolve();
                  },
                }),
              ]}
            >
              <Input inputMode="decimal" aria-label="Discount value" placeholder="No discount" />
            </Form.Item>
          </>
        )}
      </Form>
    </Modal>
  );
}

/** The cart, with amounts from the server's quote (prices and tax are never worked out here). */
export function CartTable({
  cart,
  quote,
  canDiscount,
  canOverride,
  onChange,
  onRemove,
}: {
  cart: readonly CartLine[];
  quote: Quote | undefined;
  canDiscount: boolean;
  canOverride: boolean;
  onChange: (
    variantId: string,
    patch: Partial<Pick<CartLine, 'qty' | 'unitPrice' | 'discount'>>,
  ) => void;
  onRemove: (variantId: string) => void;
}) {
  const [editing, setEditing] = useState<CartLine | null>(null);
  const quoted = (variantId: string) => quote?.lines.find((l) => l.variant_id === variantId);
  const step = (l: CartLine, by: string) => {
    if (!isDecimal(l.qty)) {
      onChange(l.variantId, { qty: '1' });
      return;
    }
    const next = by === '1' ? add(l.qty, '1') : sub(l.qty, '1');
    if (cmp(next, '0') > 0) {
      onChange(l.variantId, { qty: next });
    }
  };

  return (
    <>
      <Table<CartLine>
        size="small"
        rowKey={(l) => l.variantId}
        pagination={false}
        dataSource={[...cart]}
        locale={{ emptyText: 'The cart is empty. Scan or search to add items.' }}
        columns={[
          {
            key: 'item',
            title: 'Item',
            render: (_v, l) => {
              const q = quoted(l.variantId);
              return (
                <Flex vertical>
                  <span>{l.name}</span>
                  <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                    <span className="nx-mono">{l.sku}</span>
                    {q !== undefined && ` · ${formatMoney(q.unit_price)} / ${l.unitCode}`}
                  </Typography.Text>
                  <Flex gap={4} wrap>
                    {l.unitPrice !== undefined && <Tag color="purple">Price changed</Tag>}
                    {q !== undefined && !isZero(q.discount) && (
                      <Tag color="green">−{formatMoney(q.discount)}</Tag>
                    )}
                  </Flex>
                </Flex>
              );
            },
          },
          {
            key: 'qty',
            title: 'Qty',
            width: 150,
            render: (_v, l) => (
              <Flex gap={4} align="center">
                <Button
                  size="small"
                  icon={<MinusOutlined />}
                  aria-label={`One less ${l.sku}`}
                  onClick={() => {
                    step(l, '-1');
                  }}
                />
                <Input
                  size="small"
                  inputMode="decimal"
                  aria-label={`Quantity of ${l.sku}`}
                  status={validQty(l.qty, l.decimals) ? undefined : 'error'}
                  value={l.qty}
                  style={{ width: 64, textAlign: 'right' }}
                  onChange={(e) => {
                    onChange(l.variantId, { qty: e.target.value });
                  }}
                />
                <Button
                  size="small"
                  icon={<PlusOutlined />}
                  aria-label={`One more ${l.sku}`}
                  onClick={() => {
                    step(l, '1');
                  }}
                />
              </Flex>
            ),
          },
          {
            key: 'total',
            title: 'Amount',
            align: 'right',
            render: (_v, l) => {
              const q = quoted(l.variantId);
              return validQty(l.qty, l.decimals) ? (
                q === undefined ? (
                  '…'
                ) : (
                  formatMoney(q.line_total)
                )
              ) : (
                <Typography.Text type="danger">
                  {l.decimals === 0 ? 'Whole units' : `Max ${String(l.decimals)} decimals`}
                </Typography.Text>
              );
            },
          },
          {
            key: 'actions',
            title: '',
            width: 80,
            render: (_v, l) => (
              <Flex gap={2}>
                {(canDiscount || canOverride) && (
                  <Button
                    type="text"
                    size="small"
                    icon={<EditOutlined />}
                    aria-label={`Discount or price for ${l.sku}`}
                    onClick={() => {
                      setEditing(l);
                    }}
                  />
                )}
                <Button
                  type="text"
                  size="small"
                  danger
                  icon={<DeleteOutlined />}
                  aria-label={`Remove ${l.sku}`}
                  onClick={() => {
                    onRemove(l.variantId);
                  }}
                />
              </Flex>
            ),
          },
        ]}
      />
      {editing !== null && (
        <LineEditModal
          line={editing}
          quoted={quoted(editing.variantId)}
          canDiscount={canDiscount}
          canOverride={canOverride}
          onClose={() => {
            setEditing(null);
          }}
          onSave={(patch) => {
            onChange(editing.variantId, patch);
            setEditing(null);
          }}
        />
      )}
    </>
  );
}
