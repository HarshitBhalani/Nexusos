import { DownloadOutlined, ExportOutlined } from '@ant-design/icons';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Checkbox,
  Empty,
  Form,
  Modal,
  Radio,
  Select,
  Typography,
} from 'antd';
import { useState } from 'react';
import { NxPageHeader } from '@/components/common/NxPageHeader';
import { describeFormError } from '@/components/forms/formErrors';
import { NxDataTable, type NxColumn } from '@/components/tables/NxDataTable';
import type { ListSpec } from '@/components/tables/listState';
import { useListState } from '@/components/tables/useListState';
import { usePermission } from '@/hooks/usePermission';
import { apiUrl, toApiError } from '@/services/api';
import { formatDateTime } from '@/utils/dates';
import {
  DATA_KINDS,
  dataioApi,
  dataKeys,
  exportJobLabel,
  exportRunning,
  type DataKind,
  type ExportFormat,
  type ExportJob,
} from '../api/dataioApi';
import { ExportStatusBadge } from '../components/JobStatus';

const EXPORT_LIST: ListSpec = { filters: [], defaultSort: '-created_at' };

function useExportableKinds(): DataKind[] {
  const products = usePermission(DATA_KINDS.products.exportPermission);
  const customers = usePermission(DATA_KINDS.customers.exportPermission);
  const prices = usePermission(DATA_KINDS.price_list_items.exportPermission);
  return [
    ...(products ? (['products'] as const) : []),
    ...(customers ? (['customers'] as const) : []),
    ...(prices ? (['price_list_items'] as const) : []),
  ];
}

/**
 * The list response carries no download link; fetching the job issues a fresh 5-minute link,
 * so the download always works however long the page has been open.
 */
function DownloadButton({ job }: { job: ExportJob }) {
  const { message } = App.useApp();
  const fetchLink = useMutation({
    mutationFn: () => dataioApi.export(job.id),
    onSuccess: (fresh) => {
      if (fresh.download === null) {
        void message.error('This export has no file.');
        return;
      }
      window.location.assign(apiUrl(fresh.download.url));
    },
    onError: (error) => {
      void message.error(describeFormError(error));
    },
  });
  return (
    <Button
      size="small"
      icon={<DownloadOutlined />}
      loading={fetchLink.isPending}
      onClick={() => {
        fetchLink.mutate();
      }}
    >
      Download
    </Button>
  );
}

interface ExportValues {
  kind: DataKind;
  format: ExportFormat;
  price_list_id?: string;
  include_archived?: boolean;
}

