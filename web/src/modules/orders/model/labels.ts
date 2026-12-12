import {
  DELIVERY_RUN_STATUSES,
  DELIVERY_STOP_STATUSES,
  type DeliveryRunStatus,
  type DeliveryStopStatus,
} from '../api/deliveryApi';
import { DISPATCH_SUPPLY_STATUSES, type DispatchSupplyStatus } from '../api/dispatchesApi';
import { QUOTATION_STATUSES, type Quotation, type QuotationStatus } from '../api/quotationsApi';
import { TRANSFER_STATUSES, type TransferStatus } from '../api/transfersApi';
import {
  ORDER_STATUSES,
  type DeductionPoint,
  type IssuancePoint,
  type Order,
  type OrderInvoiceStatus,
  type OrderStatus,
  type OrderSupplyStatus,
} from '../api/ordersApi';

type Tone = 'success' | 'warning' | 'danger' | 'info' | 'neutral';

export const ORDER_STATUS_META: Readonly<Record<OrderStatus, { label: string; tone: Tone }>> = {
  draft: { label: 'Draft', tone: 'neutral' },
  confirmed: { label: 'Confirmed', tone: 'info' },
  in_progress: { label: 'In progress', tone: 'warning' },
  ready: { label: 'Ready', tone: 'info' },
  completed: { label: 'Completed', tone: 'success' },
  cancelled: { label: 'Cancelled', tone: 'danger' },
};

export const SUPPLY_STATUS_META: Readonly<
  Record<OrderSupplyStatus, { label: string; tone: Tone }>
> = {
  not_supplied: { label: 'Not supplied', tone: 'neutral' },
  in_transit: { label: 'In transit', tone: 'info' },
  partially_supplied: { label: 'Partial supply', tone: 'warning' },
  supplied: { label: 'Supplied', tone: 'success' },
  delivery_failed: { label: 'Delivery failed', tone: 'danger' },
  uncertain: { label: 'Uncertain', tone: 'danger' },
};

export const INVOICE_STATUS_META: Readonly<
  Record<OrderInvoiceStatus, { label: string; tone: Tone }>
> = {
  none: { label: 'Uninvoiced', tone: 'neutral' },
  partial: { label: 'Partial invoice', tone: 'warning' },
  full: { label: 'Invoiced', tone: 'success' },
};

export const DEDUCTION_POINT_LABELS: Readonly<Record<DeductionPoint, string>> = {
  dispatch: 'At dispatch (COD / pre-billed)',
  delivery: 'At delivery (DC)',
  handover: 'At handover (pickup / walk-in)',
};

export const LEGAL_ISSUANCE_BY_DEDUCTION: Readonly<Record<DeductionPoint, IssuancePoint>> = {
  dispatch: 'dispatch',
  delivery: 'dispatch',
  handover: 'handover',
};

export const ISSUANCE_POINT_LABELS: Readonly<Record<IssuancePoint, string>> = {
  order_confirm: 'On order confirmation',
  dispatch: 'At dispatch',
  handover: 'At handover',
};

export const PRICE_SOURCE_LABELS: Readonly<Record<string, string>> = {
  customer_price: 'Customer price',
  price_group: 'Price group',
  price_list: 'Price list',
  standard: 'Standard price',
  manual: 'Manual override',
};

export const BOARD_COLUMNS: readonly OrderStatus[] = ['draft', 'confirmed', 'in_progress', 'ready'];

export const ORDER_STATUS_OPTIONS = ORDER_STATUSES.map((value) => ({
  value,
  label: ORDER_STATUS_META[value].label,
}));

export const QUOTATION_STATUS_META: Readonly<
  Record<QuotationStatus, { label: string; tone: Tone }>
> = {
  draft: { label: 'Draft', tone: 'neutral' },
  sent: { label: 'Sent', tone: 'info' },
  approved: { label: 'Approved', tone: 'success' },
  rejected: { label: 'Rejected', tone: 'danger' },
  expired: { label: 'Expired', tone: 'warning' },
  converted: { label: 'Converted', tone: 'success' },
};

export const QUOTATION_STATUS_OPTIONS = QUOTATION_STATUSES.map((value) => ({
  value,
  label: QUOTATION_STATUS_META[value].label,
}));

