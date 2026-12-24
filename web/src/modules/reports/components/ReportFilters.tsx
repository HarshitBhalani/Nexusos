import { DownloadOutlined } from '@ant-design/icons';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Alert, App, Button, Checkbox, Form, Modal, Radio, Space, Typography } from 'antd';
import { useState } from 'react';
import type { ListController } from '@/components/tables/useListState';
import { FilterSelect, NxFilterBar } from '@/components/tables/NxFilterBar';
import { describeFormError } from '@/components/forms/formErrors';
import { billingApi, billingKeys } from '@/modules/billing/api/billingApi';
import { BranchFilter, DateRangeFilter } from '@/modules/billing/components/filters';
import { customerKeys, customersApi } from '@/modules/customers/api/customersApi';
import {
  dataioApi,
  exportRunning,
  type ExportFormat,
  type ExportJob,
} from '@/modules/dataio/api/dataioApi';
import { ExportStatusBadge } from '@/modules/dataio/components/JobStatus';
import { CustomerPicker, type ChosenCustomer } from '@/modules/pos/components/CustomerPicker';
import { apiUrl } from '@/services/api';
import { reportsApi, type FilterSpec } from '../api/reportsApi';

const ENUM_OPTIONS: Readonly<Record<string, ReadonlyArray<{ value: string; label: string }>>> = {
  channel: [
    { value: 'retail', label: 'Retail' },
    { value: 'bulk', label: 'Bulk' },
  ],
  doc_kind: [
    { value: 'tax_invoice', label: 'Tax invoice' },
    { value: 'bill_of_supply', label: 'Bill of supply' },
  ],
  supply_status: [
    { value: 'not_supplied', label: 'Not supplied' },
    { value: 'in_transit', label: 'In transit' },
    { value: 'partially_supplied', label: 'Partially supplied' },
    { value: 'supplied', label: 'Supplied' },
    { value: 'delivery_failed', label: 'Delivery failed' },
    { value: 'uncertain', label: 'Uncertain' },
  ],
};

function statusOptionsFor(reportKey: string): ReadonlyArray<{ value: string; label: string }> {
  if (reportKey === 'stock_movement_register') {
    return [
      { value: 'opening', label: 'Opening' },
      { value: 'sale', label: 'Sale' },
      { value: 'sale_return', label: 'Sale return' },
      { value: 'dispatch', label: 'Dispatch' },
      { value: 'delivery', label: 'Delivery' },
      { value: 'handover', label: 'Handover' },
      { value: 'adjustment', label: 'Adjustment' },
      { value: 'transfer_out', label: 'Transfer out' },
      { value: 'transfer_in', label: 'Transfer in' },
      { value: 'damage', label: 'Damage' },
      { value: 'production_in', label: 'Production in' },
      { value: 'production_out', label: 'Production out' },
    ];
  }
  if (reportKey === 'delivery_register') {
    return [
      { value: 'pending', label: 'Pending' },
      { value: 'out', label: 'Out for delivery' },
      { value: 'delivered', label: 'Delivered' },
      { value: 'failed', label: 'Failed' },
      { value: 'returned', label: 'Returned' },
    ];
  }
  if (reportKey === 'collections_register') {
    return [
      { value: 'recorded', label: 'Recorded' },
      { value: 'reconciled', label: 'Reconciled' },
      { value: 'cancelled', label: 'Cancelled' },
    ];
  }
  return [
    { value: 'draft', label: 'Draft' },
    { value: 'confirmed', label: 'Confirmed' },
    { value: 'in_progress', label: 'In progress' },
    { value: 'ready', label: 'Ready' },
    { value: 'completed', label: 'Completed' },
    { value: 'cancelled', label: 'Cancelled' },
  ];
}

function GroupFilter({ list }: { list: ListController }) {
  const groups = useQuery({
    queryKey: customerKeys.groups(false),
    queryFn: () => customersApi.groups(false),
    staleTime: 60_000,
  });
  return (
    <FilterSelect
      list={list}
      name="group_id"
      label="Customer group"
      loading={groups.isPending}
      options={(groups.data ?? []).map((g) => ({ value: g.id, label: g.name }))}
    />
  );
}

function PaymentModeFilter({ list }: { list: ListController }) {
  const modes = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: billingApi.paymentModes,
    staleTime: 60_000,
  });
  return (
    <FilterSelect
      list={list}
      name="payment_mode_id"
      label="Payment mode"
      loading={modes.isPending}
      options={(modes.data ?? []).map((m) => ({ value: m.id, label: m.name }))}
    />
  );
}

