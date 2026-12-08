import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';

/** Schemas and calls for stock levels, movements and stock documents (tag `inventory`). */

const refSchema = z.object({ id: z.string(), name: z.string() });
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });
export type BranchRef = z.infer<typeof branchRefSchema>;

export const variantRefSchema = z.object({
  id: z.string(),
  sku: z.string(),
  name: z.string(),
  product_id: z.string(),
  product_name: z.string(),
  unit: z.object({ code: z.string(), decimals_allowed: z.number().int() }),
});
export type VariantRef = z.infer<typeof variantRefSchema>;

export const stockLevelSchema = z.object({
  branch: branchRefSchema,
  variant: variantRefSchema,
  on_hand: z.string(),
  reserved: z.string(),
  available: z.string(),
  reorder_level: z.string().nullable(),
  low_stock: z.boolean(),
  updated_at: z.string().nullable(),
});
export type StockLevel = z.infer<typeof stockLevelSchema>;

export const MOVEMENT_TYPES = [
  'opening',
  'sale',
  'sale_return',
  'dispatch',
  'delivery',
  'handover',
  'adjustment',
  'transfer_out',
  'transfer_in',
  'damage',
  'production_in',
  'production_out',
] as const;
export type MovementType = (typeof MOVEMENT_TYPES)[number];

export const movementSchema = z.object({
  id: z.string(),
  occurred_at: z.string(),
  branch: branchRefSchema,
  variant: variantRefSchema,
  type: z.string(),
  qty: z.string(),
  balance_after: z.string(),
  source: z.object({ type: z.string(), id: z.string(), number: z.string().nullable() }),
  posted_by: refSchema.nullable(),
});
export type Movement = z.infer<typeof movementSchema>;

export const DOC_TYPES = [
  'opening',
  'adjustment',
  'damage',
  'production',
  'transfer',
  'request',
] as const;
export const docTypeSchema = z.enum(DOC_TYPES);
export type DocType = z.infer<typeof docTypeSchema>;

export const DOC_STATUSES = [
  'draft',
  'posted',
  'in_transit',
  'received',
  'submitted',
  'fulfilled',
  'rejected',
  'cancelled',
] as const;
export const docStatusSchema = z.enum(DOC_STATUSES);
export type DocStatus = z.infer<typeof docStatusSchema>;

const docRefSchema = z.object({
  id: z.string(),
  number: z.string().nullable(),
  status: z.string(),
});

export const docLineSchema = z.object({
  id: z.string(),
  position: z.number().int(),
  variant: variantRefSchema,
  qty: z.string(),
  direction: z.enum(['in', 'out']),
  note: z.string(),
});
export type DocLine = z.infer<typeof docLineSchema>;

