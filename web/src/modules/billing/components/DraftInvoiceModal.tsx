import { useMutation, useQueries, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Checkbox,
  DatePicker,
  Empty,
  Flex,
  Input,
  Modal,
  Select,
  Table,
  Typography,
} from 'antd';
import dayjs, { type Dayjs } from 'dayjs';
import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import { describeFormError } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { FormAlert } from '@/modules/auth/components/FormAlert';
import { BranchSelect } from '@/modules/inventory/components/BranchSelect';
import { ordersApi, ordersKeys, type OrderLine } from '@/modules/orders/api/ordersApi';
import { cmp, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys, type DraftLineInput } from '../api/billingApi';

interface BillableLine extends OrderLine {
  orderId: string;
  orderNumber: string;
  remaining: string;
}

export function DraftInvoiceModal({ open, onClose }: { open: boolean; onClose: () => void }) {
  const branches = useMyBranches();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const queryClient = useQueryClient();
  const { message } = App.useApp();

  const defaultBranch = useMemo(() => {
    const list = branches.data ?? [];
    return (list.find((b) => b.is_default) ?? list[0])?.id ?? '';
  }, [branches.data]);

  const [selectedBranch, setSelectedBranch] = useState<string>('');
  const branchId = selectedBranch || defaultBranch;
  const [selectedOrderIds, setSelectedOrderIds] = useState<string[]>([]);
  const [pickedLines, setPickedLines] = useState<Record<string, string>>({});
  const [dueDate, setDueDate] = useState<Dayjs | null>(null);
  const [notes, setNotes] = useState('');

  const ordersQuery = useQuery({
    queryKey: ['billing', 'draft-orders', branchId],
    enabled: open && branchId !== '',
    queryFn: () =>
      ordersApi.orders({
        branch_id: branchId,
        status: 'confirmed,in_progress,ready',
        page_size: '50',
      }),
  });

  const eligibleOrders = useMemo(
    () => (ordersQuery.data?.items ?? []).filter((o) => o.invoice_status !== 'full'),
    [ordersQuery.data],
  );

  const orderDetails = useQueries({
    queries: selectedOrderIds.map((id) => ({
      queryKey: ordersKeys.detail(id),
      queryFn: () => ordersApi.order(id),
      enabled: open && id !== '',
    })),
  });

  const billableLines: BillableLine[] = useMemo(() => {
    const rows: BillableLine[] = [];
    for (const q of orderDetails) {
      const o = q.data;
      if (o === undefined) {
        continue;
      }
      const orderNum = o.number ?? o.draft_ref;
      for (const l of o.lines ?? []) {
        const remaining = sub(l.qty, l.invoiced_qty);
        if (cmp(remaining, '0') > 0) {
          rows.push({ ...l, orderId: o.id, orderNumber: orderNum, remaining });
        }
      }
    }
    return rows;
  }, [orderDetails]);

  const selectedPayloadLines: DraftLineInput[] = useMemo(() => {
    const out: DraftLineInput[] = [];
    for (const l of billableLines) {
      const qty = pickedLines[l.id];
      if (qty !== undefined && qty.trim() !== '') {
        out.push({ order_id: l.orderId, order_item_id: l.id, qty: qty.trim() });
      }
    }
    return out;
  }, [billableLines, pickedLines]);

  const create = useMutation({
    mutationFn: () =>
      billingApi.createDraftInvoice({
        branch_id: branchId,
        due_date: dueDate === null ? undefined : dueDate.format('YYYY-MM-DD'),
        notes: notes.trim(),
        lines: selectedPayloadLines,
      }),
    onSuccess: async (inv) => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      await queryClient.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success(`Draft invoice ${inv.draft_ref ?? ''} created.`);
      onClose();
      void navigate(to(`billing/invoices/${inv.id}`));
    },
  });

  const handleOrderChange = (ids: string[]) => {
    setSelectedOrderIds(ids);
    const nextPicked: Record<string, string> = {};
    for (const [k, v] of Object.entries(pickedLines)) {
      const line = billableLines.find((b) => b.id === k);
      if (line !== undefined && ids.includes(line.orderId)) {
        nextPicked[k] = v;
      }
    }
    setPickedLines(nextPicked);
  };

  return (
    <Modal
      open={open}
      title="New draft bulk invoice"
      width={820}
      onCancel={onClose}
      okText="Create draft"
      okButtonProps={{
        loading: create.isPending,
        disabled: branchId === '' || selectedPayloadLines.length === 0,
      }}
      onOk={() => {
        create.mutate();
      }}
    >
      <Flex vertical gap={12}>
        <FormAlert message={describeFormError(create.error)} />
        <Alert
          type="info"
          showIcon
          title="Select confirmed bulk orders for the same customer in this branch. Draft invoices reserve quantities without assigning an invoice number or posting receivables until finalised."
        />
        <Flex gap={12} wrap>
          <div style={{ minWidth: 220, flex: 1 }}>
            <Typography.Text type="secondary">Branch</Typography.Text>
            <div style={{ marginTop: 4 }}>
              <BranchSelect
                value={branchId}
                onChange={(v) => {
                  setSelectedBranch(v);
                  setSelectedOrderIds([]);
                  setPickedLines({});
                }}
              />
            </div>
          </div>
          <div style={{ minWidth: 280, flex: 2 }}>
            <Typography.Text type="secondary">Confirmed orders</Typography.Text>
            <Select
              mode="multiple"
              allowClear
              placeholder="Choose one or more orders (same customer)"
              loading={ordersQuery.isFetching}
              value={selectedOrderIds}
              onChange={handleOrderChange}
              style={{ width: '100%', marginTop: 4 }}
              options={eligibleOrders.map((o) => ({
                value: o.id,
                label: `${o.number ?? o.draft_ref} · ${o.customer_name} · ${formatMoney(o.grand_total)}`,
              }))}
            />
          </div>
        </Flex>

        {selectedOrderIds.length > 0 && (
          <Table<BillableLine>
            rowKey="id"
            size="small"
            pagination={false}
            loading={orderDetails.some((d) => d.isFetching)}
            dataSource={billableLines}
            locale={{
              emptyText: (
                <Empty description="Selected orders have no un-invoiced quantities remaining." />
              ),
            }}
            scroll={{ y: 260 }}
            columns={[
              {
                title: '',
                key: 'pick',
                width: 40,
                render: (_, l) => (
                  <Checkbox
                    checked={pickedLines[l.id] !== undefined}
                    onChange={(e) => {
                      setPickedLines((prev) => {
                        if (e.target.checked) {
                          return { ...prev, [l.id]: l.remaining };
                        }
                        return Object.fromEntries(Object.entries(prev).filter(([k]) => k !== l.id));
                      });
                    }}
                  />
                ),
              },
              {
                title: 'Order',
                key: 'order',
                render: (_, l) => <span className="nx-mono">{l.orderNumber}</span>,
              },
              {
                title: 'Item',
                key: 'item',
                render: (_, l) => (
                  <span>
                    {l.name}{' '}
                    <Typography.Text type="secondary" className="nx-mono">
                      ({l.sku})
                    </Typography.Text>
                  </span>
                ),
              },
              {
                title: 'Remaining',
                key: 'rem',
                align: 'right',
                render: (_, l) => `${l.remaining} ${l.unit.code}`,
              },
              {
                title: 'Invoice qty',
                key: 'qty',
                width: 130,
                render: (_, l) => (
                  <Input
                    size="small"
                    aria-label={`Qty for ${l.sku}`}
                    disabled={pickedLines[l.id] === undefined}
                    value={pickedLines[l.id] ?? ''}
                    onChange={(e) => {
                      const val = e.target.value;
                      setPickedLines((prev) => ({ ...prev, [l.id]: val }));
                    }}
                  />
                ),
              },
            ]}
          />
        )}

        <Flex gap={12} wrap>
          <div style={{ minWidth: 180 }}>
            <Typography.Text type="secondary">Due date (optional)</Typography.Text>
            <DatePicker
              format="D MMM YYYY"
              style={{ width: '100%', marginTop: 4 }}
              value={dueDate}
              disabledDate={(d) => d.isBefore(dayjs().startOf('day'))}
              onChange={(d) => {
                setDueDate(d);
              }}
            />
          </div>
          <div style={{ flex: 1, minWidth: 240 }}>
            <Typography.Text type="secondary">Notes (optional)</Typography.Text>
            <Input
              maxLength={2000}
              placeholder="Internal or invoice notes"
              style={{ marginTop: 4 }}
              value={notes}
              onChange={(e) => {
                setNotes(e.target.value);
              }}
            />
          </div>
        </Flex>
      </Flex>
    </Modal>
  );
}
