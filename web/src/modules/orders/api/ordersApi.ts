import { z } from 'zod';
import { quoteSchema, type Quote } from '@/modules/billing/api/billingApi';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';

const refSchema = z.object({ id: z.string(), name: z.string() });
export type OrderRef = z.infer<typeof refSchema>;

const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });
const typeRefSchema = z.object({ id: z.string(), key: z.string(), name: z.string() });
const unitRefSchema = z.object({ id: z.string(), code: z.string() });

export const DEDUCTION_POINTS = ['dispatch', 'delivery', 'handover'] as const;
export type DeductionPoint = (typeof DEDUCTION_POINTS)[number];

export const ISSUANCE_POINTS = ['order_confirm', 'dispatch', 'handover'] as const;
export type IssuancePoint = (typeof ISSUANCE_POINTS)[number];

export const ORDER_STATUSES = [
  'draft',
  'confirmed',
  'in_progress',
  'ready',
  'completed',
  'cancelled',
] as const;
export type OrderStatus = (typeof ORDER_STATUSES)[number];

export const SUPPLY_STATUSES = [
  'not_supplied',
  'in_transit',
  'partially_supplied',
  'supplied',
  'delivery_failed',
  'uncertain',
] as const;
export type OrderSupplyStatus = (typeof SUPPLY_STATUSES)[number];

export const INVOICE_STATUSES = ['none', 'partial', 'full'] as const;
export type OrderInvoiceStatus = (typeof INVOICE_STATUSES)[number];

