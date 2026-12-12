import { Descriptions, Tag } from 'antd';
import { NxStatusBadge } from '@/components/common/NxStatusBadge';
import { isZero } from '@/utils/decimal';
import { formatMoney } from '@/utils/money';
import type { Order } from '../api/ordersApi';
import { INVOICE_STATUS_META, ORDER_STATUS_META, SUPPLY_STATUS_META } from '../model/labels';

export function OrderStatusBadges({
  order,
  compact = false,
}: {
  order: Pick<Order, 'status' | 'supply_status' | 'invoice_status' | 'late'>;
  compact?: boolean;
}) {
  const s = ORDER_STATUS_META[order.status];
  const sup = SUPPLY_STATUS_META[order.supply_status];
  const inv = INVOICE_STATUS_META[order.invoice_status];
  return (
    <>
      <NxStatusBadge label={s.label} tone={s.tone} />
      {order.late && <Tag color="red">Late</Tag>}
      {!compact && order.status !== 'draft' && order.status !== 'cancelled' && (
        <>
          <NxStatusBadge label={sup.label} tone={sup.tone} />
          <NxStatusBadge label={inv.label} tone={inv.tone} />
        </>
      )}
    </>
  );
}

export function OrderTotalsCard({
  totals,
  interState,
}: {
  totals: {
    discount_total: string;
    subtotal: string;
    cgst_total: string;
    sgst_total: string;
    igst_total: string;
    cess_total: string;
    tax_total: string;
    round_off: string;
    grand_total: string;
  };
  interState: boolean;
}) {
  return (
    <Descriptions size="small" column={1} bordered>
      {!isZero(totals.discount_total) && (
        <Descriptions.Item label="Discounts">
          -{formatMoney(totals.discount_total)}
        </Descriptions.Item>
      )}
      <Descriptions.Item label="Taxable value">{formatMoney(totals.subtotal)}</Descriptions.Item>
      {interState ? (
        <Descriptions.Item label="IGST">{formatMoney(totals.igst_total)}</Descriptions.Item>
      ) : (
        <>
          <Descriptions.Item label="CGST">{formatMoney(totals.cgst_total)}</Descriptions.Item>
          <Descriptions.Item label="SGST">{formatMoney(totals.sgst_total)}</Descriptions.Item>
        </>
      )}
      {!isZero(totals.cess_total) && (
        <Descriptions.Item label="Cess">{formatMoney(totals.cess_total)}</Descriptions.Item>
      )}
      {!isZero(totals.round_off) && (
        <Descriptions.Item label="Round off">{formatMoney(totals.round_off)}</Descriptions.Item>
      )}
      <Descriptions.Item label={<strong>Grand total</strong>}>
        <strong>{formatMoney(totals.grand_total)}</strong>
      </Descriptions.Item>
    </Descriptions>
  );
}
