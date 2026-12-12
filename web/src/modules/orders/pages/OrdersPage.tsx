import { PlusOutlined, DownloadOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Col,
  DatePicker,
  Empty,
  Flex,
  Row,
  Segmented,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import dayjs from 'dayjs';
import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { Can } from '@/components/access/Can';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useMyBranches } from '@/hooks/useMyBranches';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDate } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import { ordersApi, ordersKeys, type Order, type OrderStatus } from '../api/ordersApi';
import { OrderStatusBadges } from '../components/OrderShared';
import {
  BOARD_COLUMNS,
  ORDER_STATUS_META,
  ORDER_STATUS_OPTIONS,
  orderCustomerName,
  orderLabel,
  ordersToCsv,
} from '../model/labels';

const ORDER_LIST: ListSpec = {
  filters: ['branch_id', 'order_type_id', 'status', 'from', 'to', 'late', 'created_by'],
  defaultSort: '-created_at',
};

function OrderBoardView({
  orders,
  canManage,
  onTransition,
  busyId,
  to,
}: {
  orders: readonly Order[];
  canManage: boolean;
  onTransition: (order: Order, next: 'confirm' | 'start' | 'ready') => void;
  busyId: string | null;
  to: (path: string) => string;
}) {
  return (
    <Row gutter={[12, 12]}>
      {BOARD_COLUMNS.map((status) => {
        const meta = ORDER_STATUS_META[status];
        const colOrders = orders.filter((o) => o.status === status);
        const nextAction: { key: 'confirm' | 'start' | 'ready'; label: string } | null =
          status === 'draft'
            ? { key: 'confirm', label: 'Confirm' }
            : status === 'confirmed'
              ? { key: 'start', label: 'Start' }
              : status === 'in_progress'
                ? { key: 'ready', label: 'Mark ready' }
                : null;
        return (
          <Col key={status} xs={24} sm={12} lg={6}>
            <Card
              size="small"
              title={
                <Flex justify="space-between" align="center">
                  <span>{meta.label}</span>
                  <Tag>{colOrders.length}</Tag>
                </Flex>
              }
            >
              {colOrders.length === 0 ? (
                <Typography.Text type="secondary">No orders</Typography.Text>
              ) : (
                <Space orientation="vertical" style={{ width: '100%' }} size={8}>
                  {colOrders.map((o) => (
                    <Card key={o.id} size="small" hoverable>
                      <Flex justify="space-between" align="flex-start" gap={4}>
                        <Link to={to(`orders/${o.id}`)} className="nx-mono">
                          <strong>{orderLabel(o)}</strong>
                        </Link>
                        {o.late && <Tag color="red">Late</Tag>}
                      </Flex>
                      <div>{orderCustomerName(o)}</div>
                      <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                        {o.branch.name} · {o.type.name}
                      </Typography.Text>
                      <Flex justify="space-between" align="center" style={{ marginTop: 6 }}>
                        <strong>{formatMoney(o.grand_total)}</strong>
                        {canManage && nextAction !== null && (
                          <Button
                            size="small"
                            loading={busyId === o.id}
                            onClick={() => {
                              onTransition(o, nextAction.key);
                            }}
                          >
                            {nextAction.label}
                          </Button>
                        )}
                      </Flex>
                    </Card>
                  ))}
                </Space>
              )}
            </Card>
          </Col>
        );
      })}
    </Row>
  );
}

