import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Col,
  Empty,
  Flex,
  Form,
  Input,
  Row,
  Select,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { useNavigate } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { CustomerPicker, type ChosenCustomer } from '@/modules/pos/components/CustomerPicker';
import { toApiError } from '@/services/api';
import { cmp, sub } from '@/utils/decimal';
import { dispatchesApi, dispatchesKeys, type DispatchLineInput } from '../api/dispatchesApi';
import { ordersApi, ordersKeys, type Order } from '../api/ordersApi';
import { orderLabel } from '../model/labels';

interface CandidateLine {
  key: string;
  orderId: string;
  orderNumber: string;
  orderItemId: string;
  sku: string;
  name: string;
  unitCode: string;
  remainingQty: string;
}

export function DispatchCreatePage() {
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();
  const canCreditOverride = usePermission('billing.credit.override');
  const branches = useMyBranches();

  const [selectedBranchId, setSelectedBranchId] = useState<string>('');
  const [customer, setCustomer] = useState<ChosenCustomer | null>(null);
  const [qtyByItem, setQtyByItem] = useState<Record<string, string>>({});
  const [notes, setNotes] = useState('');
  const [allowNegative, setAllowNegative] = useState(false);
  const [overrideCredit, setOverrideCredit] = useState(false);
  const [idemKey, setIdemKey] = useState(() => crypto.randomUUID());
  const [errorBanner, setErrorBanner] = useState<string | null>(null);

  const effectiveBranchId =
    selectedBranchId !== '' ? selectedBranchId : (branches.data?.[0]?.id ?? '');

  const openOrdersQuery = useQuery({
    queryKey: ['dispatches', 'candidates', effectiveBranchId, customer?.id ?? ''] as const,
    queryFn: async () => {
      if (effectiveBranchId === '' || customer === null) {
        return [] as Order[];
      }
      const res = await ordersApi.orders({
        branch_id: effectiveBranchId,
        customer_id: customer.id,
        status: 'confirmed,in_progress,ready',
        page_size: '50',
      });
      return Promise.all(res.items.map((o) => ordersApi.order(o.id)));
    },
    enabled: effectiveBranchId !== '' && customer !== null,
  });

  const candidates: CandidateLine[] = [];
  for (const o of openOrdersQuery.data ?? []) {
    for (const l of o.lines ?? []) {
      const rem = sub(l.qty, l.dispatched_qty);
      if (cmp(rem, '0') > 0) {
        candidates.push({
          key: l.id,
          orderId: o.id,
          orderNumber: orderLabel(o),
          orderItemId: l.id,
          sku: l.sku,
          name: l.name,
          unitCode: l.unit.code,
          remainingQty: rem,
        });
      }
    }
  }

  const createMutation = useMutation({
    mutationFn: async () => {
      setErrorBanner(null);
      const lines: DispatchLineInput[] = [];
      for (const c of candidates) {
        const raw = (qtyByItem[c.orderItemId] ?? '').trim();
        if (raw === '' || raw === '0') continue;
        if (cmp(raw, c.remainingQty) > 0) {
          throw new Error(
            `${c.name} (${c.orderNumber}) quantity ${raw} exceeds remaining ${c.remainingQty}.`,
          );
        }
        lines.push({ order_id: c.orderId, order_item_id: c.orderItemId, qty: raw });
      }
      if (lines.length === 0) {
        throw new Error('Enter at least one dispatch quantity above zero.');
      }
      return dispatchesApi.createDispatch(
        {
          branch_id: effectiveBranchId,
          lines,
          notes: notes.trim(),
          allow_negative_stock: allowNegative,
          override_credit_limit: overrideCredit,
        },
        idemKey,
      );
    },
    onSuccess: async (d) => {
      await qc.invalidateQueries({ queryKey: dispatchesKeys.all });
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success(`Dispatch ${d.number} created.`);
      void navigate(to(`dispatches/${d.id}`));
    },
    onError: (err) => {
      setIdemKey(crypto.randomUUID());
      setErrorBanner(toApiError(err).message);
    },
  });

  return (
    <>
      <NxPageHeader
        title="New dispatch"
        description="Pick a branch and customer, then enter full or partial quantities across open orders (R10)."
        actions={
          <Button
            onClick={() => {
              void navigate(to('dispatches'));
            }}
          >
            Back
          </Button>
        }
      />

      {errorBanner !== null && (
        <Alert type="error" showIcon title={errorBanner} style={{ marginBottom: 16 }} />
      )}

      <Card style={{ marginBottom: 16 }}>
        <Form layout="vertical">
          <Row gutter={12}>
            <Col xs={24} md={8}>
              <Form.Item label="Branch">
                <Select
                  aria-label="Branch"
                  value={effectiveBranchId || undefined}
                  options={(branches.data ?? []).map((b) => ({
                    value: b.id,
                    label: b.name,
                  }))}
                  onChange={(v) => {
                    setSelectedBranchId(v);
                    setQtyByItem({});
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item label="Customer">
                <CustomerPicker
                  value={customer}
                  placeholder="Select customer to load open orders"
                  onChange={(c) => {
                    setCustomer(c);
                    setQtyByItem({});
                  }}
                />
              </Form.Item>
            </Col>
            <Col xs={24} md={8}>
              <Form.Item label="Dispatch notes">
                <Input
                  value={notes}
                  onChange={(e) => {
                    setNotes(e.target.value);
                  }}
                  placeholder="Vehicle / gate pass note"
                />
              </Form.Item>
            </Col>
          </Row>
        </Form>
        <Flex gap={16} wrap>
          <Checkbox
            checked={allowNegative}
            onChange={(e) => {
              setAllowNegative(e.target.checked);
            }}
          >
            Allow negative stock
          </Checkbox>
          {canCreditOverride && (
            <Checkbox
              checked={overrideCredit}
              onChange={(e) => {
                setOverrideCredit(e.target.checked);
              }}
            >
              Override credit limit
            </Checkbox>
          )}
        </Flex>
      </Card>

      <Card
        title="Dispatchable order lines"
        extra={
          candidates.length > 0 && (
            <Flex gap={8}>
              <Button
                size="small"
                onClick={() => {
                  const all: Record<string, string> = {};
                  for (const c of candidates) {
                    all[c.orderItemId] = c.remainingQty;
                  }
                  setQtyByItem(all);
                }}
              >
                Fill all remaining
              </Button>
              <Button
                type="primary"
                loading={createMutation.isPending}
                onClick={() => {
                  createMutation.mutate();
                }}
              >
                Create dispatch
              </Button>
            </Flex>
          )
        }
      >
        {customer === null ? (
          <Empty description="Choose a customer above to see open orders ready for dispatch." />
        ) : openOrdersQuery.isFetching ? (
          <Typography.Text type="secondary">Loading open orders...</Typography.Text>
        ) : candidates.length === 0 ? (
          <Empty description="No remaining un-dispatched lines for this customer in this branch." />
        ) : (
          <Table<CandidateLine>
            dataSource={candidates}
            rowKey={(r) => r.key}
            pagination={false}
            size="small"
            columns={[
              {
                title: 'Order',
                key: 'order',
                render: (_v: unknown, r: CandidateLine) => (
                  <span className="nx-mono">{r.orderNumber}</span>
                ),
              },
              {
                title: 'Item',
                key: 'item',
                render: (_v: unknown, r: CandidateLine) => (
                  <div>
                    <strong>{r.name}</strong>
                    <div className="nx-mono" style={{ fontSize: 12 }}>
                      {r.sku}
                    </div>
                  </div>
                ),
              },
              {
                title: 'Remaining',
                key: 'rem',
                align: 'right',
                render: (_v: unknown, r: CandidateLine) => `${r.remainingQty} ${r.unitCode}`,
              },
              {
                title: 'Dispatch qty',
                key: 'qty',
                width: 150,
                render: (_v: unknown, r: CandidateLine) => (
                  <Input
                    aria-label={`Dispatch qty ${r.sku}`}
                    placeholder="0"
                    value={qtyByItem[r.orderItemId] ?? ''}
                    onChange={(e) => {
                      const val = e.target.value;
                      setQtyByItem((prev) => ({ ...prev, [r.orderItemId]: val }));
                    }}
                  />
                ),
              },
            ]}
          />
        )}
      </Card>
    </>
  );
}
