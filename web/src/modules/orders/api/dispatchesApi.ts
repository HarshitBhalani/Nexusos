import { z } from 'zod';
import { invoiceSchema, type Invoice } from '@/modules/billing/api/billingApi';
import { apiGet, apiGetPage, apiSend, type Page } from '@/services/api';

const refSchema = z.object({ id: z.string(), name: z.string() });
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });
const unitRefSchema = z.object({ id: z.string(), code: z.string() });

export const DISPATCH_SUPPLY_STATUSES = [
  'in_transit',
  'supplied',
  'delivery_failed',
  'uncertain',
] as const;
export type DispatchSupplyStatus = (typeof DISPATCH_SUPPLY_STATUSES)[number];

export const dispatchLineSchema = z.object({
  id: z.string(),
  order_id: z.string(),
  order_number: z.string().nullable(),
  order_item_id: z.string(),
  variant_id: z.string(),
  sku: z.string(),
  name: z.string(),
  unit: unitRefSchema,
  qty: z.string(),
});
export type DispatchLine = z.infer<typeof dispatchLineSchema>;

export const dispatchSchema = z.object({
  id: z.string(),
  number: z.string(),
  branch: branchRefSchema,
  business_entity_id: z.string(),
  customer: refSchema,
  place_of_supply_state: z.string(),
  supply_status: z.enum(DISPATCH_SUPPLY_STATUSES),
  stock_posted_at: z.string().nullable(),
  invoice_id: z.string().nullable(),
  invoice_number: z.string().nullable(),
  notes: z.string(),
  line_count: z.number().int(),
  dispatched_by: refSchema,
  dispatched_at: z.string(),
  delivered_by: refSchema.nullable(),
  delivered_at: z.string().nullable(),
  version: z.number().int(),
  lines: z.array(dispatchLineSchema).optional(),
});
export type Dispatch = z.infer<typeof dispatchSchema>;

export interface DispatchLineInput {
  order_id: string;
  order_item_id: string;
  qty: string;
}

export interface DispatchInput {
  branch_id: string;
  lines: DispatchLineInput[];
  notes?: string;
  allow_negative_stock?: boolean;
  override_credit_limit?: boolean;
}

export interface DeliverDispatchInput {
  version: number;
  reason?: string;
  allow_negative_stock?: boolean;
}

export interface EarlyInvoiceInput {
  branch_id: string;
  reason: string;
  lines: DispatchLineInput[];
  override_credit_limit?: boolean;
}

export const dispatchesKeys = {
  all: ['dispatches'] as const,
  list: (params: Readonly<Record<string, string>>) => ['dispatches', 'list', params] as const,
  detail: (id: string) => ['dispatches', 'detail', id] as const,
};

export const dispatchesApi = {
  dispatches: (params: Readonly<Record<string, string>>): Promise<Page<Dispatch>> =>
    apiGetPage('/api/v1/dispatches', dispatchSchema, params),

  dispatch: (id: string): Promise<Dispatch> => apiGet(`/api/v1/dispatches/${id}`, dispatchSchema),

  createDispatch: (input: DispatchInput, idempotencyKey: string): Promise<Dispatch> =>
    apiSend('POST', '/api/v1/dispatches', input, dispatchSchema, {
      headers: { 'Idempotency-Key': idempotencyKey },
    }),

  deliverDispatch: (id: string, input: DeliverDispatchInput): Promise<Dispatch> =>
    apiSend('POST', `/api/v1/dispatches/${id}/deliver`, input, dispatchSchema),

  createEarlyInvoice: (input: EarlyInvoiceInput, idempotencyKey: string): Promise<Invoice> =>
    apiSend('POST', '/api/v1/invoices/early', input, invoiceSchema, {
      headers: { 'Idempotency-Key': idempotencyKey },
    }),
};
