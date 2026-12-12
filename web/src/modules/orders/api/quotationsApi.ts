import { z } from 'zod';
import { quoteSchema, type Quote } from '@/modules/billing/api/billingApi';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';
import {
  orderAddressSchema,
  type Order,
  type OrderLineInput,
  orderSchema,
  statusChangeSchema,
} from './ordersApi';

const refSchema = z.object({ id: z.string(), name: z.string() });
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });
const unitRefSchema = z.object({ id: z.string(), code: z.string() });

export const QUOTATION_STATUSES = [
  'draft',
  'sent',
  'approved',
  'rejected',
  'expired',
  'converted',
] as const;
export type QuotationStatus = (typeof QUOTATION_STATUSES)[number];

export const quotationLineSchema = z.object({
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
  discount_percent: z.string().nullable(),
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
});
export type QuotationLine = z.infer<typeof quotationLineSchema>;

export const quotationSchema = z.object({
  id: z.string(),
  number: z.string().nullable(),
  draft_ref: z.string(),
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  customer_name: z.string(),
  customer_phone: z.string().nullable(),
  ship_to: orderAddressSchema.nullable(),
  quotation_date: z.string(),
  valid_until: z.string(),
  expires_at: z.string(),
  status: z.enum(QUOTATION_STATUSES),
  expired: z.boolean(),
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
  created_by: refSchema,
  created_at: z.string(),
  sent_by: refSchema.nullable(),
  sent_at: z.string().nullable(),
  decided_by: refSchema.nullable(),
  decided_at: z.string().nullable(),
  decision_note: z.string(),
  converted_order_id: z.string().nullable(),
  converted_order_number: z.string().nullable(),
  updated_at: z.string(),
  version: z.number().int(),
  lines: z.array(quotationLineSchema).optional(),
  history: z.array(statusChangeSchema).optional(),
});
export type Quotation = z.infer<typeof quotationSchema>;

export interface QuotationInput {
  branch_id: string;
  customer_id?: string | null | undefined;
  customer_name?: string | undefined;
  customer_phone?: string | null | undefined;
  ship_to_address_id?: string | null | undefined;
  valid_until?: string | null | undefined;
  notes?: string | undefined;
  lines: OrderLineInput[];
}

export interface QuotationPatch {
  version: number;
  branch_id?: string | undefined;
  customer_id?: string | null | undefined;
  customer_name?: string | undefined;
  customer_phone?: string | null | undefined;
  ship_to_address_id?: string | null | undefined;
  valid_until?: string | null | undefined;
  notes?: string | undefined;
  lines?: OrderLineInput[] | undefined;
}

export interface ConvertQuotationInput {
  order_type_id: string;
  ship_to_address_id?: string | null | undefined;
  required_by_at?: string | null | undefined;
  notes?: string | null | undefined;
  version: number;
}

export const quotationsKeys = {
  all: ['quotations'] as const,
  list: (params: Readonly<Record<string, string>>) => ['quotations', 'list', params] as const,
  detail: (id: string) => ['quotations', 'detail', id] as const,
};

export const quotationsApi = {
  quotations: (params: Readonly<Record<string, string>>): Promise<Page<Quotation>> =>
    apiGetPage('/api/v1/quotations', quotationSchema, params),

  quotation: (id: string): Promise<Quotation> =>
    apiGet(`/api/v1/quotations/${id}`, quotationSchema),

  quote: (input: {
    branch_id: string;
    customer_id?: string | null;
    lines: OrderLineInput[];
  }): Promise<Quote> => apiSend('POST', '/api/v1/quotations/quote', input, quoteSchema),

  createQuotation: (input: QuotationInput): Promise<Quotation> =>
    apiSend('POST', '/api/v1/quotations', input, quotationSchema),

  updateQuotation: (id: string, input: QuotationPatch): Promise<Quotation> =>
    apiSend('PATCH', `/api/v1/quotations/${id}`, input, quotationSchema),

  deleteQuotation: (id: string): Promise<void> =>
    apiSendNoContent('DELETE', `/api/v1/quotations/${id}`),

  sendQuotation: (
    id: string,
    input: { version: number; expected_total?: string },
  ): Promise<Quotation> => apiSend('POST', `/api/v1/quotations/${id}/send`, input, quotationSchema),

  approveQuotation: (id: string, version: number, reason?: string): Promise<Quotation> =>
    apiSend('POST', `/api/v1/quotations/${id}/approve`, { version, reason }, quotationSchema),

  rejectQuotation: (id: string, version: number, reason: string): Promise<Quotation> =>
    apiSend('POST', `/api/v1/quotations/${id}/reject`, { version, reason }, quotationSchema),

  convertQuotation: (id: string, input: ConvertQuotationInput): Promise<Order> =>
    apiSend('POST', `/api/v1/quotations/${id}/convert`, input, orderSchema),
};
