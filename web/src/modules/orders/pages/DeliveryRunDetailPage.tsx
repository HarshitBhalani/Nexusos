import { PrinterOutlined, PlusOutlined } from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  App,
  Button,
  Card,
  Descriptions,
  Form,
  Modal,
  Select,
  Space,
  Statistic,
  Row,
  Col,
  Table,
  Typography,
} from 'antd';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FullPageLoader } from '@/components/feedback/FullPageLoader';
import { usePermission } from '@/hooks/usePermission';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { toApiError } from '@/services/api';
import { formatDate } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import { deliveryApi, deliveryKeys, type DeliveryStop } from '../api/deliveryApi';
import { dispatchesApi, dispatchesKeys } from '../api/dispatchesApi';
import { StopActionModals } from '../components/StopActionModals';
import { DELIVERY_RUN_STATUS_META, DELIVERY_STOP_STATUS_META } from '../model/labels';

export function DeliveryRunDetailPage() {
  const { runId = '' } = useParams<{ runId: string }>();
  const { message } = App.useApp();
  const navigate = useNavigate();
  const to = useWorkspacePath();
  const qc = useQueryClient();
  const canManage = usePermission('orders.delivery.manage');

  const [showSheet, setShowSheet] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [deliverTarget, setDeliverTarget] = useState<DeliveryStop | null>(null);
  const [failTarget, setFailTarget] = useState<DeliveryStop | null>(null);
  const [addForm] = Form.useForm<{ dispatch_ids: string[] }>();

  const runQuery = useQuery({
    queryKey: deliveryKeys.run(runId),
    queryFn: () => deliveryApi.deliveryRun(runId),
    enabled: runId !== '',
  });
  const sheetQuery = useQuery({
    queryKey: deliveryKeys.sheet(runId),
    queryFn: () => deliveryApi.dailySheet(runId),
    enabled: showSheet && runId !== '',
  });
  const candidateDispatches = useQuery({
    queryKey: dispatchesKeys.list({
      branch_id: runQuery.data?.branch.id ?? '',
      supply_status: 'in_transit,delivery_failed',
      page_size: '100',
    }),
    queryFn: () =>
      dispatchesApi.dispatches({
        branch_id: runQuery.data?.branch.id ?? '',
        supply_status: 'in_transit,delivery_failed',
        page_size: '100',
      }),
    enabled: addOpen && runQuery.data !== undefined,
  });

  const outMutation = useMutation({
    mutationFn: (st: DeliveryStop) => deliveryApi.startStop(st.id, st.version),
    onSuccess: async () => {
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      void message.success('Stop marked out for delivery.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  const addStopsMutation = useMutation({
    mutationFn: async () => {
      const run = runQuery.data;
      if (run === undefined) throw new Error('Run missing');
      const vals = await addForm.validateFields();
      return deliveryApi.addRunStops(run.id, {
        version: run.version,
        stops: vals.dispatch_ids.map((dispatch_id) => ({ dispatch_id })),
      });
    },
    onSuccess: async () => {
      setAddOpen(false);
      addForm.resetFields();
      await qc.invalidateQueries({ queryKey: deliveryKeys.all });
      void message.success('Stops added to run.');
    },
    onError: (err) => {
      void message.error(toApiError(err).message);
    },
  });

  if (runQuery.isPending) {
    return <FullPageLoader label="Loading delivery run" />;
  }
  if (runQuery.isError) {
    return (
      <ApiErrorState
        error={runQuery.error}
        onRetry={() => {
          void runQuery.refetch();
        }}
      />
    );
  }

  const run = runQuery.data;
  const runMeta = DELIVERY_RUN_STATUS_META[run.status];
  const assignedIds = new Set((run.stops ?? []).map((s) => s.dispatch_id));

  return (
    <>
      <NxPageHeader
        title={run.number}
        description={`${formatDate(run.run_date)} · ${run.branch.name} · ${run.driver.name}`}
        extra={<NxStatusBadge label={runMeta.label} tone={runMeta.tone} />}
        actions={
          <Space wrap>
            <Button
              onClick={() => {
                void navigate(to('delivery-runs'));
              }}
            >
              All runs
            </Button>
            <Button
              icon={<PrinterOutlined />}
              onClick={() => {
                setShowSheet((v) => !v);
              }}
            >
              {showSheet ? 'Hide daily sheet' : 'Daily sheet'}
            </Button>
            {canManage && (run.status === 'planned' || run.status === 'in_progress') && (
              <Button
                type="primary"
                icon={<PlusOutlined />}
                onClick={() => {
                  setAddOpen(true);
                }}
              >
                Add stops
              </Button>
            )}
          </Space>
        }
      />

      {showSheet && sheetQuery.data !== undefined && (
        <Card
          title="Daily delivery sheet"
          style={{ marginBottom: 16 }}
          extra={
            <Button
              size="small"
              icon={<PrinterOutlined />}
              onClick={() => {
                window.print();
              }}
            >
              Print
            </Button>
          }
        >
          <Row gutter={16} style={{ marginBottom: 16 }}>
            <Col span={6}>
              <Statistic title="Total stops" value={sheetQuery.data.summary.total_stops} />
            </Col>
            <Col span={6}>
              <Statistic title="Delivered" value={sheetQuery.data.summary.delivered_stops} />
            </Col>
            <Col span={6}>
              <Statistic
                title="COD expected"
                value={formatMoney(sheetQuery.data.summary.total_cod_expected)}
              />
            </Col>
            <Col span={6}>
              <Statistic
                title="COD collected"
                value={formatMoney(sheetQuery.data.summary.total_cod_collected)}
              />
            </Col>
          </Row>
          <Table
            size="small"
            pagination={false}
            rowKey={(i) => i.variant_id}
            dataSource={sheetQuery.data.summary.item_totals}
            columns={[
              { title: 'Item', dataIndex: 'name', key: 'name' },
              { title: 'SKU', dataIndex: 'sku', key: 'sku', className: 'nx-mono' },
              { title: 'Loaded qty', dataIndex: 'total_qty', key: 'total', align: 'right' },
              { title: 'Delivered', dataIndex: 'delivered_qty', key: 'deliv', align: 'right' },
              { title: 'Returned', dataIndex: 'returned_qty', key: 'ret', align: 'right' },
              { title: 'Damaged', dataIndex: 'damaged_qty', key: 'dmg', align: 'right' },
            ]}
          />
        </Card>
      )}

      <Card title="Run details" style={{ marginBottom: 16 }}>
        <Descriptions size="small" column={{ xs: 1, sm: 3 }} bordered>
          <Descriptions.Item label="Driver">{run.driver.name}</Descriptions.Item>
          <Descriptions.Item label="Phone">{run.driver.phone}</Descriptions.Item>
          <Descriptions.Item label="Vehicle">{run.driver.vehicle_number || '—'}</Descriptions.Item>
          <Descriptions.Item label="Stops">
            {run.delivered_count} delivered · {run.failed_count} failed · {run.stop_count} total
          </Descriptions.Item>
          <Descriptions.Item label="Notes" span={2}>
            {run.notes || '—'}
          </Descriptions.Item>
        </Descriptions>
      </Card>

      <Card title="Stops">
        <Table<DeliveryStop>
          dataSource={run.stops ?? []}
          rowKey={(st) => st.id}
          pagination={false}
          size="small"
          columns={[
            {
              title: '#',
              key: 'seq',
              width: 50,
              render: (_v: unknown, st: DeliveryStop) => st.sequence,
            },
            {
              title: 'Dispatch / Orders',
              key: 'dispatch',
              render: (_v: unknown, st: DeliveryStop) => (
                <div>
                  <Link to={to(`dispatches/${st.dispatch_id}`)} className="nx-mono">
                    {st.dispatch_number}
                  </Link>
                  {st.order_numbers.length > 0 && (
                    <div style={{ fontSize: 11 }}>{st.order_numbers.join(', ')}</div>
                  )}
                </div>
              ),
            },
            {
              title: 'Customer & address',
              key: 'customer',
              render: (_v: unknown, st: DeliveryStop) => (
                <div>
                  <strong>{st.customer.name}</strong>
                  {st.ship_to !== null && (
                    <Typography.Text type="secondary" style={{ display: 'block', fontSize: 12 }}>
                      {st.ship_to.line1}, {st.ship_to.city}
                    </Typography.Text>
                  )}
                </div>
              ),
            },
            {
              title: 'COD (exp / col)',
              key: 'cod',
              align: 'right',
              render: (_v: unknown, st: DeliveryStop) =>
                `${formatMoney(st.cod_expected)} / ${formatMoney(st.cod_collected)}`,
            },
            {
              title: 'Status',
              key: 'status',
              render: (_v: unknown, st: DeliveryStop) => {
                const m = DELIVERY_STOP_STATUS_META[st.status];
                return (
                  <div>
                    <NxStatusBadge label={m.label} tone={m.tone} />
                    {st.failure_reason !== '' && (
                      <div style={{ fontSize: 11 }}>{st.failure_reason}</div>
                    )}
                  </div>
                );
              },
            },
            {
              title: '',
              key: 'actions',
              render: (_v: unknown, st: DeliveryStop) => {
                if (!canManage || (st.status !== 'pending' && st.status !== 'out')) {
                  return null;
                }
                return (
                  <Space size={4}>
                    {st.status === 'pending' && (
                      <Button
                        size="small"
                        loading={outMutation.isPending}
                        onClick={() => {
                          outMutation.mutate(st);
                        }}
                      >
                        Out
                      </Button>
                    )}
                    <Button
                      size="small"
                      type="primary"
                      onClick={() => {
                        setDeliverTarget(st);
                      }}
                    >
                      Deliver
                    </Button>
                    <Button
                      size="small"
                      danger
                      onClick={() => {
                        setFailTarget(st);
                      }}
                    >
                      Fail
                    </Button>
                  </Space>
                );
              },
            },
          ]}
        />
      </Card>

      <Modal
        title="Add stops to delivery run"
        open={addOpen}
        onCancel={() => {
          setAddOpen(false);
        }}
        onOk={() => {
          addStopsMutation.mutate();
        }}
        confirmLoading={addStopsMutation.isPending}
      >
        <Form form={addForm} layout="vertical">
          <Form.Item
            label="Dispatches"
            name="dispatch_ids"
            rules={[{ required: true, message: 'Select at least one dispatch.' }]}
          >
            <Select
              mode="multiple"
              options={(candidateDispatches.data?.items ?? [])
                .filter((d) => !assignedIds.has(d.id))
                .map((d) => ({ value: d.id, label: `${d.number} · ${d.customer.name}` }))}
            />
          </Form.Item>
        </Form>
      </Modal>

      <StopActionModals
        deliverStop={deliverTarget}
        failStop={failTarget}
        onClose={() => {
          setDeliverTarget(null);
          setFailTarget(null);
        }}
      />
    </>
  );
}
