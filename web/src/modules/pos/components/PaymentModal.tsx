import { Alert, Button, Descriptions, Flex, Input, Modal, Switch, Typography } from 'antd';
import { useState, type ReactNode } from 'react';
import type { PaymentInput, PaymentMode } from '@/modules/billing/api/billingApi';
import { add, cmp, isZero, sub } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import { settle, type TenderEntry } from '../model/payments';

export interface PaymentResult {
  payments: PaymentInput[];
  sendToCounter: boolean;
  notes: string;
}

/**
 * Taking payment: one amount per mode (split payments), cash change, and the rest on account
 * when a customer is chosen.
 */
export function PaymentModal({
  total,
  modes,
  customerName,
  submitting,
  error,
  onSubmit,
  onClose,
}: {
  total: string;
  modes: readonly PaymentMode[];
  /** The chosen customer, or null for a walk-in (who must pay in full). */
  customerName: string | null;
  submitting: boolean;
  error: ReactNode;
  onSubmit: (result: PaymentResult) => void;
  onClose: () => void;
}) {
  const active = modes.filter((m) => m.active);
  const firstCash = active.find((m) => m.type === 'cash') ?? active[0];
  const [entries, setEntries] = useState<Record<string, TenderEntry>>(() =>
    firstCash === undefined
      ? {}
      : { [firstCash.id]: { modeId: firstCash.id, type: firstCash.type, amount: total } },
  );
  const [sendToCounter, setSendToCounter] = useState(false);
  const [notes, setNotes] = useState('');

  const list = active.map(
    (m) => entries[m.id] ?? { modeId: m.id, type: m.type, amount: '', reference: '' },
  );
  const s = settle(total, list);
  const onAccount = !isZero(s.remaining);
  const blocked = s.error !== null || (onAccount && customerName === null);
  const set = (m: PaymentMode, patch: Partial<TenderEntry>) => {
    setEntries((prev) => ({
      ...prev,
      [m.id]: { ...(prev[m.id] ?? { modeId: m.id, type: m.type, amount: '' }), ...patch },
    }));
  };
  const othersPaid = (m: PaymentMode) =>
    add(
      '0',
      ...list
        .filter((e) => e.modeId !== m.id && e.amount.trim() !== '' && cmp(e.amount, '0') >= 0)
        .map((e) => e.amount),
    );

  return (
    <Modal
      open
      title="Take payment"
      width={560}
      onCancel={onClose}
      mask={{ closable: false }}
      footer={
        <Flex justify="space-between" align="center">
          <Typography.Text type="secondary">Enter to complete · Esc to go back</Typography.Text>
          <Button
            type="primary"
            size="large"
            disabled={blocked}
            loading={submitting}
            onClick={() => {
              onSubmit({ payments: s.payments, sendToCounter, notes: notes.trim() });
            }}
          >
            Complete sale
          </Button>
        </Flex>
      }
    >
      <Flex vertical gap={12}>
        <Typography.Title level={2} style={{ margin: 0 }} aria-label="Total to pay">
          {formatMoney(total)}
        </Typography.Title>
        {active.map((m) => {
          const e = entries[m.id];
          return (
            <Flex key={m.id} gap={8} align="center">
              <span style={{ width: 110 }}>{m.name}</span>
              <Input
                inputMode="decimal"
                prefix="₹"
                aria-label={`${m.name} amount`}
                value={e?.amount ?? ''}
                style={{ width: 150 }}
                onChange={(ev) => {
                  set(m, { amount: ev.target.value });
                }}
                onPressEnter={() => {
                  if (!blocked) {
                    onSubmit({ payments: s.payments, sendToCounter, notes: notes.trim() });
                  }
                }}
              />
              <Button
                size="small"
                onClick={() => {
                  const rest = sub(total, othersPaid(m));
                  set(m, { amount: cmp(rest, '0') > 0 ? rest : '' });
                }}
              >
                Rest
              </Button>
              {m.type !== 'cash' && (
                <Input
                  aria-label={`${m.name} reference`}
                  placeholder="Reference (UTR, last 4 digits)"
                  value={e?.reference ?? ''}
                  maxLength={100}
                  onChange={(ev) => {
                    set(m, { reference: ev.target.value });
                  }}
                />
              )}
            </Flex>
          );
        })}
        <Descriptions column={1} size="small" bordered>
          <Descriptions.Item label="Received">{formatMoney(s.paid)}</Descriptions.Item>
          {!isZero(s.change) && (
            <Descriptions.Item label="Change to give">
              <Typography.Text strong>{formatMoney(s.change)}</Typography.Text>
            </Descriptions.Item>
          )}
          {onAccount && (
            <Descriptions.Item label={customerName === null ? 'Still to pay' : 'On account'}>
              <Typography.Text type={customerName === null ? 'danger' : undefined} strong>
                {formatMoney(s.remaining)}
              </Typography.Text>
            </Descriptions.Item>
          )}
        </Descriptions>
        {s.error !== null && <Alert type="error" showIcon title={s.error} />}
        {s.error === null && onAccount && customerName === null && (
          <Alert
            type="warning"
            showIcon
            title="A walk-in customer pays in full. Choose a customer to sell on account."
          />
        )}
        {s.error === null && onAccount && customerName !== null && (
          <Alert
            type="info"
            showIcon
            title={`${formatMoney(s.remaining)} goes on ${customerName}'s account.`}
          />
        )}
        <Flex gap={8} align="center">
          <Switch
            checked={sendToCounter}
            onChange={setSendToCounter}
            aria-label="Send to the counter board"
          />
          <span>Send to the counter board (order is prepared, then collected)</span>
        </Flex>
        <Input
          aria-label="Note"
          placeholder="Note on the sale (optional)"
          maxLength={500}
          value={notes}
          onChange={(ev) => {
            setNotes(ev.target.value);
          }}
        />
        {error}
      </Flex>
    </Modal>
  );
}
