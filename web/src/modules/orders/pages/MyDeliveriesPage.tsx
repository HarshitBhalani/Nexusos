import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Empty, Flex, Input, Segmented, Space, Tag, Typography } from 'antd';
import { useState } from 'react';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { toApiError } from '@/services/api';
import { formatDate } from '@/utils/dates';
import { formatMoney } from '@/utils/money';
import {
  deliveryApi,
  deliveryKeys,
  type DeliveryStop,
  type MyDeliveryStop,
} from '../api/deliveryApi';
import { StopActionModals } from '../components/StopActionModals';
import { DELIVERY_STOP_STATUS_META } from '../model/labels';

export function MyDeliveriesPage() {
  const { message } = App.useApp();
  const qc = useQueryClient();
  const [statusFilter, setStatusFilter] = useState<string>('pending,out');
  const [q, setQ] = useState('');
  const [deliverTarget, setDeliverTarget] = useState<DeliveryStop | null>(null);
  const [failTarget, setFailTarget] = useState<DeliveryStop | null>(null);

  const params: Record<string, string> = { page_size: '50' };
  if (statusFilter !== '') params.status = statusFilter;
  if (q.trim() !== '') params.q = q.trim();

  const mine = useQuery({
    queryKey: deliveryKeys.mine(params),
    queryFn: () => deliveryApi.myDeliveries(params),
    placeholderData: keepPreviousData,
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

  const items: MyDeliveryStop[] = mine.data?.items ?? [];

  return (
    <>
      <NxPageHeader
        title="My deliveries"
        description="Stops assigned to your driver profile: mark out, capture proof/signature & COD, or record returns."
      />

      <Card size="small" style={{ marginBottom: 16 }}>
        <Flex gap={8} wrap align="center">
          <Segmented
            value={statusFilter}
            options={[
              { label: 'Active', value: 'pending,out' },
              { label: 'Delivered', value: 'delivered' },
              { label: 'Failed', value: 'failed' },
              { label: 'All', value: '' },
            ]}
            onChange={(v) => {
              setStatusFilter(v);
            }}
          />
          <Input.Search
            allowClear
            placeholder="Search dispatch, customer or run"
            style={{ maxWidth: 280 }}
            onSearch={setQ}
          />
        </Flex>
      </Card>

      {mine.isError ? (
        <ApiErrorState
          error={mine.error}
          onRetry={() => {
            void mine.refetch();
          }}
        />
      ) : items.length === 0 && !mine.isFetching ? (
        <Card>
          <Empty description="No delivery stops assigned in this filter." />
        </Card>
      ) : (
        <Space orientation="vertical" style={{ width: '100%' }} size={12}>
          {items.map((item) => {
            const st = item.stop;
            const meta = DELIVERY_STOP_STATUS_META[st.status];
            return (
              <Card
                key={st.id}
                size="small"
                title={
                  <Flex justify="space-between" align="center" wrap gap={8}>
                    <span>
                      <strong>#{st.sequence}</strong> ·{' '}
                      <span className="nx-mono">{st.dispatch_number}</span> · {st.customer.name}
                    </span>
                    <NxStatusBadge label={meta.label} tone={meta.tone} />
                  </Flex>
                }
              >
                <Typography.Text type="secondary" style={{ fontSize: 12 }}>
                  Run <span className="nx-mono">{item.run_number}</span> (
                  {formatDate(item.run_date)}) · {item.branch.name}
                </Typography.Text>
                {st.ship_to !== null && (
                  <div style={{ marginTop: 4 }}>
                    {[st.ship_to.line1, st.ship_to.line2, st.ship_to.city, st.ship_to.postal_code]
                      .filter((x) => x !== '')
                      .join(', ')}
                  </div>
                )}
                {(st.lines?.length ?? 0) > 0 && (
                  <div style={{ marginTop: 6 }}>
                    {(st.lines ?? []).map((l) => (
                      <Tag key={l.id}>
                        {l.name}: {l.qty} {l.unit.code}
                      </Tag>
                    ))}
                  </div>
                )}
                <Flex justify="space-between" align="center" wrap gap={8} style={{ marginTop: 10 }}>
                  <div>
                    <strong>COD expected: {formatMoney(st.cod_expected)}</strong>
                    {Number(st.cod_collected) > 0 && (
                      <span style={{ marginLeft: 12 }}>
                        Collected: {formatMoney(st.cod_collected)}
                      </span>
                    )}
                  </div>
                  {(st.status === 'pending' || st.status === 'out') && (
                    <Space size={8}>
                      {st.status === 'pending' && (
                        <Button
                          size="small"
                          loading={outMutation.isPending}
                          onClick={() => {
                            outMutation.mutate(st);
                          }}
                        >
                          Mark out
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
                  )}
                </Flex>
              </Card>
            );
          })}
        </Space>
      )}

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
