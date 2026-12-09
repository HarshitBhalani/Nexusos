import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { Button, Card, Descriptions, Drawer, Empty, Flex, Skeleton, Typography } from 'antd';
import { Link, useSearchParams } from 'react-router';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { FilterSelect } from '@/components/tables/NxFilterBar';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { useWorkspacePath } from '@/hooks/useWorkspaceParams';
import { SessionSummary } from '@/modules/pos/components/TillSession';
import { formatDateTime } from '@/utils/dates';
import { isNegative, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { billingApi, billingKeys, type PosSession } from '../api/billingApi';
import { BranchFilter } from '../components/filters';

const SESSION_LIST: ListSpec = {
  filters: ['branch_id', 'status'],
  defaultSort: '-opened_at',
};

/** Over, short or exact: how the counted cash compared with what was expected. */
export function Difference({ value }: { value: string | null }) {
  if (value === null) {
    return <>—</>;
  }
  if (isZero(value)) {
    return <Typography.Text type="success">Exact</Typography.Text>;
  }
  return isNegative(value) ? (
    <Typography.Text type="danger">Short {formatMoney(value.slice(1))}</Typography.Text>
  ) : (
    <Typography.Text type="warning">Over {formatMoney(value)}</Typography.Text>
  );
}

function SessionDrawer({ sessionId, onClose }: { sessionId: string; onClose: () => void }) {
  const to = useWorkspacePath();
  const session = useQuery({
    queryKey: billingKeys.session(sessionId),
    queryFn: () => billingApi.session(sessionId),
  });
  const s = session.data;
  return (
    <Drawer
      open
      size={480}
      title={s === undefined ? 'Till session' : `Till session · ${s.branch.name}`}
      onClose={onClose}
    >
      {session.isPending ? (
        <Skeleton active />
      ) : session.isError ? (
        <ApiErrorState error={session.error} onRetry={() => void session.refetch()} compact />
      ) : (
        <Flex vertical gap={16}>
          <SessionSummary session={session.data} />
          {session.data.status === 'closed' ? (
            <Descriptions column={1} size="small" bordered>
              <Descriptions.Item label="Closed">
                {session.data.closed_by?.name ?? '—'}, {formatDateTime(session.data.closed_at)}
              </Descriptions.Item>
              <Descriptions.Item label="Cash counted">
                {formatMoney(session.data.counted_cash)}
              </Descriptions.Item>
              <Descriptions.Item label="Difference">
                <Difference value={session.data.cash_difference} />
              </Descriptions.Item>
              <Descriptions.Item label="Closing note">
                {session.data.closing_note === '' ? '—' : session.data.closing_note}
              </Descriptions.Item>
            </Descriptions>
          ) : (
            <Typography.Text type="secondary">
              Still open. The cashier closes it from the till.
            </Typography.Text>
          )}
          <Link to={`${to('billing/invoices')}?pos_session_id=${encodeURIComponent(sessionId)}`}>
            See the sales in this session
          </Link>
        </Flex>
      )}
    </Drawer>
  );
}

export function TillSessionsPage() {
  const list = useListState(SESSION_LIST);
  const [search, setSearch] = useSearchParams();
  const openId = search.get('session');
  const setOpen = (id: string | null) => {
    setSearch((prev) => {
      const next = new URLSearchParams(prev);
      if (id === null) {
        next.delete('session');
      } else {
        next.set('session', id);
      }
      return next;
    });
  };
  const sessions = useQuery({
    queryKey: billingKeys.sessions(list.apiParams),
    queryFn: () => billingApi.sessions(list.apiParams),
    placeholderData: keepPreviousData,
  });

  const columns: NxColumn<PosSession>[] = [
    {
      key: 'opened_at',
      title: 'Opened',
      sortKey: 'opened_at',
      hideable: false,
      render: (s) => (
        <Button
          type="link"
          size="small"
          onClick={() => {
            setOpen(s.id);
          }}
        >
          {formatDateTime(s.opened_at)}
        </Button>
      ),
    },
    { key: 'branch', title: 'Branch', render: (s) => s.branch.name },
    { key: 'opened_by', title: 'Cashier', render: (s) => s.opened_by.name },
    {
      key: 'status',
      title: 'Status',
      render: (s) =>
        s.status === 'open' ? (
          <NxStatusBadge label="Open" tone="info" />
        ) : (
          <NxStatusBadge label="Closed" tone="neutral" />
        ),
    },
    {
      key: 'closed_at',
      title: 'Closed',
      sortKey: 'closed_at',
      render: (s) => formatDateTime(s.closed_at),
    },
    {
      key: 'expected',
      title: 'Cash expected',
      align: 'right',
      render: (s) => formatMoney(s.expected_cash),
    },
    {
      key: 'counted',
      title: 'Counted',
      align: 'right',
      render: (s) => formatMoney(s.counted_cash),
    },
    {
      key: 'difference',
      title: 'Difference',
      align: 'right',
      render: (s) => <Difference value={s.cash_difference} />,
    },
  ];

  return (
    <>
      <NxPageHeader
        title="Till sessions"
        description="Each opening and closing of a till, with the cash count at close."
      />
      <Card>
        <NxDataTable<PosSession>
          tableKey="billing.till-sessions"
          columns={columns}
          rowKey={(s) => s.id}
          list={list}
          page={sessions.data}
          loading={sessions.isFetching}
          error={sessions.error}
          onRetry={() => {
            void sessions.refetch();
          }}
          searchable={false}
          empty={<Empty description="No till sessions yet." />}
          filters={
            <>
              <BranchFilter list={list} />
              <FilterSelect
                list={list}
                name="status"
                label="Status"
                options={[
                  { value: 'open', label: 'Open' },
                  { value: 'closed', label: 'Closed' },
                ]}
                width={140}
              />
            </>
          }
        />
      </Card>
      {openId !== null && (
        <SessionDrawer
          sessionId={openId}
          onClose={() => {
            setOpen(null);
          }}
        />
      )}
    </>
  );
}
