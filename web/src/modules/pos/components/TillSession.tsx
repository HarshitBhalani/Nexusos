import { useMutation, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Button,
  Card,
  Descriptions,
  Form,
  Input,
  Modal,
  Result,
  Typography,
} from 'antd';
import { useState } from 'react';
import { describeFormError } from '@/components/forms/formErrors';
import {
  billingApi,
  billingKeys,
  type ModeTotal,
  type PosSessionDetail,
} from '@/modules/billing/api/billingApi';
import { formatDateTime } from '@/utils/dates';
import { isNegative, isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';

const MONEY = /^[0-9]{1,12}(\.[0-9]{1,2})?$/;
const moneyRule = {
  validator: (_r: unknown, value: string | undefined) =>
    MONEY.test((value ?? '').trim().replace(/,/g, ''))
      ? Promise.resolve()
      : Promise.reject(new Error('Enter an amount like 1000 or 1250.50.')),
};

/** No open session: count the float and open the till. */
export function OpenTill({ branchId, branchName }: { branchId: string; branchName: string }) {
  const [form] = Form.useForm<{ opening_float: string }>();
  const queryClient = useQueryClient();
  const open = useMutation({
    mutationFn: (float: string) => billingApi.openSession(branchId, float),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: billingKeys.currentSession(branchId) });
    },
  });
  return (
    <Card style={{ maxWidth: 460, margin: '48px auto' }}>
      <Typography.Title level={3}>Open the till at {branchName}</Typography.Title>
      <Typography.Paragraph type="secondary">
        Count the cash in the drawer before your first sale. At closing, the count is compared with
        this float plus the cash you took.
      </Typography.Paragraph>
      <Form
        form={form}
        layout="vertical"
        initialValues={{ opening_float: '' }}
        onFinish={(v) => {
          open.mutate(v.opening_float.trim().replace(/,/g, ''));
        }}
      >
        <Form.Item name="opening_float" label="Cash in the drawer" rules={[moneyRule]}>
          <Input inputMode="decimal" prefix="₹" autoFocus />
        </Form.Item>
        {open.isError && (
          <Alert
            type="error"
            showIcon
            style={{ marginBottom: 16 }}
            title={describeFormError(open.error)}
          />
        )}
        <Button type="primary" htmlType="submit" block size="large" loading={open.isPending}>
          Open till
        </Button>
      </Form>
    </Card>
  );
}

function ModeLines({ title, lines }: { title: string; lines: readonly ModeTotal[] }) {
  if (lines.length === 0) {
    return null;
  }
  return (
    <Descriptions.Item label={title}>
      {lines.map((m) => `${m.payment_mode.name} ${formatMoney(m.amount)}`).join(' · ')}
    </Descriptions.Item>
  );
}

export function SessionSummary({ session }: { session: PosSessionDetail }) {
  const s = session.summary;
  return (
    <Descriptions column={1} size="small" bordered>
      <Descriptions.Item label="Opened">
        {session.opened_by.name}, {formatDateTime(session.opened_at)}
      </Descriptions.Item>
      <Descriptions.Item label="Sales">
        {String(s.sales_count)} · {formatMoney(s.sales_total)}
      </Descriptions.Item>
      {!isZero(s.discount_total) && (
        <Descriptions.Item label="Discounts given">
          {formatMoney(s.discount_total)}
        </Descriptions.Item>
      )}
      {!isZero(s.on_account_total) && (
        <Descriptions.Item label="On account">{formatMoney(s.on_account_total)}</Descriptions.Item>
      )}
      {s.credit_notes_count > 0 && (
        <Descriptions.Item label="Returns">
          {String(s.credit_notes_count)} · {formatMoney(s.credit_notes_total)}
        </Descriptions.Item>
      )}
      <ModeLines title="Taken" lines={s.takings} />
      <ModeLines title="Refunded" lines={s.refunds} />
      <Descriptions.Item label="Opening float">
        {formatMoney(session.opening_float)}
      </Descriptions.Item>
      <Descriptions.Item label="Cash expected in drawer">
        <Typography.Text strong>{formatMoney(s.expected_cash)}</Typography.Text>
      </Descriptions.Item>
    </Descriptions>
  );
}

/** Close the till: count the drawer; the difference is recorded. */
export function CloseTillModal({
  session,
  onClose,
}: {
  session: PosSessionDetail;
  onClose: () => void;
}) {
  const [form] = Form.useForm<{ counted_cash: string; note: string }>();
  const queryClient = useQueryClient();
  const { message } = App.useApp();
  const [closed, setClosed] = useState<PosSessionDetail | null>(null);
  const close = useMutation({
    mutationFn: (v: { counted_cash: string; note: string }) =>
      billingApi.closeSession(session.id, { ...v, version: session.version }),
    onSuccess: (result) => {
      setClosed(result);
      void message.success('Till closed.');
    },
  });
  const finish = () => {
    void queryClient.invalidateQueries({ queryKey: billingKeys.all });
    onClose();
  };

  if (closed !== null) {
    const diff = closed.cash_difference ?? '0';
    return (
      <Modal
        open
        title="Till closed"
        onCancel={finish}
        footer={<Button onClick={finish}>Done</Button>}
      >
        <Result
          status={isZero(diff) ? 'success' : 'warning'}
          title={
            isZero(diff)
              ? 'The drawer matches.'
              : isNegative(diff)
                ? `${formatMoney(diff.slice(1))} short`
                : `${formatMoney(diff)} over`
          }
          subTitle={`Expected ${formatMoney(closed.expected_cash ?? '0')}, counted ${formatMoney(closed.counted_cash ?? '0')}.`}
        />
      </Modal>
    );
  }
  return (
    <Modal
      open
      title="Close the till"
      okText="Close till"
      confirmLoading={close.isPending}
      onOk={() => {
        form.submit();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <SessionSummary session={session} />
      <Form
        form={form}
        layout="vertical"
        style={{ marginTop: 16 }}
        initialValues={{ counted_cash: '', note: '' }}
        onFinish={(v) => {
          close.mutate({
            counted_cash: v.counted_cash.trim().replace(/,/g, ''),
            note: v.note.trim(),
          });
        }}
      >
        <Form.Item name="counted_cash" label="Cash counted in the drawer" rules={[moneyRule]}>
          <Input inputMode="decimal" prefix="₹" autoFocus />
        </Form.Item>
        <Form.Item name="note" label="Note" rules={[{ max: 500 }]}>
          <Input.TextArea
            autoSize={{ minRows: 1, maxRows: 3 }}
            placeholder="Explain any difference"
          />
        </Form.Item>
      </Form>
      {close.isError && <Alert type="error" showIcon title={describeFormError(close.error)} />}
    </Modal>
  );
}