export function OrdersPage() {
  const { message } = App.useApp();
  const to = useWorkspacePath();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const canManage = usePermission('orders.order.manage');
  const list = useListState(ORDER_LIST);
  const [view, setView] = useState<'list' | 'board'>('list');
  const [selectedIds, setSelectedIds] = useState<string[]>([]);
  const [bulkReport, setBulkReport] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);

  const branches = useMyBranches();
  const orderTypes = useQuery({
    queryKey: ordersKeys.types({ active: 'true' }),
    queryFn: () => ordersApi.orderTypes({ active: 'true' }),
    staleTime: 5 * 60_000,
  });

  const boardParams =
    view === 'board' ? { ...list.apiParams, page: '1', page_size: '100' } : list.apiParams;
  const orders = useQuery({
    queryKey: ordersKeys.list(boardParams),
    queryFn: () => ordersApi.orders(boardParams),
    placeholderData: keepPreviousData,
  });

  const transitionOne = useMutation({
    mutationFn: async ({
      order,
      action,
    }: {
      order: Order;
      action: 'confirm' | 'start' | 'ready';
    }) => {
      setBusyId(order.id);
      if (action === 'confirm') {
        return ordersApi.confirmOrder(order.id, {
          version: order.version,
          expected_total: order.grand_total,
        });
      }
      if (action === 'start') {
        return ordersApi.startOrder(order.id, order.version);
      }
      return ordersApi.readyOrder(order.id, order.version);
    },
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      void message.success('Order updated.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
    onSettled: () => {
      setBusyId(null);
    },
  });

  const bulkAction = useMutation({
    mutationFn: async (action: 'confirm' | 'start' | 'ready') => {
      const items = (orders.data?.items ?? []).filter((o) => selectedIds.includes(o.id));
      let okCount = 0;
      const failed: string[] = [];
      for (const o of items) {
        try {
          if (action === 'confirm') {
            await ordersApi.confirmOrder(o.id, {
              version: o.version,
              expected_total: o.grand_total,
            });
          } else if (action === 'start') {
            await ordersApi.startOrder(o.id, o.version);
          } else {
            await ordersApi.readyOrder(o.id, o.version);
          }
          okCount++;
        } catch (err) {
          failed.push(`${orderLabel(o)}: ${toApiError(err).message}`);
        }
      }
      return { okCount, failed };
    },
    onSuccess: async ({ okCount, failed }) => {
      await qc.invalidateQueries({ queryKey: ordersKeys.all });
      setSelectedIds([]);
      if (failed.length === 0) {
        setBulkReport(null);
        void message.success(`Updated ${okCount} order${okCount === 1 ? '' : 's'}.`);
      } else {
        setBulkReport(`Updated ${okCount}. Failed: ${failed.join(' | ')}`);
      }
    },
  });

  const handleExportCsv = () => {
    const rows = orders.data?.items ?? [];
    if (rows.length === 0) {
      void message.info('No orders in the current view to export.');
      return;
    }
    const blob = new Blob([ordersToCsv(rows)], { type: 'text/csv;charset=utf-8;' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `orders-${dayjs().format('YYYYMMDD-HHmm')}.csv`;
    link.click();
    URL.revokeObjectURL(url);
  };

  const columns: NxColumn<Order>[] = [
    {
      key: 'number',
      title: 'Order',
      sortKey: 'number',
      hideable: false,
      render: (o) => (
        <Link to={to(`orders/${o.id}`)} className="nx-mono">
          {orderLabel(o)}
        </Link>
      ),
    },
    {
      key: 'order_date',
      title: 'Date',
      sortKey: 'order_date',
      render: (o) => formatDate(o.order_date),
    },
    {
      key: 'customer',
      title: 'Customer',
      render: (o) => orderCustomerName(o),
    },
    {
      key: 'branch',
      title: 'Branch',
      render: (o) => o.branch.name,
    },
    {
      key: 'type',
      title: 'Type',
      render: (o) => o.type.name,
    },
    {
      key: 'required_by_at',
      title: 'Required by',
      sortKey: 'required_by_at',
      render: (o) => (o.required_by_at === null ? '—' : formatDate(o.required_by_at)),
    },
    {
      key: 'grand_total',
      title: 'Total',
      sortKey: 'grand_total',
      align: 'right',
      render: (o) => formatMoney(o.grand_total),
    },
    {
      key: 'status',
      title: 'Status',
      sortKey: 'status',
      render: (o) => <OrderStatusBadges order={o} />,
    },
  ];

  const branchOptions = (branches.data ?? []).map((b) => ({ value: b.id, label: b.name }));
  const typeOptions = (orderTypes.data?.items ?? []).map((t) => ({ value: t.id, label: t.name }));
  const fromVal = list.state.filters.from;
  const toVal = list.state.filters.to;
  const statusVal = list.state.filters.status as OrderStatus | undefined;

  const filters = (
    <>
      <FilterSelect list={list} name="branch_id" label="Branch" options={branchOptions} />
      <FilterSelect list={list} name="order_type_id" label="Order type" options={typeOptions} />
      <Select
        aria-label="Status"
        allowClear
        placeholder="All statuses"
        style={{ minWidth: 160 }}
        value={statusVal}
        options={ORDER_STATUS_OPTIONS}
        onChange={(v: OrderStatus | undefined) => {
          list.update({ filters: { status: v ?? '' } });
        }}
      />
      <DatePicker.RangePicker
        aria-label="Order dates"
        value={[
          fromVal !== undefined ? dayjs(fromVal) : null,
          toVal !== undefined ? dayjs(toVal) : null,
        ]}
        onChange={(dates) => {
          list.update({
            filters: {
              from: dates?.[0] ? dates[0].format('YYYY-MM-DD') : '',
              to: dates?.[1] ? dates[1].format('YYYY-MM-DD') : '',
            },
          });
        }}
      />
      <Checkbox
        checked={list.state.filters.late === 'true'}
        onChange={(e) => {
          list.update({ filters: { late: e.target.checked ? 'true' : '' } });
        }}
      >
        Late only
      </Checkbox>
      <Checkbox
        checked={list.state.filters.created_by === 'me'}
        onChange={(e) => {
          list.update({ filters: { created_by: e.target.checked ? 'me' : '' } });
        }}
      >
        My orders
      </Checkbox>
    </>
  );

  return (
    <>
      <NxPageHeader
        title="Orders"
        description="Bulk sales orders across branches, with reservations, supply status and invoicing."
        actions={
          <>
            <Segmented
              value={view}
              options={[
                { label: 'List', value: 'list' },
                { label: 'Board', value: 'board' },
              ]}
              onChange={(v) => {
                setView(v as 'list' | 'board');
              }}
            />
            <Button icon={<DownloadOutlined />} onClick={handleExportCsv}>
              Export CSV
            </Button>
            <Can permission="orders.order.manage">
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => {
                  void navigate(to('orders/new'));
                }}
              >
                New order
              </Button>
            </Can>
          </>
        }
      />
      {bulkReport !== null && (
        <Alert
          type="warning"
          showIcon
          closable={{
            onClose: () => {
              setBulkReport(null);
            },
          }}
          title={bulkReport}
          style={{ marginBottom: 12 }}
        />
      )}
      {view === 'board' ? (
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          <Card size="small">
            <Flex gap={8} wrap align="center">
              {filters}
            </Flex>
          </Card>
          {orders.isError ? (
            <ApiErrorState
              error={orders.error}
              onRetry={() => {
                void orders.refetch();
              }}
            />
          ) : (
            <OrderBoardView
              orders={orders.data?.items ?? []}
              canManage={canManage}
              busyId={busyId}
              to={to}
              onTransition={(order, action) => {
                transitionOne.mutate({ order, action });
              }}
            />
          )}
        </Space>
      ) : (
        <Card>
          <NxDataTable
            tableKey="orders.list"
            columns={columns}
            rowKey={(o) => o.id}
            list={list}
            page={orders.data}
            loading={orders.isFetching}
            error={orders.error}
            onRetry={() => {
              void orders.refetch();
            }}
            searchPlaceholder="Search order number, customer or phone"
            filters={filters}
            selection={
              canManage
                ? {
                    selected: selectedIds,
                    onChange: setSelectedIds,
                    actions: (
                      <Space size={8}>
                        <Button
                          size="small"
                          loading={bulkAction.isPending}
                          onClick={() => {
                            bulkAction.mutate('confirm');
                          }}
                        >
                          Confirm
                        </Button>
                        <Button
                          size="small"
                          loading={bulkAction.isPending}
                          onClick={() => {
                            bulkAction.mutate('start');
                          }}
                        >
                          Start
                        </Button>
                        <Button
                          size="small"
                          loading={bulkAction.isPending}
                          onClick={() => {
                            bulkAction.mutate('ready');
                          }}
                        >
                          Mark ready
                        </Button>
                      </Space>
                    ),
                  }
                : undefined
            }
            empty={
              <Empty description="No bulk orders yet.">
                <Can permission="orders.order.manage">
                  <Button
                    type="primary"
                    onClick={() => {
                      void navigate(to('orders/new'));
                    }}
                  >
                    Create first order
                  </Button>
                </Can>
              </Empty>
            }
          />
        </Card>
      )}
    </>
  );
}
