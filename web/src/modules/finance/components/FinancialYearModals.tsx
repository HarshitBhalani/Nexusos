import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Alert, DatePicker, Form, Input, InputNumber, Modal, Radio } from 'antd';
import type { Dayjs } from 'dayjs';
import { useState } from 'react';
import { applyServerFieldErrors, describeFormError } from '@/components/forms/formErrors';
import { toApiError } from '@/services/api';
import {
  financeApi,
  financeKeys,
  type AccountingPeriod,
  type CreateFYInput,
  type FinancialYear,
  type FinancialYearDetail,
} from '../api/financeApi';

const DAY = 'YYYY-MM-DD';

interface CreateValues {
  mode: 'year' | 'dates';
  start_year?: number;
  name?: string;
  dates?: [Dayjs, Dayjs];
}

export function CreateFYModal({
  onCreated,
  onClose,
}: {
  onCreated: (fy: FinancialYearDetail) => void;
  onClose: () => void;
}) {
  const [form] = Form.useForm<CreateValues>();
  const mode = Form.useWatch('mode', form);
  const queryClient = useQueryClient();
  const [serverError, setServerError] = useState<string | null>(null);

  const create = useMutation({
    mutationFn: (v: CreateValues) => {
      const payload: CreateFYInput =
        v.mode === 'year'
          ? { start_year: v.start_year, name: v.name?.trim() || undefined }
          : {
              name: v.name?.trim(),
              start_date: v.dates?.[0].format(DAY),
              end_date: v.dates?.[1].format(DAY),
            };
      return financeApi.createFinancialYear(payload);
    },
    onSuccess: async (created) => {
      await queryClient.invalidateQueries({ queryKey: financeKeys.fyLists });
      onCreated(created);
    },
    onError: (err) => {
      const unmapped = applyServerFieldErrors(form, err, [
        'start_year',
        'start_date',
        'end_date',
        'name',
      ]);
      setServerError(unmapped[0] ?? describeFormError(err));
    },
  });

  const currentYear = new Date().getFullYear();

  return (
    <Modal
      open
      title="New financial year"
      okText="Create financial year"
      confirmLoading={create.isPending}
      onOk={() => {
        setServerError(null);
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form<CreateValues>
        form={form}
        layout="vertical"
        initialValues={{ mode: 'year', start_year: currentYear }}
        onFinish={(values) => {
          create.mutate(values);
        }}
      >
        <Form.Item label="Define by" name="mode">
          <Radio.Group
            optionType="button"
            options={[
              { value: 'year', label: 'Fiscal start year' },
              { value: 'dates', label: 'Custom date range' },
            ]}
          />
        </Form.Item>

        {mode !== 'dates' ? (
          <>
            <Form.Item
              label="Start calendar year"
              name="start_year"
              extra="Uses your organisation's financial year start month and creates 12 monthly periods."
              rules={[{ required: true, message: 'Enter the start year (2000–2100).' }]}
            >
              <InputNumber min={2000} max={2100} precision={0} style={{ width: '100%' }} />
            </Form.Item>
            <Form.Item label="Label (optional)" name="name">
              <Input maxLength={40} placeholder="Auto-generated e.g. FY 2026-27" />
            </Form.Item>
          </>
        ) : (
          <>
            <Form.Item
              label="Financial year label"
              name="name"
              rules={[{ required: true, message: 'Enter a label such as FY 2026-27.' }]}
            >
              <Input maxLength={40} placeholder="FY 2026-27" />
            </Form.Item>
            <Form.Item
              label="Date range"
              name="dates"
              rules={[{ required: true, message: 'Choose the start and end dates.' }]}
            >
              <DatePicker.RangePicker format="D MMM YYYY" style={{ width: '100%' }} />
            </Form.Item>
          </>
        )}

        {serverError !== null && <Alert type="error" showIcon title={serverError} />}
      </Form>
    </Modal>
  );
}

export function RenameFYModal({ fy, onClose }: { fy: FinancialYear; onClose: () => void }) {
  const [form] = Form.useForm<{ name: string }>();
  const queryClient = useQueryClient();
  const [serverError, setServerError] = useState<string | null>(null);

  const update = useMutation({
    mutationFn: (v: { name: string }) =>
      financeApi.updateFinancialYear(fy.id, { version: fy.version, name: v.name.trim() }),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fy.id) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.fyLists }),
      ]);
      onClose();
    },
    onError: (err) => {
      const apiErr = toApiError(err);
      if (apiErr.code === 'VERSION_CONFLICT') {
        void queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fy.id) });
      }
      applyServerFieldErrors(form, err, ['name']);
      setServerError(describeFormError(err));
    },
  });

  return (
    <Modal
      open
      title="Rename financial year"
      okText="Save"
      confirmLoading={update.isPending}
      onOk={() => {
        setServerError(null);
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        initialValues={{ name: fy.name }}
        onFinish={(values) => {
          update.mutate(values);
        }}
      >
        <Form.Item
          label="Name"
          name="name"
          rules={[{ required: true, message: 'Enter 1–40 characters.' }]}
        >
          <Input maxLength={40} />
        </Form.Item>
        {serverError !== null && <Alert type="error" showIcon title={serverError} />}
      </Form>
    </Modal>
  );
}

export function PeriodActionModal({
  period,
  action,
  onClose,
}: {
  period: AccountingPeriod;
  action: 'lock' | 'reopen';
  onClose: () => void;
}) {
  const [form] = Form.useForm<{ reason?: string }>();
  const queryClient = useQueryClient();
  const [serverError, setServerError] = useState<string | null>(null);

  const mutate = useMutation({
    mutationFn: (v: { reason?: string }) =>
      action === 'lock'
        ? financeApi.lockPeriod(period.id, { version: period.version, reason: v.reason })
        : financeApi.reopenPeriod(period.id, {
            version: period.version,
            reason: (v.reason ?? '').trim(),
          }),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(period.fy_id) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.fyLists }),
      ]);
      onClose();
    },
    onError: (err) => {
      const apiErr = toApiError(err);
      if (apiErr.code === 'VERSION_CONFLICT') {
        void queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(period.fy_id) });
      }
      applyServerFieldErrors(form, err, ['reason']);
      setServerError(describeFormError(err));
    },
  });

  return (
    <Modal
      open
      title={`${action === 'lock' ? 'Lock' : 'Reopen'} period · ${period.name}`}
      okText={action === 'lock' ? 'Lock period' : 'Reopen period'}
      confirmLoading={mutate.isPending}
      onOk={() => {
        setServerError(null);
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={(values) => {
          mutate.mutate(values);
        }}
      >
        <p>
          {action === 'lock'
            ? 'Locking blocks new invoices, payments, credit notes, refunds and cancellations dated inside this period.'
            : 'Reopening allows posting and edits inside this period again. This action is recorded in the audit log.'}
        </p>
        <Form.Item
          label={action === 'lock' ? 'Note (optional)' : 'Reason'}
          name="reason"
          rules={
            action === 'reopen'
              ? [{ required: true, whitespace: true, message: 'Provide a reason for reopening.' }]
              : undefined
          }
        >
          <Input.TextArea rows={3} maxLength={500} placeholder="e.g. GSTR-1 filed for month" />
        </Form.Item>
        {serverError !== null && <Alert type="error" showIcon title={serverError} />}
      </Form>
    </Modal>
  );
}

export function ReopenFYModal({ fy, onClose }: { fy: FinancialYear; onClose: () => void }) {
  const [form] = Form.useForm<{ reason: string }>();
  const queryClient = useQueryClient();
  const [serverError, setServerError] = useState<string | null>(null);

  const reopen = useMutation({
    mutationFn: (v: { reason: string }) =>
      financeApi.reopenFinancialYear(fy.id, { version: fy.version, reason: v.reason.trim() }),
    onSuccess: async () => {
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fy.id) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.closingReport(fy.id) }),
        queryClient.invalidateQueries({ queryKey: financeKeys.fyLists }),
      ]);
      onClose();
    },
    onError: (err) => {
      const apiErr = toApiError(err);
      if (apiErr.code === 'VERSION_CONFLICT') {
        void queryClient.invalidateQueries({ queryKey: financeKeys.financialYear(fy.id) });
      }
      applyServerFieldErrors(form, err, ['reason']);
      setServerError(describeFormError(err));
    },
  });

  return (
    <Modal
      open
      title={`Reopen ${fy.name}`}
      okText="Reopen financial year"
      confirmLoading={reopen.isPending}
      onOk={() => {
        setServerError(null);
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Form
        form={form}
        layout="vertical"
        onFinish={(values) => {
          reopen.mutate(values);
        }}
      >
        <p>
          Reopening allows periods in this financial year to be unlocked for post-closing
          adjustments.
        </p>
        <Form.Item
          label="Reason"
          name="reason"
          rules={[{ required: true, whitespace: true, message: 'Provide a reason for reopening.' }]}
        >
          <Input.TextArea rows={3} maxLength={500} placeholder="e.g. Auditor adjustment entry" />
        </Form.Item>
        {serverError !== null && <Alert type="error" showIcon title={serverError} />}
      </Form>
    </Modal>
  );
}
