import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  Alert,
  App,
  Checkbox,
  Descriptions,
  Flex,
  Input,
  Modal,
  Radio,
  Select,
  Table,
  Typography,
} from 'antd';
import { useRef, useState } from 'react';
import { describeFormError } from '@/components/forms/formErrors';
import {
  billingApi,
  billingKeys,
  type CreditNote,
  type InvoiceDetail,
  type InvoiceLine,
} from '@/modules/billing/api/billingApi';
import { toApiError } from '@/services/api';
import { cmp, isZero, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';

interface ReturnPick {
  qty: string;
  restock: boolean;
}

const qtyText = (v: string) => formatMoney(v, { currency: false, minDecimals: 0 });

/**
 * Take goods back against a sale. The credit settles what is still unpaid on the invoice;
 * the rest is paid back (walk-ins always) or, for a customer, can stay on their account.
 */
export function ReturnModal({ invoice, onClose }: { invoice: InvoiceDetail; onClose: () => void }) {
  const { message } = App.useApp();
  const queryClient = useQueryClient();
  const keyRef = useRef(crypto.randomUUID());
  const [picks, setPicks] = useState<Record<number, ReturnPick>>({});
  const [reason, setReason] = useState('');
  const [refundTo, setRefundTo] = useState<'mode' | 'account'>('mode');
  const [modeId, setModeId] = useState<string | undefined>(undefined);
  const [reference, setReference] = useState('');
  const [result, setResult] = useState<CreditNote | null>(null);
  const modes = useQuery({
    queryKey: billingKeys.paymentModes,
    queryFn: billingApi.paymentModes,
    staleTime: 5 * 60_000,
  });
  const active = (modes.data ?? []).filter((m) => m.active);
  const chosenMode = modeId ?? active.find((m) => m.type === 'cash')?.id ?? active[0]?.id;
  const walkIn = invoice.customer === null;

  const returnable = (l: InvoiceLine) => sub(l.qty, l.returned_qty);
  const lineError = (l: InvoiceLine): string | null => {
    const p = picks[l.position];
    const v = (p?.qty ?? '').trim();
    if (v === '') {
      return null;
    }
    if (!/^[0-9]{1,10}(\.[0-9]{1,4})?$/.test(v) || isZero(v)) {
      return 'Enter a quantity above zero.';
    }
    return cmp(v, returnable(l)) > 0 ? `At most ${qtyText(returnable(l))}.` : null;
  };
  const chosen = invoice.lines.filter((l) => (picks[l.position]?.qty ?? '').trim() !== '');
  const invalid = invoice.lines.some((l) => lineError(l) !== null);

  const issue = useMutation({
    mutationFn: () =>
      billingApi.issueCreditNote(
        invoice.id,
        {
          reason: reason.trim(),
          lines: chosen.map((l) => ({
            position: l.position,
            qty: (picks[l.position]?.qty ?? '').trim(),
            restock: picks[l.position]?.restock ?? true,
          })),
          refund_rest_to: walkIn || refundTo === 'mode' ? chosenMode : undefined,
          refund_reference: reference.trim() === '' ? undefined : reference.trim(),
        },
        keyRef.current,
      ),
    onSuccess: async (cn) => {
      setResult(cn);
      void message.success(`Credit note ${cn.number} issued.`);
      await queryClient.invalidateQueries({ queryKey: billingKeys.all });
      await queryClient.invalidateQueries({ queryKey: ['inventory'] });
    },
    onError: (error) => {
      // A refused request recorded nothing: a corrected one may use a new key.
      if (toApiError(error).kind === 'http') {
        keyRef.current = crypto.randomUUID();
      }
    },
  });

  if (result !== null) {
    return (
      <Modal
        open
        title={`Credit note ${result.number}`}
        onCancel={onClose}
        onOk={onClose}
        okText="Done"
        cancelButtonProps={{ style: { display: 'none' } }}
      >
        <Descriptions column={1} size="small" bordered>
          <Descriptions.Item label="Total credited">
            {formatMoney(result.grand_total)}
          </Descriptions.Item>
          {!isZero(result.applied_to_invoice) && (
            <Descriptions.Item label="Settles the unpaid bill">
              {formatMoney(result.applied_to_invoice)}
            </Descriptions.Item>
          )}
          {!isZero(result.refunded) && (
            <Descriptions.Item label="Pay back now">
              <Typography.Text strong>{formatMoney(result.refunded)}</Typography.Text>
            </Descriptions.Item>
          )}
          {!isZero(result.kept_on_account) && (
            <Descriptions.Item label="Kept on account">
              {formatMoney(result.kept_on_account)}
            </Descriptions.Item>
          )}
        </Descriptions>
      </Modal>
    );
  }

  return (
    <Modal
      open
      width={720}
      title={`Return items from ${invoice.number ?? 'this sale'}`}
      okText="Issue credit note"
      okButtonProps={{
        disabled:
          chosen.length === 0 ||
          invalid ||
          reason.trim() === '' ||
          (walkIn || refundTo === 'mode' ? chosenMode === undefined : false),
      }}
      confirmLoading={issue.isPending}
      onOk={() => {
        issue.mutate();
      }}
      onCancel={onClose}
      destroyOnHidden
    >
      <Flex vertical gap={12}>
        <Table<InvoiceLine>
          size="small"
          rowKey={(l) => String(l.position)}
          pagination={false}
          dataSource={invoice.lines}
          columns={[
            { key: 'item', title: 'Item', render: (_v, l) => l.name },
            {
              key: 'sold',
              title: 'Can return',
              align: 'right',
              render: (_v, l) => `${qtyText(returnable(l))} of ${qtyText(l.qty)}`,
            },
            {
              key: 'qty',
              title: 'Return',
              render: (_v, l) => {
                const err = lineError(l);
                return (
                  <Flex vertical>
                    <Input
                      size="small"
                      inputMode="decimal"
                      aria-label={`Return quantity of ${l.sku}`}
                      disabled={isZero(returnable(l))}
                      status={err === null ? undefined : 'error'}
                      value={picks[l.position]?.qty ?? ''}
                      style={{ width: 90 }}
                      onChange={(e) => {
                        setPicks((p) => ({
                          ...p,
                          [l.position]: {
                            restock: p[l.position]?.restock ?? true,
                            qty: e.target.value,
                          },
                        }));
                      }}
                    />
                    {err !== null && (
                      <Typography.Text type="danger" style={{ fontSize: 12 }}>
                        {err}
                      </Typography.Text>
                    )}
                  </Flex>
                );
              },
            },
            {
              key: 'restock',
              title: 'Back on shelf',
              render: (_v, l) => (
                <Checkbox
                  aria-label={`Put ${l.sku} back on the shelf`}
                  checked={picks[l.position]?.restock ?? true}
                  onChange={(e) => {
                    setPicks((p) => ({
                      ...p,
                      [l.position]: { qty: p[l.position]?.qty ?? '', restock: e.target.checked },
                    }));
                  }}
                />
              ),
            },
          ]}
        />
        <Input
          aria-label="Reason"
          placeholder="Reason (e.g. damaged, wrong size, changed mind)"
          maxLength={500}
          value={reason}
          onChange={(e) => {
            setReason(e.target.value);
          }}
        />
        {!walkIn && (
          <Radio.Group
            value={refundTo}
            onChange={(e) => {
              setRefundTo(e.target.value as 'mode' | 'account');
            }}
            options={[
              { value: 'mode', label: 'Pay the money back' },
              {
                value: 'account',
                label: `Keep it on ${invoice.customer?.name ?? 'the customer'}'s account`,
              },
            ]}
          />
        )}
        {(walkIn || refundTo === 'mode') && (
          <Flex gap={8}>
            <Select
              aria-label="Refund by"
              style={{ width: 200 }}
              value={chosenMode}
              loading={modes.isPending}
              options={active.map((m) => ({ value: m.id, label: m.name }))}
              onChange={setModeId}
            />
            <Input
              aria-label="Refund reference"
              placeholder="Reference (optional)"
              maxLength={100}
              value={reference}
              onChange={(e) => {
                setReference(e.target.value);
              }}
            />
          </Flex>
        )}
        <Typography.Text type="secondary">
          Tax is reversed in proportion to what comes back. Anything still unpaid on this sale is
          settled first; the rest is{' '}
          {walkIn || refundTo === 'mode' ? 'paid back' : 'kept on account'}.
        </Typography.Text>
        {issue.isError && <Alert type="error" showIcon title={describeFormError(issue.error)} />}
      </Flex>
    </Modal>
  );
}