export function ReportFilterBar({
  reportKey,
  filters,
  list,
}: {
  reportKey: string;
  filters: readonly FilterSpec[];
  list: ListController;
}) {
  const [chosenCustomer, setChosenCustomer] = useState<ChosenCustomer | null>(null);

  const hasDateRange = filters.some((f) => f.key === 'from' || f.key === 'to');

  return (
    <NxFilterBar list={list}>
      {filters.some((f) => f.type === 'branch') && <BranchFilter list={list} />}
      {hasDateRange && <DateRangeFilter list={list} label="Report dates" />}
      {filters.some((f) => f.type === 'customer') && (
        <div style={{ minWidth: 220 }}>
          <CustomerPicker
            placeholder="All customers (type to search)"
            value={list.state.filters.customer_id === undefined ? null : chosenCustomer}
            onChange={(c) => {
              setChosenCustomer(c);
              list.update({ filters: { customer_id: c?.id ?? '' } });
            }}
          />
        </div>
      )}
      {filters.some((f) => f.type === 'group') && <GroupFilter list={list} />}
      {filters.some((f) => f.type === 'payment_mode') && <PaymentModeFilter list={list} />}
      {filters
        .filter((f) => f.type === 'enum')
        .map((f) => {
          const opts =
            f.key === 'status' ? statusOptionsFor(reportKey) : (ENUM_OPTIONS[f.key] ?? []);
          return (
            <FilterSelect
              key={f.key}
              list={list}
              name={f.key}
              label={f.label}
              options={[...opts]}
            />
          );
        })}
      {filters
        .filter((f) => f.type === 'boolean')
        .map((f) => (
          <Checkbox
            key={f.key}
            checked={list.state.filters[f.key] === 'true'}
            onChange={(e) => {
              list.update({ filters: { [f.key]: e.target.checked ? 'true' : '' } });
            }}
          >
            {f.label}
          </Checkbox>
        ))}
    </NxFilterBar>
  );
}

export function ReportExportModal({
  reportKey,
  reportName,
  params,
  onClose,
}: {
  reportKey: string;
  reportName: string;
  params: Record<string, string>;
  onClose: () => void;
}) {
  const { message } = App.useApp();
  const [format, setFormat] = useState<ExportFormat>('xlsx');
  const [createdJobId, setCreatedJobId] = useState<string | null>(null);

  const exportParams: Record<string, string> = {};
  for (const [k, v] of Object.entries(params)) {
    if (k !== 'page' && k !== 'page_size' && k !== 'sort' && v !== '') {
      exportParams[k] = v;
    }
  }

  const startExport = useMutation({
    mutationFn: (fmt: ExportFormat) => reportsApi.exportReport(reportKey, fmt, exportParams),
    onSuccess: (job) => {
      setCreatedJobId(job.id);
    },
    onError: (err) => {
      void message.error(describeFormError(err));
    },
  });

  const jobQuery = useQuery<ExportJob>({
    queryKey: ['reports', 'export-job', createdJobId],
    queryFn: () => dataioApi.export(createdJobId ?? ''),
    enabled: createdJobId !== null,
    refetchInterval: (q) =>
      q.state.data !== undefined && exportRunning(q.state.data.status) ? 1500 : false,
  });

  const job = jobQuery.data;

  return (
    <Modal
      open
      title={`Export · ${reportName}`}
      onCancel={onClose}
      footer={
        createdJobId === null
          ? [
              <Button key="cancel" onClick={onClose}>
                Cancel
              </Button>,
              <Button
                key="start"
                type="primary"
                loading={startExport.isPending}
                onClick={() => {
                  startExport.mutate(format);
                }}
              >
                Start export
              </Button>,
            ]
          : [
              <Button key="close" onClick={onClose}>
                Close
              </Button>,
              job?.status === 'completed' && job.download !== null ? (
                <Button
                  key="download"
                  type="primary"
                  icon={<DownloadOutlined />}
                  onClick={() => {
                    if (job.download !== null) {
                      window.location.assign(apiUrl(job.download.url));
                    }
                  }}
                >
                  Download {job.format.toUpperCase()}
                </Button>
              ) : null,
            ]
      }
      destroyOnHidden
    >
      {createdJobId === null ? (
        <Form layout="vertical">
          <Form.Item label="Format">
            <Radio.Group
              value={format}
              onChange={(e) => {
                setFormat(e.target.value as ExportFormat);
              }}
              options={[
                { value: 'xlsx', label: 'Excel (.xlsx)' },
                { value: 'csv', label: 'CSV' },
              ]}
            />
          </Form.Item>
          <Typography.Paragraph type="secondary">
            Applies your active filters (up to 10,000 rows). Exports also appear under Import &amp;
            export &gt; Exports.
          </Typography.Paragraph>
        </Form>
      ) : job === undefined ? (
        <Typography.Text>Queuing report export…</Typography.Text>
      ) : (
        <Space orientation="vertical" size={12} style={{ width: '100%' }}>
          <Space>
            <ExportStatusBadge status={job.status} />
            {job.row_count !== null && (
              <Typography.Text type="secondary">{String(job.row_count)} rows</Typography.Text>
            )}
          </Space>
          {job.status === 'failed' && (
            <Alert type="error" showIcon title={job.error ?? 'Export failed.'} />
          )}
          {exportRunning(job.status) && (
            <Typography.Text type="secondary">Preparing spreadsheet…</Typography.Text>
          )}
        </Space>
      )}
    </Modal>
  );
}