export const stockDocumentSchema = z.object({
  id: z.string(),
  type: docTypeSchema,
  number: z.string().nullable(),
  draft_ref: z.string(),
  branch: branchRefSchema,
  to_branch: branchRefSchema.nullable(),
  document_date: z.string(),
  status: docStatusSchema,
  reason: z.string(),
  notes: z.string(),
  decision_note: z.string(),
  request: docRefSchema.nullable(),
  fulfilment: docRefSchema.nullable(),
  line_count: z.number().int(),
  lines: z.array(docLineSchema).optional(),
  created_by: refSchema,
  created_at: z.string(),
  posted_by: refSchema.nullable(),
  posted_at: z.string().nullable(),
  received_by: refSchema.nullable(),
  received_at: z.string().nullable(),
  decided_by: refSchema.nullable(),
  decided_at: z.string().nullable(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type StockDocument = z.infer<typeof stockDocumentSchema>;

export interface DocLineInput {
  variant_id: string;
  qty: string;
  direction?: 'in' | 'out' | undefined;
  note?: string | undefined;
}

export interface DocumentInput {
  type: DocType;
  branch_id: string;
  to_branch_id?: string | null | undefined;
  document_date?: string | undefined;
  reason?: string | undefined;
  notes?: string | undefined;
  lines: DocLineInput[];
}

export interface DocumentPatch {
  to_branch_id?: string | null | undefined;
  document_date?: string | undefined;
  reason?: string | undefined;
  notes?: string | undefined;
  lines?: DocLineInput[] | undefined;
  version: number;
}

/** One line of a NEGATIVE_STOCK_WARNING or INSUFFICIENT_STOCK error. */
export const shortageSchema = z.object({
  sku: z.string(),
  name: z.string(),
  on_hand: z.string(),
  requested: z.string(),
});
export type Shortage = z.infer<typeof shortageSchema>;

/** Shortage lines from an error's details, or an empty list. */
export function shortagesOf(details: Record<string, unknown> | undefined): Shortage[] {
  const parsed = z.array(shortageSchema).safeParse(details?.lines);
  return parsed.success ? parsed.data : [];
}

const id = (value: string) => encodeURIComponent(value);
const doc = (docId: string, action = '') =>
  `/api/v1/stock-documents/${id(docId)}${action === '' ? '' : `/${action}`}`;

export const inventoryApi = {
  stock: (params: Record<string, string>): Promise<Page<StockLevel>> =>
    apiGetPage('/api/v1/inventory/stock', stockLevelSchema, params),
  variantStock: (variantId: string): Promise<StockLevel[]> =>
    apiGet(`/api/v1/inventory/variants/${id(variantId)}/stock`, z.array(stockLevelSchema)),
  movements: (params: Record<string, string>): Promise<Page<Movement>> =>
    apiGetPage('/api/v1/inventory/movements', movementSchema, params),
  setReorderLevels: (
    branchId: string,
    items: { variant_id: string; reorder_level: string | null }[],
  ): Promise<void> =>
    apiSendNoContent('PUT', '/api/v1/inventory/reorder-levels', { branch_id: branchId, items }),

  documents: (params: Record<string, string>): Promise<Page<StockDocument>> =>
    apiGetPage('/api/v1/stock-documents', stockDocumentSchema, params),
  document: (docId: string): Promise<StockDocument> => apiGet(doc(docId), stockDocumentSchema),
  create: (input: DocumentInput): Promise<StockDocument> =>
    apiSend('POST', '/api/v1/stock-documents', input, stockDocumentSchema),
  update: (docId: string, patch: DocumentPatch): Promise<StockDocument> =>
    apiSend('PATCH', doc(docId), patch, stockDocumentSchema),
  remove: (docId: string): Promise<void> => apiSendNoContent('DELETE', doc(docId)),
  post: (docId: string, allowNegative = false): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'post'), { allow_negative: allowNegative }, stockDocumentSchema),
  dispatch: (docId: string, allowNegative = false): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'dispatch'), { allow_negative: allowNegative }, stockDocumentSchema),
  receive: (docId: string): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'receive'), undefined, stockDocumentSchema),
  submit: (docId: string): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'submit'), undefined, stockDocumentSchema),
  cancel: (docId: string): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'cancel'), undefined, stockDocumentSchema),
  /** Drafts a transfer from the supplying branch; returns that transfer. */
  fulfil: (docId: string): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'fulfil'), undefined, stockDocumentSchema),
  reject: (docId: string, reason: string): Promise<StockDocument> =>
    apiSend('POST', doc(docId, 'reject'), { reason }, stockDocumentSchema),
};

export const inventoryKeys = {
  all: ['inventory'] as const,
  stock: (params: Record<string, string>) => ['inventory', 'stock', params] as const,
  variantStock: (variantId: string) => ['inventory', 'variant-stock', variantId] as const,
  movements: (params: Record<string, string>) => ['inventory', 'movements', params] as const,
  documents: (params: Record<string, string>) => ['inventory', 'documents', params] as const,
  document: (docId: string) => ['inventory', 'document', docId] as const,
};
