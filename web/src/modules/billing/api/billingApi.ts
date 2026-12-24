import { z } from 'zod';
import {
  apiClient,
  apiGet,
  apiGetPage,
  apiSend,
  pageMetaSchema,
  parseEnvelope,
  type Page,
  type PageMeta,
} from '@/services/api';

/** Schemas and calls for POS sales, invoices, payment modes, till sessions and credit notes. */

const refSchema = z.object({ id: z.string(), name: z.string() });
export type Ref = z.infer<typeof refSchema>;
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });

export const PAYMENT_MODE_TYPES = ['cash', 'upi', 'card', 'bank', 'cheque', 'other'] as const;

export const paymentModeSchema = z.object({
  id: z.string(),
  name: z.string(),
  type: z.enum(PAYMENT_MODE_TYPES),
  active: z.boolean(),
  position: z.number().int(),
  version: z.number().int(),
});
export type PaymentMode = z.infer<typeof paymentModeSchema>;

const totalsShape = {
  discount_total: z.string(),
  subtotal: z.string(),
  cgst_total: z.string(),
  sgst_total: z.string(),
  igst_total: z.string(),
  cess_total: z.string(),
  tax_total: z.string(),
  round_off: z.string(),
  grand_total: z.string(),
};

export const invoiceLineSchema = z.object({
  position: z.number().int(),
  variant_id: z.string(),
  sku: z.string(),
  name: z.string(),
  hsn_code: z.string().nullable(),
  unit: z.object({ id: z.string(), code: z.string() }),
  qty: z.string(),
  unit_price: z.string(),
  standard_price: z.string(),
  price_source: z.string(),
  price_source_ref_id: z.string().nullable(),
  price_overridden: z.boolean(),
  discount: z.string(),
  returned_qty: z.string(),
  tax_class_id: z.string().nullable(),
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
export type InvoiceLine = z.infer<typeof invoiceLineSchema>;

export const quoteSchema = z.object({
  doc_kind: z.string(),
  invoice_date: z.string(),
  pricing_tax_mode: z.string(),
  place_of_supply_state: z.string(),
  inter_state: z.boolean(),
  declaration: z.string(),
  tax_rule_version: z.string(),
  tax_validation_status: z.string(),
  lines: z.array(invoiceLineSchema),
  ...totalsShape,
});
export type Quote = z.infer<typeof quoteSchema>;

export const COUNTER_STATUSES = ['preparing', 'ready', 'handed_over'] as const;
export type CounterStatus = (typeof COUNTER_STATUSES)[number];

export const invoiceSchema = z.object({
  id: z.string(),
  doc_kind: z.string(),
  channel: z.string(),
  number: z.string().nullable(),
  draft_ref: z.string().optional(),
  status: z.string(),
  business_entity_id: z.string(),
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  customer_name: z.string(),
  customer_phone: z.string().nullable(),
  customer_gstin: z.string().nullable(),
  invoice_date: z.string(),
  due_date: z.string().nullable(),
  supplier_gstin: z.string().nullable(),
  supplier_state: z.string(),
  place_of_supply_state: z.string(),
  inter_state: z.boolean(),
  tax_rule_version: z.string(),
  tax_validation_status: z.string(),
  declaration: z.string(),
  pricing_tax_mode: z.string(),
  amount_paid: z.string(),
  amount_credited: z.string(),
  amount_due: z.string(),
  pos_session_id: z.string().nullable(),
  counter_status: z.enum(COUNTER_STATUSES).nullable(),
  payment_status: z.string(),
  notes: z.string(),
  discarded_at: z.string().nullable().optional(),
  discard_reason: z.string().optional(),
  created_by: refSchema,
  finalised_at: z.string().nullable(),
  created_at: z.string(),
  version: z.number().int(),
  ...totalsShape,
});
export type Invoice = z.infer<typeof invoiceSchema>;

export const invoicePaymentSchema = z.object({
  payment_id: z.string(),
  source: z.string(),
  number: z.string().nullable(),
  payment_mode: refSchema,
  amount: z.string(),
  tendered: z.string().nullable(),
  change: z.string().nullable(),
  reference: z.string(),
  received_on: z.string(),
});
export type InvoicePayment = z.infer<typeof invoicePaymentSchema>;

export const invoiceDetailSchema = invoiceSchema.extend({
  lines: z.array(invoiceLineSchema),
  payments: z.array(invoicePaymentSchema),
  credit_notes: z.array(
    z.object({
      id: z.string(),
      number: z.string(),
      credit_date: z.string(),
      grand_total: z.string(),
      reason: z.string(),
    }),
  ),
});
export type InvoiceDetail = z.infer<typeof invoiceDetailSchema>;

export interface SaleLineInput {
  variant_id: string;
  qty: string;
  unit_price?: string | null | undefined;
  discount_amount?: string | null | undefined;
  discount_percent?: string | null | undefined;
}

export interface QuoteInput {
  branch_id: string;
  customer_id: string | null;
  lines: SaleLineInput[];
}

export interface PaymentInput {
  payment_mode_id: string;
  amount: string;
  tendered?: string | null | undefined;
  reference?: string | undefined;
}

export interface CheckoutInput extends QuoteInput {
  customer_name?: string | undefined;
  customer_phone?: string | null | undefined;
  payments: PaymentInput[];
  expected_total?: string | null | undefined;
  notes?: string | undefined;
  allow_negative_stock?: boolean | undefined;
  override_credit_limit?: boolean | undefined;
  send_to_counter?: boolean | undefined;
}

const modeTotalSchema = z.object({ payment_mode: refSchema, type: z.string(), amount: z.string() });
export type ModeTotal = z.infer<typeof modeTotalSchema>;

export const posSessionSchema = z.object({
  id: z.string(),
  branch: branchRefSchema,
  opened_by: refSchema,
  opened_at: z.string(),
  opening_float: z.string(),
  status: z.enum(['open', 'closed']),
  closed_by: refSchema.nullable(),
  closed_at: z.string().nullable(),
  expected_cash: z.string().nullable(),
  counted_cash: z.string().nullable(),
  cash_difference: z.string().nullable(),
  closing_note: z.string(),
  version: z.number().int(),
});
export type PosSession = z.infer<typeof posSessionSchema>;

export const posSessionDetailSchema = posSessionSchema.extend({
  summary: z.object({
    sales_count: z.number().int(),
    sales_total: z.string(),
    discount_total: z.string(),
    on_account_total: z.string(),
    credit_notes_count: z.number().int(),
    credit_notes_total: z.string(),
    takings: z.array(modeTotalSchema),
    refunds: z.array(modeTotalSchema),
    expected_cash: z.string(),
  }),
});
export type PosSessionDetail = z.infer<typeof posSessionDetailSchema>;

export const counterTicketSchema = z.object({
  invoice_id: z.string(),
  number: z.string(),
  customer_name: z.string(),
  counter_status: z.enum(COUNTER_STATUSES),
  grand_total: z.string(),
  items: z.number().int(),
  created_at: z.string(),
  updated_at: z.string(),
});
export type CounterTicket = z.infer<typeof counterTicketSchema>;

export interface CreditNoteInput {
  reason: string;
  lines: { position: number; qty: string; restock?: boolean }[];
  refunds?: { payment_mode_id: string; amount: string; reference?: string }[];
  /** Refund everything due back to this mode (the server works out the amount). */
  refund_rest_to?: string | undefined;
  refund_reference?: string | undefined;
}

export const creditNoteSchema = z.object({
  id: z.string(),
  number: z.string(),
  invoice: refSchema,
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  pos_session_id: z.string().nullable(),
  credit_date: z.string(),
  reason: z.string(),
  subtotal: z.string(),
  cgst_total: z.string(),
  sgst_total: z.string(),
  igst_total: z.string(),
  cess_total: z.string(),
  tax_total: z.string(),
  round_off: z.string(),
  grand_total: z.string(),
  applied_to_invoice: z.string(),
  refunded: z.string(),
  kept_on_account: z.string(),
  created_by: refSchema,
  created_at: z.string(),
  lines: z
    .array(
      z.object({
        position: z.number().int(),
        invoice_position: z.number().int(),
        variant_id: z.string(),
        sku: z.string(),
        name: z.string(),
        qty: z.string(),
        restock: z.boolean(),
        taxable_value: z.string(),
        tax_total: z.string(),
        line_total: z.string(),
      }),
    )
    .optional(),
  refunds: z
    .array(z.object({ payment_mode: refSchema, amount: z.string(), reference: z.string() }))
    .optional(),
});
export type CreditNote = z.infer<typeof creditNoteSchema>;

export const PAYMENT_SOURCES = ['pos_sale', 'receipt'] as const;

export const PAYMENT_STATUS_VALUES = ['recorded', 'reconciled', 'cancelled'] as const;
export type PaymentStatusValue = (typeof PAYMENT_STATUS_VALUES)[number];

export const paymentSchema = z.object({
  id: z.string(),
  source: z.enum(PAYMENT_SOURCES),
  number: z.string().nullable(),
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  payment_mode: refSchema,
  amount: z.string(),
  tendered: z.string().nullable(),
  received_on: z.string(),
  reference: z.string(),
  notes: z.string(),
  unallocated_amount: z.string(),
  status: z.string(),
  reconciled_at: z.string().nullable().optional(),
  reconcile_reference: z.string().optional(),
  cancelled_at: z.string().nullable().optional(),
  cancel_reason: z.string().optional(),
  created_by: refSchema,
  created_at: z.string(),
  version: z.number().int().optional(),
  allocations: z
    .array(z.object({ invoice: refSchema, amount: z.string(), created_at: z.string() }))
    .optional(),
});
export type Payment = z.infer<typeof paymentSchema>;

export interface ReceiptInput {
  customer_id: string;
  branch_id: string;
  payment_mode_id: string;
  amount: string;
  received_on?: string | undefined;
  reference?: string | undefined;
  notes?: string | undefined;
  allocations: { invoice_id: string; amount: string }[];
}

const invoiceSummarySchema = z.object({ count: z.number().int(), amount_due: z.string() });

export const accountSummarySchema = z.object({
  customer: refSchema,
  opening_balance: z.string(),
  outstanding: z.string(),
  credit_limit: z.string().nullable(),
  credit_days: z.number().int().nullable(),
  available_credit: z.string().nullable(),
  group: z
    .object({
      id: z.string(),
      name: z.string(),
      credit_limit: z.string().nullable(),
      credit_days: z.number().int().nullable(),
      outstanding: z.string(),
      available_credit: z.string().nullable(),
    })
    .nullable(),
  open_invoices: invoiceSummarySchema,
  overdue_invoices: invoiceSummarySchema,
});
export type AccountSummary = z.infer<typeof accountSummarySchema>;

export const LEDGER_DOC_TYPES = [
  'invoice',
  'payment',
  'credit_note',
  'refund',
  'invoice_reversal',
  'payment_reversal',
] as const;

export const ledgerLineSchema = z.object({
  id: z.string(),
  entry_date: z.string(),
  doc_type: z.string(),
  doc_id: z.string(),
  doc_number: z.string(),
  branch: refSchema,
  debit: z.string(),
  credit: z.string(),
  balance: z.string(),
});
export type LedgerLine = z.infer<typeof ledgerLineSchema>;

export const statementSchema = z.object({
  customer: refSchema,
  from: z.string(),
  to: z.string(),
  opening_balance: z.string(),
  entries: z.array(ledgerLineSchema),
  total_debit: z.string(),
  total_credit: z.string(),
  closing_balance: z.string(),
});
export type Statement = z.infer<typeof statementSchema>;

export interface PaymentModeInput {
  name?: string;
  type?: (typeof PAYMENT_MODE_TYPES)[number];
  active?: boolean;
  position?: number;
  version?: number;
}

export interface DraftLineInput {
  order_id: string;
  order_item_id: string;
  qty: string;
}

export interface DraftInvoiceInput {
  branch_id: string;
  due_date?: string | null | undefined;
  notes?: string | undefined;
  lines: DraftLineInput[];
}

export interface DraftInvoicePatch {
  version: number;
  due_date?: string | null | undefined;
  notes?: string | null | undefined;
}

export interface FinaliseInvoiceInput {
  version: number;
  override_credit_limit?: boolean | undefined;
}

export interface DiscardInvoiceInput {
  version: number;
  reason: string;
}

export const CANCELLATION_STATUSES = [
  'requested',
  'review_required',
  'approved',
  'rejected',
  'completed',
] as const;
export type CancellationStatus = (typeof CANCELLATION_STATUSES)[number];

export const invoiceCancellationSchema = z.object({
  id: z.string(),
  invoice_id: z.string(),
  invoice_number: z.string().nullable(),
  channel: z.string(),
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  customer_name: z.string(),
  grand_total: z.string(),
  reason: z.string(),
  status: z.enum(CANCELLATION_STATUSES),
  supply_facts_confirmed: z.record(z.string(), z.unknown()).nullable(),
  decision_note: z.string(),
  requested_by: refSchema,
  requested_at: z.string(),
  reviewed_by: refSchema.nullable(),
  reviewed_at: z.string().nullable(),
  approved_by: refSchema.nullable(),
  approved_at: z.string().nullable(),
  reversal_ledger_entry_id: z.string().nullable(),
  completed_at: z.string().nullable(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type InvoiceCancellation = z.infer<typeof invoiceCancellationSchema>;

export interface CancelInvoiceRequestInput {
  version: number;
  reason: string;
}

export interface ReviewCancellationInput {
  version: number;
  decision_note?: string | undefined;
  supply_facts_confirmed: {
    supply_status: 'not_supplied' | 'supplied';
    goods_recovered: boolean;
    notes?: string;
  };
}

export interface DecisionCancellationInput {
  version: number;
  reason?: string | undefined;
}

export interface AllocatePaymentInput {
  version: number;
  allocations: { invoice_id: string; amount: string }[];
}

export interface CancelPaymentInput {
  version: number;
  reason: string;
}

export interface ReconcilePaymentsInput {
  reference?: string | undefined;
  items: { payment_id: string; version: number; reference?: string | undefined }[];
}

export const reconcileResultSchema = z.object({
  payments: z.array(paymentSchema),
});
export type ReconcileResult = z.infer<typeof reconcileResultSchema>;

export interface StandaloneRefundInput {
  customer_id: string;
  branch_id: string;
  payment_mode_id: string;
  payment_id?: string | null | undefined;
  amount: string;
  refund_date?: string | null | undefined;
  reference?: string | undefined;
  reason: string;
}

export const customerRefundSchema = z.object({
  id: z.string(),
  credit_note_id: z.string().nullable().optional(),
  payment: refSchema.nullable().optional(),
  branch: branchRefSchema,
  customer: refSchema.nullable(),
  payment_mode: refSchema,
  amount: z.string(),
  refund_date: z.string(),
  reference: z.string(),
  reason: z.string(),
  created_by: refSchema,
  created_at: z.string(),
});
export type CustomerRefund = z.infer<typeof customerRefundSchema>;

export const ageingBucketsSchema = z.object({
  current: z.string(),
  days_1_30: z.string(),
  days_31_60: z.string(),
  days_61_90: z.string(),
  days_90_plus: z.string(),
  total_due: z.string(),
});
export type AgeingBuckets = z.infer<typeof ageingBucketsSchema>;

export const customerAgeingRowSchema = ageingBucketsSchema.extend({
  customer: refSchema,
  group: refSchema.nullable().optional(),
  invoice_count: z.number().int(),
  opening_balance: z.string(),
  unallocated_payments: z.string(),
  outstanding: z.string(),
});
export type CustomerAgeingRow = z.infer<typeof customerAgeingRowSchema>;

export const ageingReportSchema = z.object({
  as_of: z.string(),
  totals: ageingBucketsSchema,
  customers: z.array(customerAgeingRowSchema),
});
export type AgeingReport = z.infer<typeof ageingReportSchema>;

export const ageingInvoiceSchema = z.object({
  id: z.string(),
  number: z.string(),
  branch: refSchema,
  invoice_date: z.string(),
  due_date: z.string().nullable(),
  days_past_due: z.number().int(),
  bucket: z.string(),
  grand_total: z.string(),
  amount_due: z.string(),
});
export type AgeingInvoice = z.infer<typeof ageingInvoiceSchema>;

export const customerAgeingSchema = z.object({
  as_of: z.string(),
  summary: customerAgeingRowSchema,
  invoices: z.array(ageingInvoiceSchema),
});
export type CustomerAgeing = z.infer<typeof customerAgeingSchema>;

const id = (value: string) => encodeURIComponent(value);
const withKey = (key: string) => ({ headers: { 'Idempotency-Key': key } });

export const billingApi = {
  paymentModes: (): Promise<PaymentMode[]> =>
    apiGet('/api/v1/payment-modes', z.array(paymentModeSchema)),
  /** Every mode, inactive ones included (settings and filters over past payments). */
  allPaymentModes: (): Promise<PaymentMode[]> =>
    apiGet('/api/v1/payment-modes', z.array(paymentModeSchema), {
      params: { include_inactive: 'true' },
    }),
  createPaymentMode: (input: PaymentModeInput): Promise<PaymentMode> =>
    apiSend('POST', '/api/v1/payment-modes', input, paymentModeSchema),
  updatePaymentMode: (modeId: string, input: PaymentModeInput): Promise<PaymentMode> =>
    apiSend('PATCH', `/api/v1/payment-modes/${id(modeId)}`, input, paymentModeSchema),

  payments: (params: Record<string, string>): Promise<Page<Payment>> =>
    apiGetPage('/api/v1/payments', paymentSchema, params),
  payment: (paymentId: string): Promise<Payment> =>
    apiGet(`/api/v1/payments/${id(paymentId)}`, paymentSchema),
  /** One key per distinct receipt, so a retry is never recorded twice. */
  recordReceipt: (input: ReceiptInput, idempotencyKey: string): Promise<Payment> =>
    apiSend('POST', '/api/v1/payments', input, paymentSchema, withKey(idempotencyKey)),
  allocatePayment: (paymentId: string, input: AllocatePaymentInput): Promise<Payment> =>
    apiSend('POST', `/api/v1/payments/${id(paymentId)}/allocate`, input, paymentSchema),
  cancelPayment: (paymentId: string, input: CancelPaymentInput): Promise<Payment> =>
    apiSend('POST', `/api/v1/payments/${id(paymentId)}/cancel`, input, paymentSchema),
  reconcilePayments: (input: ReconcilePaymentsInput): Promise<ReconcileResult> =>
    apiSend('POST', '/api/v1/payments/reconcile', input, reconcileResultSchema),

  refunds: (params: Record<string, string>): Promise<Page<CustomerRefund>> =>
    apiGetPage('/api/v1/refunds', customerRefundSchema, params),
  refund: (refundId: string): Promise<CustomerRefund> =>
    apiGet(`/api/v1/refunds/${id(refundId)}`, customerRefundSchema),
  issueRefund: (input: StandaloneRefundInput, idempotencyKey: string): Promise<CustomerRefund> =>
    apiSend('POST', '/api/v1/refunds', input, customerRefundSchema, withKey(idempotencyKey)),

  account: (customerId: string): Promise<AccountSummary> =>
    apiGet(`/api/v1/customers/${id(customerId)}/account`, accountSummarySchema),
  ledger: (customerId: string, params: Record<string, string>): Promise<Statement> =>
    apiGet(`/api/v1/customers/${id(customerId)}/ledger`, statementSchema, { params }),
  customerAgeing: (customerId: string, params?: Record<string, string>): Promise<CustomerAgeing> =>
    apiGet(`/api/v1/customers/${id(customerId)}/ageing`, customerAgeingSchema, { params }),
  ageingPage: async (
    params: Record<string, string>,
  ): Promise<{ report: AgeingReport; meta: PageMeta }> => {
    const response = await apiClient.get<unknown>('/api/v1/receivables/ageing', { params });
    const report = parseEnvelope(response, ageingReportSchema);
    const body = response.data as { meta?: unknown } | null;
    const meta = pageMetaSchema.parse(body?.meta);
    return { report, meta };
  },

  quote: (input: QuoteInput): Promise<Quote> =>
    apiSend('POST', '/api/v1/pos/quote', input, quoteSchema),
  /** The key stays the same for every retry of one sale, so it is recorded once. */
  checkout: (input: CheckoutInput, idempotencyKey: string): Promise<InvoiceDetail> =>
    apiSend('POST', '/api/v1/pos/checkout', input, invoiceDetailSchema, withKey(idempotencyKey)),

  invoices: (params: Record<string, string>): Promise<Page<Invoice>> =>
    apiGetPage('/api/v1/invoices', invoiceSchema, params),
  invoice: (invoiceId: string): Promise<InvoiceDetail> =>
    apiGet(`/api/v1/invoices/${id(invoiceId)}`, invoiceDetailSchema),
  createDraftInvoice: (input: DraftInvoiceInput): Promise<InvoiceDetail> =>
    apiSend('POST', '/api/v1/invoices', input, invoiceDetailSchema),
  updateDraftInvoice: (invoiceId: string, input: DraftInvoicePatch): Promise<InvoiceDetail> =>
    apiSend('PATCH', `/api/v1/invoices/${id(invoiceId)}`, input, invoiceDetailSchema),
  finaliseInvoice: (
    invoiceId: string,
    input: FinaliseInvoiceInput,
    idempotencyKey: string,
  ): Promise<InvoiceDetail> =>
    apiSend(
      'POST',
      `/api/v1/invoices/${id(invoiceId)}/finalise`,
      input,
      invoiceDetailSchema,
      withKey(idempotencyKey),
    ),
  discardInvoice: (invoiceId: string, input: DiscardInvoiceInput): Promise<InvoiceDetail> =>
    apiSend('POST', `/api/v1/invoices/${id(invoiceId)}/discard`, input, invoiceDetailSchema),
  requestCancellation: (
    invoiceId: string,
    input: CancelInvoiceRequestInput,
  ): Promise<InvoiceCancellation> =>
    apiSend('POST', `/api/v1/invoices/${id(invoiceId)}/cancel`, input, invoiceCancellationSchema),

  cancellations: (params: Record<string, string>): Promise<Page<InvoiceCancellation>> =>
    apiGetPage('/api/v1/invoice-cancellations', invoiceCancellationSchema, params),
  cancellation: (cancellationId: string): Promise<InvoiceCancellation> =>
    apiGet(`/api/v1/invoice-cancellations/${id(cancellationId)}`, invoiceCancellationSchema),
  reviewCancellation: (
    cancellationId: string,
    input: ReviewCancellationInput,
  ): Promise<InvoiceCancellation> =>
    apiSend(
      'POST',
      `/api/v1/invoice-cancellations/${id(cancellationId)}/review`,
      input,
      invoiceCancellationSchema,
    ),
  approveCancellation: (
    cancellationId: string,
    input: DecisionCancellationInput,
  ): Promise<InvoiceCancellation> =>
    apiSend(
      'POST',
      `/api/v1/invoice-cancellations/${id(cancellationId)}/approve`,
      input,
      invoiceCancellationSchema,
    ),
  rejectCancellation: (
    cancellationId: string,
    input: DecisionCancellationInput,
  ): Promise<InvoiceCancellation> =>
    apiSend(
      'POST',
      `/api/v1/invoice-cancellations/${id(cancellationId)}/reject`,
      input,
      invoiceCancellationSchema,
    ),

  currentSession: (branchId: string): Promise<PosSessionDetail | null> =>
    apiGet('/api/v1/pos/sessions/current', posSessionDetailSchema.nullable(), {
      params: { branch_id: branchId },
    }),
  session: (sessionId: string): Promise<PosSessionDetail> =>
    apiGet(`/api/v1/pos/sessions/${id(sessionId)}`, posSessionDetailSchema),
  sessions: (params: Record<string, string>): Promise<Page<PosSession>> =>
    apiGetPage('/api/v1/pos/sessions', posSessionSchema, params),
  openSession: (branchId: string, openingFloat: string): Promise<PosSessionDetail> =>
    apiSend(
      'POST',
      '/api/v1/pos/sessions',
      { branch_id: branchId, opening_float: openingFloat },
      posSessionDetailSchema,
    ),
  closeSession: (
    sessionId: string,
    input: { counted_cash: string; note: string; version: number },
  ): Promise<PosSessionDetail> =>
    apiSend('POST', `/api/v1/pos/sessions/${id(sessionId)}/close`, input, posSessionDetailSchema),

  counterBoard: (branchId: string): Promise<CounterTicket[]> =>
    apiGet('/api/v1/pos/counter-board', z.array(counterTicketSchema), {
      params: { branch_id: branchId },
    }),
  setCounterStatus: (invoiceId: string, status: 'ready' | 'handed_over'): Promise<CounterTicket> =>
    apiSend(
      'POST',
      `/api/v1/invoices/${id(invoiceId)}/counter-status`,
      { counter_status: status },
      counterTicketSchema,
    ),

  issueCreditNote: (
    invoiceId: string,
    input: CreditNoteInput,
    idempotencyKey: string,
  ): Promise<CreditNote> =>
    apiSend(
      'POST',
      `/api/v1/invoices/${id(invoiceId)}/credit-notes`,
      input,
      creditNoteSchema,
      withKey(idempotencyKey),
    ),
  creditNotes: (params: Record<string, string>): Promise<Page<CreditNote>> =>
    apiGetPage('/api/v1/credit-notes', creditNoteSchema, params),
  creditNote: (creditNoteId: string): Promise<CreditNote> =>
    apiGet(`/api/v1/credit-notes/${id(creditNoteId)}`, creditNoteSchema),
};

export const billingKeys = {
  all: ['billing'] as const,
  paymentModes: ['billing', 'payment-modes'] as const,
  allPaymentModes: ['billing', 'payment-modes', 'all'] as const,
  quote: (input: QuoteInput) => ['billing', 'quote', input] as const,
  invoices: (params: Record<string, string>) => ['billing', 'invoices', params] as const,
  invoice: (invoiceId: string) => ['billing', 'invoice', invoiceId] as const,
  cancellations: (params: Record<string, string>) => ['billing', 'cancellations', params] as const,
  cancellation: (cancellationId: string) => ['billing', 'cancellation', cancellationId] as const,
  refunds: (params: Record<string, string>) => ['billing', 'refunds', params] as const,
  refund: (refundId: string) => ['billing', 'refund', refundId] as const,
  ageing: (params: Record<string, string>) => ['billing', 'ageing', params] as const,
  customerAgeing: (customerId: string, params: Record<string, string>) =>
    ['billing', 'customer-ageing', customerId, params] as const,
  currentSession: (branchId: string) => ['billing', 'session', 'current', branchId] as const,
  session: (sessionId: string) => ['billing', 'session', sessionId] as const,
  sessions: (params: Record<string, string>) => ['billing', 'sessions', params] as const,
  counterBoard: (branchId: string) => ['billing', 'counter', branchId] as const,
  creditNotes: (params: Record<string, string>) => ['billing', 'credit-notes', params] as const,
  creditNote: (creditNoteId: string) => ['billing', 'credit-note', creditNoteId] as const,
  payments: (params: Record<string, string>) => ['billing', 'payments', params] as const,
  payment: (paymentId: string) => ['billing', 'payment', paymentId] as const,
  account: (customerId: string) => ['billing', 'account', customerId] as const,
  ledger: (customerId: string, params: Record<string, string>) =>
    ['billing', 'ledger', customerId, params] as const,
};

export const BILLING_PERM = {
  sell: 'pos.sale.create',
  sessionManage: 'pos.session.manage',
  discount: 'pos.discount.apply',
  priceOverride: 'pos.price.override',
  creditNote: 'billing.credit_note.create',
  creditOverride: 'billing.credit.override',
  invoiceView: 'billing.invoice.view',
  invoiceManage: 'billing.invoice.manage',
  invoiceCancel: 'billing.invoice.cancel',
  invoiceReview: 'billing.invoice.review',
  paymentView: 'billing.payment.view',
  paymentRecord: 'billing.payment.record',
  paymentCancel: 'billing.payment.cancel',
  paymentReconcile: 'billing.payment.reconcile',
  paymentModeManage: 'billing.payment_mode.manage',
  refundCreate: 'billing.refund.create',
  ledgerView: 'receivables.ledger.view',
} as const;