export const TRANSFER_STATUS_META: Readonly<Record<TransferStatus, { label: string; tone: Tone }>> =
  {
    requested: { label: 'Pending', tone: 'warning' },
    accepted: { label: 'Accepted', tone: 'success' },
    rejected: { label: 'Rejected', tone: 'danger' },
    cancelled: { label: 'Cancelled', tone: 'neutral' },
  };

export const TRANSFER_STATUS_OPTIONS = TRANSFER_STATUSES.map((value) => ({
  value,
  label: TRANSFER_STATUS_META[value].label,
}));

export const DISPATCH_SUPPLY_META: Readonly<
  Record<DispatchSupplyStatus, { label: string; tone: Tone }>
> = {
  in_transit: { label: 'In transit', tone: 'info' },
  supplied: { label: 'Supplied', tone: 'success' },
  delivery_failed: { label: 'Delivery failed', tone: 'danger' },
  uncertain: { label: 'Uncertain', tone: 'danger' },
};

export const DISPATCH_SUPPLY_OPTIONS = DISPATCH_SUPPLY_STATUSES.map((value) => ({
  value,
  label: DISPATCH_SUPPLY_META[value].label,
}));

export const DELIVERY_RUN_STATUS_META: Readonly<
  Record<DeliveryRunStatus, { label: string; tone: Tone }>
> = {
  planned: { label: 'Planned', tone: 'neutral' },
  in_progress: { label: 'In progress', tone: 'info' },
  completed: { label: 'Completed', tone: 'success' },
  cancelled: { label: 'Cancelled', tone: 'danger' },
};

export const DELIVERY_RUN_STATUS_OPTIONS = DELIVERY_RUN_STATUSES.map((value) => ({
  value,
  label: DELIVERY_RUN_STATUS_META[value].label,
}));

export const DELIVERY_STOP_STATUS_META: Readonly<
  Record<DeliveryStopStatus, { label: string; tone: Tone }>
> = {
  pending: { label: 'Pending', tone: 'neutral' },
  out: { label: 'Out for delivery', tone: 'info' },
  delivered: { label: 'Delivered', tone: 'success' },
  failed: { label: 'Failed', tone: 'danger' },
  returned: { label: 'Returned', tone: 'warning' },
};

export const DELIVERY_STOP_STATUS_OPTIONS = DELIVERY_STOP_STATUSES.map((value) => ({
  value,
  label: DELIVERY_STOP_STATUS_META[value].label,
}));

export function quotationLabel(q: Pick<Quotation, 'number' | 'draft_ref'>): string {
  return q.number ?? q.draft_ref;
}

export function quotationCustomerName(q: Pick<Quotation, 'customer' | 'customer_name'>): string {
  return orderCustomerName(q);
}

export function orderLabel(o: Pick<Order, 'number' | 'draft_ref'>): string {
  return o.number ?? o.draft_ref;
}

export function orderCustomerName(o: Pick<Order, 'customer' | 'customer_name'>): string {
  if (o.customer !== null) {
    return o.customer.name;
  }
  return o.customer_name !== '' ? o.customer_name : 'Walk-in';
}

export function ordersToCsv(rows: readonly Order[]): string {
  const esc = (v: string): string => `"${v.replaceAll('"', '""')}"`;
  const headers = [
    'Number',
    'Order date',
    'Required by',
    'Type',
    'Branch',
    'Customer',
    'Status',
    'Supply status',
    'Invoice status',
    'Late',
    'Grand total',
  ];
  const lines = [headers.map(esc).join(',')];
  for (const o of rows) {
    lines.push(
      [
        orderLabel(o),
        o.order_date,
        o.required_by_at ?? '',
        o.type.name,
        o.branch.name,
        orderCustomerName(o),
        ORDER_STATUS_META[o.status].label,
        SUPPLY_STATUS_META[o.supply_status].label,
        INVOICE_STATUS_META[o.invoice_status].label,
        o.late ? 'Yes' : 'No',
        o.grand_total,
      ]
        .map(esc)
        .join(','),
    );
  }
  return lines.join('\r\n');
}
