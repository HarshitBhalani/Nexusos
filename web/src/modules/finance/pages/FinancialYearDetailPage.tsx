import {
  CheckCircleOutlined,
  EditOutlined,
  LockOutlined,
  PlusOutlined,
  UnlockOutlined,
} from '@ant-design/icons';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Col,
  Empty,
  Row,
  Skeleton,
  Space,
  Statistic,
  Table,
  Tabs,
  Typography,
} from 'antd';
import type { ColumnsType } from 'antd/es/table';
import { useState } from 'react';
import { useParams } from 'react-router';
import { NxMoney } from '@/components/common/NxMoney';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { ApiErrorState } from '@/components/feedback/ApiErrorState';
import { describeFormError } from '@/components/forms/formErrors';
import { usePermission } from '@/hooks/usePermission';
import { toApiError } from '@/services/api';
import { formatDate, formatDateTime } from '@/utils/dates';
import {
  FINANCE_PERM,
  financeApi,
  financeKeys,
  type AccountingPeriod,
  type CustomerClosingBalance,
} from '../api/financeApi';
import { PeriodActionModal, RenameFYModal, ReopenFYModal } from '../components/FinancialYearModals';

const FY_STATUS_TONE = {
  open: { label: 'Open', tone: 'info' },
  closing: { label: 'Closing', tone: 'warning' },
  closed: { label: 'Closed', tone: 'success' },
} as const;