function NewExportModal({ kinds, onClose }: { kinds: DataKind[]; onClose: () => void }) {
  const [form] = Form.useForm<ExportValues>();
  const kind = (Form.useWatch('kind', form) as DataKind | undefined) ?? kinds[0];
  const queryClient = useQueryClient();
  const priceLists = useQuery({
    queryKey: dataKeys.priceLists,
    queryFn: dataioApi.priceLists,
    enabled: kind === 'price_list_items',
    staleTime: 60_000,
  });
  const create = useMutation({
    mutationFn: (v: ExportValues) => {
      const params: Record<string, string | boolean> = {};
      if (v.kind === 'price_list_items' && v.price_list_id !== undefined) {
        params.price_list_id = v.price_list_id;
      }
      if (v.include_archived === true) {
        params.include_archived = true;
      }
      return dataioApi.createExport({ kind: v.kind, format: v.format, params });
    },
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: dataKeys.exportLists });
      onClose();
    },
  });
  return (
    <Modal
      open
      title="New export"
      okText="Start export"
      confirmLoading={create.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<ExportValues>
        form={form}
        layout="vertical"
        initialValues={{ kind: kinds[0], format: 'xlsx', include_archived: false }}
        onFinish={(values) => {
          create.mutate(values);
        }}
      >
        <Form.Item label="Records" name="kind">
          <Radio.Group
            optionType="button"
            options={kinds.map((k) => ({ value: k, label: DATA_KINDS[k].label }))}
          />
        </Form.Item>
        {kind === 'price_list_items' && (
          <Form.Item
            label="Price list"
            name="price_list_id"
            rules={[{ required: true, message: 'Choose the price list.' }]}
          >
            <Select
              loading={priceLists.isPending}
              showSearch={{ optionFilterProp: 'label' }}
              placeholder="Choose a price list"
              options={(priceLists.data ?? []).map((p) => ({ value: p.id, label: p.name }))}
            />
          </Form.Item>
        )}
        <Form.Item label="Format" name="format">
          <Radio.Group
            options={[
              { value: 'xlsx', label: 'Excel (.xlsx)' },
              { value: 'csv', label: 'CSV' },
            ]}
          />
        </Form.Item>
        {kind !== 'price_list_items' && (
          <Form.Item name="include_archived" valuePropName="checked">
            <Checkbox>Include archived records</Checkbox>
          </Form.Item>
        )}
        <Typography.Paragraph type="secondary">
          The file uses the import template&apos;s columns, so you can edit it and import it back.
          {kind === 'products' && ' Cost prices are included only if you can see them.'}
        </Typography.Paragraph>
        {create.isError && (
          <Alert
            type="error"
            showIcon
            title={
              toApiError(create.error).code === 'VALIDATION_FAILED'
                ? 'Check the choices above.'
                : describeFormError(create.error)
            }
          />
        )}
      </Form>
    </Modal>
  );
}

const columns: NxColumn<ExportJob>[] = [
  { key: 'kind', title: 'Records', hideable: false, render: (e) => exportJobLabel(e) },
  { key: 'format', title: 'Format', render: (e) => e.format.toUpperCase() },
  { key: 'status', title: 'Status', render: (e) => <ExportStatusBadge status={e.status} /> },
  { key: 'rows', title: 'Rows', align: 'right', render: (e) => e.row_count ?? '—' },
  {
    key: 'created_at',
    title: 'Started',
    sortKey: 'created_at',
    render: (e) => formatDateTime(e.created_at),
  },
  {
    key: 'file',
    title: 'File',
    render: (e) =>
      e.status === 'completed' ? (
        <DownloadButton job={e} />
      ) : e.status === 'failed' ? (
        <Typography.Text type="danger">{e.error ?? 'Failed.'}</Typography.Text>
      ) : (
        <Typography.Text type="secondary">Preparing…</Typography.Text>
      ),
  },
];

export function ExportsPage() {
  const list = useListState(EXPORT_LIST);
  const kinds = useExportableKinds();
  const [open, setOpen] = useState(false);
  const exports = useQuery({
    queryKey: dataKeys.exports(list.apiParams),
    queryFn: () => dataioApi.exports(list.apiParams),
    placeholderData: keepPreviousData,
    refetchInterval: (query) =>
      query.state.data?.items.some((e) => exportRunning(e.status)) === true ? 2000 : false,
  });
  const start =
    kinds.length === 0 ? undefined : (
      <Button
        type="primary"
        icon={<ExportOutlined />}
        onClick={() => {
          setOpen(true);
        }}
      >
        New export
      </Button>
    );
  return (
    <>
      <NxPageHeader
        title="Exports"
        description="Download products, customers or prices as a spreadsheet. Your exports are visible only to you."
        actions={start}
      />
      <Card>
        <NxDataTable<ExportJob>
          tableKey="dataio.exports"
          columns={columns}
          rowKey={(e) => e.id}
          list={list}
          page={exports.data}
          loading={exports.isPending}
          error={exports.error}
          onRetry={() => void exports.refetch()}
          searchable={false}
          empty={<Empty description="No exports yet.">{start}</Empty>}
        />
      </Card>
      {open && (
        <NewExportModal
          kinds={kinds}
          onClose={() => {
            setOpen(false);
          }}
        />
      )}
    </>
  );
}
