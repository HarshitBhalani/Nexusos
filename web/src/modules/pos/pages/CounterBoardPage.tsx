import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { App, Button, Card, Col, Empty, Flex, Row, Skeleton, Typography } from 'antd';
import dayjs from 'dayjs';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { useMyBranches } from '@/hooks/useMyBranches';
import { billingApi, billingKeys, type CounterTicket } from '@/modules/billing/api/billingApi';
import { BranchSelect } from '@/modules/inventory/components/BranchSelect';
import { formatMoney } from '@/utils/money';
import { useState } from 'react';

const REFRESH_MS = 10_000;
const BRANCH_KEY = 'nx.pos.branch';

function Ticket({
  ticket,
  action,
  pending,
  onAction,
}: {
  ticket: CounterTicket;
  action: { to: 'ready' | 'handed_over'; label: string };
  pending: boolean;
  onAction: () => void;
}) {
  const minutes = dayjs().diff(dayjs(ticket.created_at), 'minute');
  return (
    <Card size="small" role="listitem" aria-label={`Order ${ticket.number}`}>
      <Flex justify="space-between" align="flex-start" gap={8}>
        <div>
          <Typography.Title level={4} style={{ margin: 0 }} className="nx-mono">
            {ticket.number}
          </Typography.Title>
          <Typography.Text>
            {ticket.customer_name === '' ? 'Walk-in' : ticket.customer_name}
          </Typography.Text>
          <div>
            <Typography.Text type="secondary">
              {String(ticket.items)} item{ticket.items === 1 ? '' : 's'} ·{' '}
              {formatMoney(ticket.grand_total)} ·{' '}
              {minutes < 1 ? 'just now' : `${String(minutes)} min ago`}
            </Typography.Text>
          </div>
        </div>
        <Button type="primary" loading={pending} onClick={onAction}>
          {action.label}
        </Button>
      </Flex>
    </Card>
  );
}

/** Sales sent to the counter: being prepared, then ready to collect. Refreshes every 10 s. */
export function CounterBoardPage() {
  const branches = useMyBranches();
  const [chosen, setChosen] = useState<string | null>(() => localStorage.getItem(BRANCH_KEY));
  const branchId = (branches.data ?? []).some((b) => b.id === chosen)
    ? (chosen ?? undefined)
    : branches.data?.[0]?.id;
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const board = useQuery({
    queryKey: billingKeys.counterBoard(branchId ?? ''),
    queryFn: () => billingApi.counterBoard(branchId ?? ''),
    enabled: branchId !== undefined,
    refetchInterval: REFRESH_MS,
  });
  const move = useMutation({
    mutationFn: ({ id, to }: { id: string; to: 'ready' | 'handed_over' }) =>
      billingApi.setCounterStatus(id, to),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.counterBoard(branchId ?? '') });
    },
    onError: (error) => {
      void message.error(describeFormError(error));
      void board.refetch();
    },
  });

  const column = (
    title: string,
    tickets: readonly CounterTicket[],
    action: { to: 'ready' | 'handed_over'; label: string },
  ) => (
    <Card title={`${title} (${String(tickets.length)})`}>
      {tickets.length === 0 ? (
        <Empty image={Empty.PRESENTED_IMAGE_SIMPLE} description="Nothing here." />
      ) : (
        <Flex vertical gap={8} role="list" aria-label={title}>
          {tickets.map((t) => (
            <Ticket
              key={t.invoice_id}
              ticket={t}
              action={action}
              pending={move.isPending && move.variables.id === t.invoice_id}
              onAction={() => {
                move.mutate({ id: t.invoice_id, to: action.to });
              }}
            />
          ))}
        </Flex>
      )}
    </Card>
  );

  const all = board.data ?? [];
  return (
    <>
      <NxPageHeader
        title="Counter board"
        description="Orders being prepared and ready to collect, oldest first."
        actions={
          <BranchSelect
            value={branchId}
            width={220}
            onChange={(id) => {
              localStorage.setItem(BRANCH_KEY, id);
              setChosen(id);
            }}
          />
        }
      />
      {board.isPending ? (
        <Skeleton active />
      ) : board.isError ? (
        <ApiErrorState error={board.error} onRetry={() => void board.refetch()} />
      ) : (
        <Row gutter={16}>
          <Col xs={24} md={12}>
            {column(
              'Preparing',
              all.filter((t) => t.counter_status === 'preparing'),
              { to: 'ready', label: 'Ready' },
            )}
          </Col>
          <Col xs={24} md={12}>
            {column(
              'Ready to collect',
              all.filter((t) => t.counter_status === 'ready'),
              { to: 'handed_over', label: 'Handed over' },
            )}
          </Col>
        </Row>
      )}
    </>
  );
}