export function FinancialYearDetailPage() {
  const { fyId = '' } = useParams();
  const { message, modal } = App.useApp();
  const queryClient = useQueryClient();

  const canLock = usePermission(FINANCE_PERM.lock);
  const canReopen = usePermission(FINANCE_PERM.reopen);
  const canClose = usePermission(FINANCE_PERM.close);

  const [renameOpen, setRenameOpen] = useState(false);
  const [reopenOpen, setReopenOpen] = useState(false);
  const [periodModal, setPeriodModal] = useState<{
    period: AccountingPeriod;
    action: 'lock' | 'reopen';
  } | null>(null);

  const detail = useQuery({
    queryKey: financeKeys.financialYear(fyId),
    queryFn: () => financeApi.financialYear(fyId),
    enabled: fyId !== '',
    refetchInterval: (q) => (q.state.data?.status === 'closing' ? 2000 : false),
  });

  const closingReport = useQuery({
    queryKey: financeKeys.closingReport(fyId),
    queryFn: () => financeApi.closingReport(fyId),
    enabled: fyId !== '' && detail.data !== undefined,
  });

  const generatePeriods = useMutation({
    mutationFn: () => financeApi.generatePeriods(fyId),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fyId) });
      void message.success('Accounting periods generated.');
    },
    onError: (err) => {
      void message.error(describeFormError(err));
    },
  });

  const closeFY = useMutation({
    mutationFn: (version: number) => financeApi.closeFinancialYear(fyId, version),
    onSuccess: async (closing) => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fyId) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.closingReport(fyId) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.fyLists }),
      ]);
      void message.success(
        closing.status === 'completed'
          ? 'Financial year closed.'
          : 'Financial year closing queued.',
      );
    },
    onError: (err) => {
      if (toApiError(err).code === 'VERSION_CONFLICT') {
        void queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fyId) });
      }
      void message.error(describeFormError(err));
    },
  });

  if (detail.isPending) {
    return <Skeleton active paragraph={{ rows: 8 }} />;
  }
  if (detail.isError) {
    return <ApiErrorState error={detail.error} onRetry={() => void detail.refetch()} />;
  }

  const fy = detail.data;
  const statusMeta = FY_STATUS_TONE[fy.status];
  const report = closingReport.data;
  const draftCount = report?.summary.draft_invoice_count ?? 0;

  const periodColumns: ColumnsType<AccountingPeriod> = [
    { title: '#', dataIndex: 'period_no', width: 56 },
    { title: 'Period', dataIndex: 'name' },
    {
      title: 'Dates',
      render: (_val, p) => `${formatDate(p.start_date)} – ${formatDate(p.end_date)}`,
    },
    {
      title: 'Status',
      render: (_val, p) => (
        <NxStatusBadge
          label={p.status === 'locked' ? 'Locked' : 'Open'}
          tone={p.status === 'locked' ? 'success' : 'info'}
        />
      ),
    },
    {
      title: 'Audit trail',
      render: (_val, p) => {
        if (p.status === 'locked' && p.locked_at !== null) {
          return (
            <Typography.Text type="secondary">
              Locked {formatDateTime(p.locked_at)}
              {p.locked_by === null ? '' : ` by ${p.locked_by.name}`}
              {p.lock_reason === '' ? '' : ` · "${p.lock_reason}"`}
            </Typography.Text>
          );
        }
        if (p.reopened_at !== null) {
          return (
            <Typography.Text type="secondary">
              Reopened {formatDateTime(p.reopened_at)}
              {p.reopened_by === null ? '' : ` by ${p.reopened_by.name}`}
              {p.reopen_reason === '' ? '' : ` · "${p.reopen_reason}"`}
            </Typography.Text>
          );
        }
        return '—';
      },
    },
    {
      title: 'Action',
      align: 'right',
      render: (_val, p) => {
        if (fy.status !== 'open') {
          return null;
        }
        if (p.status === 'open' && canLock) {
          return (
            <Button
              size="small"
              icon={<LockOutlined />}
              onClick={() => {
                setPeriodModal({ period: p, action: 'lock' });
              }}
            >
              Lock
            </Button>
          );
        }
        if (p.status === 'locked' && canReopen) {
          return (
            <Button
              size="small"
              icon={<UnlockOutlined />}
              onClick={() => {
                setPeriodModal({ period: p, action: 'reopen' });
              }}
            >
              Reopen
            </Button>
          );
        }
        return null;
      },
    },
  ];

  const balanceColumns: ColumnsType<CustomerClosingBalance> = [
    { title: 'Customer', dataIndex: 'customer_name' },
    {
      title: 'Closing balance',
      align: 'right',
      render: (_val, b) => <NxMoney value={b.closing_balance} />,
    },
  ];

  const handleCloseClick = () => {
    modal.confirm({
      title: `Close ${fy.name}?`,
      content: (
        <Space orientation="vertical" size={8}>
          <Typography.Text>
            All accounting periods must be locked and there must be no draft invoices dated in this
            financial year. Closing writes the carry-forward AR snapshot and provisions the next
            financial year automatically.
          </Typography.Text>
          {fy.open_periods > 0 && (
            <Alert
              type="warning"
              showIcon
              title={`${String(fy.open_periods)} period(s) are still open. Lock them first.`}
            />
          )}
          {draftCount > 0 && (
            <Alert
              type="warning"
              showIcon
              title={`${String(draftCount)} draft invoice(s) exist in this financial year. Finalise or discard them first.`}
            />
          )}
        </Space>
      ),
      okText: 'Close financial year',
      okButtonProps: {
        danger: true,
        disabled: fy.open_periods > 0 || draftCount > 0,
      },
      onOk: () => closeFY.mutateAsync(fy.version),
    });
  };

  return (
    <>
      <NxPageHeader
        title={
          <Space size={8}>
            <span>{fy.name}</span>
            <NxStatusBadge label={statusMeta.label} tone={statusMeta.tone} />
          </Space>
        }
        description={`${formatDate(fy.start_date)} – ${formatDate(fy.end_date)} · ${String(fy.locked_periods)} locked / ${String(fy.open_periods)} open period(s)`}
        actions={
          <Space wrap>
            {fy.status === 'open' && canLock && (
              <Button
                icon={<EditOutlined />}
                onClick={() => {
                  setRenameOpen(true);
                }}
              >
                Rename
              </Button>
            )}
            {fy.status === 'open' && fy.periods.length === 0 && canLock && (
              <Button
                icon={<PlusOutlined />}
                loading={generatePeriods.isPending}
                onClick={() => {
                  generatePeriods.mutate();
                }}
              >
                Generate periods
              </Button>
            )}
            {fy.status === 'open' && canClose && (
              <Button
                type="primary"
                icon={<CheckCircleOutlined />}
                loading={closeFY.isPending}
                onClick={handleCloseClick}
              >
                Close financial year
              </Button>
            )}
            {fy.status === 'closed' && canReopen && (
              <Button
                icon={<UnlockOutlined />}
                onClick={() => {
                  setReopenOpen(true);
                }}
              >
                Reopen financial year
              </Button>
            )}
          </Space>
        }
      />

      {fy.status === 'closing' && (
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          title="Financial year closing is running in the background. This page refreshes automatically."
        />
      )}

      {fy.latest_closing?.status === 'failed' && fy.latest_closing.error !== undefined && (
        <Alert
          type="error"
          showIcon
          style={{ marginBottom: 16 }}
          title={`Last closing attempt failed: ${fy.latest_closing.error}`}
        />
      )}

      <Tabs
        defaultActiveKey="periods"
        items={[
          {
            key: 'periods',
            label: `Accounting periods (${String(fy.periods.length)})`,
            children: (
              <Card>
                <Table<AccountingPeriod>
                  rowKey={(p) => p.id}
                  columns={periodColumns}
                  dataSource={fy.periods}
                  pagination={false}
                  locale={{
                    emptyText: <Empty description="No accounting periods generated yet." />,
                  }}
                />
              </Card>
            ),
          },
          {
            key: 'closing',
            label: 'Closing summary & carry-forward AR',
            children: closingReport.isPending ? (
              <Skeleton active paragraph={{ rows: 6 }} />
            ) : closingReport.isError ? (
              <ApiErrorState
                error={closingReport.error}
                onRetry={() => void closingReport.refetch()}
              />
            ) : report === undefined ? null : (
              <Space orientation="vertical" size={16} style={{ width: '100%' }}>
                {report.is_preview && (
                  <Alert
                    type="info"
                    showIcon
                    title="Live preview — this financial year is still open. Numbers will lock into a closing snapshot when closed."
                  />
                )}
                {report.summary.draft_invoice_count > 0 && (
                  <Alert
                    type="warning"
                    showIcon
                    title={`${String(report.summary.draft_invoice_count)} draft invoice(s) are dated in this year and must be finalised or discarded before closing.`}
                  />
                )}
                <Card>
                  <Row gutter={[16, 16]}>
                    <Col xs={12} md={6}>
                      <Statistic title="Finalised invoices" value={report.summary.invoice_count} />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Taxable sales"
                        valueRender={() => <NxMoney value={report.summary.taxable_sales} />}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Tax collected"
                        valueRender={() => <NxMoney value={report.summary.tax_collected} />}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Credit notes"
                        valueRender={() => <NxMoney value={report.summary.credit_notes_total} />}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Receipts"
                        valueRender={() => <NxMoney value={report.summary.receipts_total} />}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Refunds"
                        valueRender={() => <NxMoney value={report.summary.refunds_total} />}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Carry-forward accounts"
                        value={report.summary.carry_forward_count}
                      />
                    </Col>
                    <Col xs={12} md={6}>
                      <Statistic
                        title="Total receivables"
                        valueRender={() => <NxMoney value={report.summary.total_receivables} />}
                      />
                    </Col>
                  </Row>
                </Card>

                <Card title="Customer closing balances">
                  <Table<CustomerClosingBalance>
                    rowKey={(b) => b.customer_id}
                    columns={balanceColumns}
                    dataSource={report.summary.balances}
                    pagination={{ pageSize: 25 }}
                    locale={{
                      emptyText: <Empty description="All customer balances are zero." />,
                    }}
                  />
                </Card>
              </Space>
            ),
          },
        ]}
      />

      {renameOpen && (
        <RenameFYModal
          fy={fy}
          onClose={() => {
            setRenameOpen(false);
          }}
        />
      )}
      {reopenOpen && (
        <ReopenFYModal
          fy={fy}
          onClose={() => {
            setReopenOpen(false);
          }}
        />
      )}
      {periodModal !== null && (
        <PeriodActionModal
          period={periodModal.period}
          action={periodModal.action}
          onClose={() => {
            setPeriodModal(null);
          }}
        />
      )}
    </>
  );
}