export const orderTypeSchema = z.object({
  id: z.string(),
  key: z.string(),
  name: z.string(),
  is_system: z.boolean(),
  stock_deduction_point: z.enum(DEDUCTION_POINTS),
  invoice_issuance_point: z.enum(ISSUANCE_POINTS),
  requires_delivery: z.boolean(),
  requires_customer: z.boolean(),
  active: z.boolean(),
  position: z.number().int(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type OrderType = z.infer<typeof orderTypeSchema>;

export interface OrderTypeInput {
  key?: string;
  name?: string;
  stock_deduction_point?: DeductionPoint;
  invoice_issuance_point?: IssuancePoint;
  requires_delivery?: boolean;
  requires_customer?: boolean;
  active?: boolean;
  position?: number;
  version?: number;
}

export const orderAddressSchema = z.object({
  address_id: z.string(),
  label: z.string(),
  line1: z.string(),
  line2: z.string(),
  city: z.string(),
  state: z.string(),
  state_code: z.string().nullable(),
  postal_code: z.string(),
  country: z.string(),
});
export type OrderAddress = z.infer<typeof orderAddressSchema>;

export const reservationSchema = z.object({
  id: z.string(),
  qty: z.string(),
  status: z.enum(['active', 'released', 'consumed', 'expired']),
  expires_at: z.string(),
  released_reason: z.string().nullable(),
});
export type Reservation = z.infer<typeof reservationSchema>;

export const orderLineSchema = z.object({
  id: z.string(),
  position: z.number().int(),
  variant_id: z.string(),
  sku: z.string(),
  name: z.string(),
  hsn_code: z.string().nullable(),
  unit: unitRefSchema,
  qty: z.string(),
  unit_price: z.string(),
  standard_price: z.string(),
  price_source: z.string(),
  price_source_ref_id: z.string().nullable(),
  price_overridden: z.boolean(),
  discount_percent: z.string(),
  discount: z.string(),
  tax_rate: z.string(),
  cess_rate: z.string(),
  taxable_value: z.string(),
  cgst: z.string(),
  sgst: z.string(),
  igst: z.string(),
  cess: z.string(),
  tax_total: z.string(),
  line_total: z.string(),
  dispatched_qty: z.string(),
  invoiced_qty: z.string(),
  available: z.string().nullable().optional(),
  reservation: reservationSchema.nullable().optional(),
});
export type OrderLine = z.infer<typeof orderLineSchema>;

export const statusChangeSchema = z.object({
  from_status: z.string().nullable(),
  to_status: z.string(),
  actor: refSchema.nullable(),
  reason: z.string(),
  at: z.string(),
});
export type StatusChange = z.infer<typeof statusChangeSchema>;

export const orderSchema = z.object({
  id: z.string(),
  number: z.string().nullable(),
  draft_ref: z.string(),
  type: typeRefSchema,
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  customer_name: z.string(),
  customer_phone: z.string().nullable(),
  ship_to: orderAddressSchema.nullable(),
  order_date: z.string(),
  required_by_at: z.string().nullable(),
  status: z.enum(ORDER_STATUSES),
  supply_status: z.enum(SUPPLY_STATUSES),
  invoice_status: z.enum(INVOICE_STATUSES),
  late: z.boolean(),
  doc_kind: z.string(),
  place_of_supply_state: z.string(),
  inter_state: z.boolean(),
  pricing_tax_mode: z.string(),
  tax_rule_version: z.string(),
  discount_total: z.string(),
  subtotal: z.string(),
  cgst_total: z.string(),
  sgst_total: z.string(),
  igst_total: z.string(),
  cess_total: z.string(),
  tax_total: z.string(),
  round_off: z.string(),
  grand_total: z.string(),
  notes: z.string(),
  line_count: z.number().int(),
  quotation_id: z.string().nullable().optional(),
  quotation_number: z.string().nullable().optional(),
  created_by: refSchema,
  created_at: z.string(),
  confirmed_by: refSchema.nullable(),
  confirmed_at: z.string().nullable(),
  cancelled_by: refSchema.nullable(),
  cancelled_at: z.string().nullable(),
  cancel_reason: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
  lines: z.array(orderLineSchema).optional(),
  history: z.array(statusChangeSchema).optional(),
});
export type Order = z.infer<typeof orderSchema>;

export interface OrderLineInput {
  id?: string | undefined;
  variant_id: string;
  qty: string;
  unit_price?: string | null | undefined;
  reset_price?: boolean | undefined;
  discount_amount?: string | null | undefined;
  discount_percent?: string | null | undefined;
}

export interface OrderInput {
  order_type_id: string;
  branch_id: string;
  customer_id?: string | null | undefined;
  customer_name?: string | undefined;
  customer_phone?: string | null | undefined;
  ship_to_address_id?: string | null | undefined;
  required_by_at?: string | null | undefined;
  notes?: string | undefined;
  lines: OrderLineInput[];
}

export interface OrderPatch {
  version: number;
  order_type_id?: string | undefined;
  branch_id?: string | undefined;
  customer_id?: string | null | undefined;
  customer_name?: string | undefined;
  customer_phone?: string | null | undefined;
  ship_to_address_id?: string | null | undefined;
  required_by_at?: string | null | undefined;
  notes?: string | undefined;
  lines?: OrderLineInput[] | undefined;
}

export interface ConfirmOrderInput {
  version: number;
  expected_total?: string | undefined;
  override_credit_limit?: boolean | undefined;
}

export interface HandoverPaymentInput {
  payment_mode_id: string;
  amount: string;
  tendered?: string | undefined;
  reference?: string | undefined;
}

export interface HandoverOrderInput {
  version: number;
  payments?: HandoverPaymentInput[];
  notes?: string;
  allow_negative_stock?: boolean;
  override_credit_limit?: boolean;
}

export const ordersKeys = {
  all: ['orders'] as const,
  types: (params?: Readonly<Record<string, string>>) => ['orders', 'types', params ?? {}] as const,
  list: (params: Readonly<Record<string, string>>) => ['orders', 'list', params] as const,
  detail: (id: string) => ['orders', 'detail', id] as const,
};

export const ordersApi = {
  orderTypes: (params?: Readonly<Record<string, string>>): Promise<Page<OrderType>> =>
    apiGetPage('/api/v1/order-types', orderTypeSchema, { page_size: '100', ...params }),

  createOrderType: (input: OrderTypeInput): Promise<OrderType> =>
    apiSend('POST', '/api/v1/order-types', input, orderTypeSchema),

  updateOrderType: (id: string, input: OrderTypeInput): Promise<OrderType> =>
    apiSend('PATCH', `/api/v1/order-types/${id}`, input, orderTypeSchema),

  orders: (params: Readonly<Record<string, string>>): Promise<Page<Order>> =>
    apiGetPage('/api/v1/orders', orderSchema, params),

  order: (id: string): Promise<Order> => apiGet(`/api/v1/orders/${id}`, orderSchema),

  quote: (input: {
    branch_id: string;
    customer_id?: string | null;
    lines: OrderLineInput[];
  }): Promise<Quote> => apiSend('POST', '/api/v1/orders/quote', input, quoteSchema),

  createOrder: (input: OrderInput): Promise<Order> =>
    apiSend('POST', '/api/v1/orders', input, orderSchema),

  updateOrder: (id: string, input: OrderPatch): Promise<Order> =>
    apiSend('PATCH', `/api/v1/orders/${id}`, input, orderSchema),

  deleteOrder: (id: string): Promise<void> => apiSendNoContent('DELETE', `/api/v1/orders/${id}`),

  confirmOrder: (id: string, input: ConfirmOrderInput): Promise<Order> =>
    apiSend('POST', `/api/v1/orders/${id}/confirm`, input, orderSchema),

  startOrder: (id: string, version: number, reason?: string): Promise<Order> =>
    apiSend('POST', `/api/v1/orders/${id}/start`, { version, reason }, orderSchema),

  readyOrder: (id: string, version: number, reason?: string): Promise<Order> =>
    apiSend('POST', `/api/v1/orders/${id}/ready`, { version, reason }, orderSchema),

  cancelOrder: (id: string, version: number, reason: string): Promise<Order> =>
    apiSend('POST', `/api/v1/orders/${id}/cancel`, { version, reason }, orderSchema),

  handoverOrder: (id: string, input: HandoverOrderInput, idempotencyKey: string): Promise<Order> =>
    apiSend('POST', `/api/v1/orders/${id}/handover`, input, orderSchema, {
      headers: { 'Idempotency-Key': idempotencyKey },
    }),

  setSupplyStatus: (
    id: string,
    input: { supply_status: 'uncertain' | 'resolved'; reason: string; version: number },
  ): Promise<Order> => apiSend('POST', `/api/v1/orders/${id}/supply-status`, input, orderSchema),
};
