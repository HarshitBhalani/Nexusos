import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, type Page } from '@/services/api';

/** Financial years, accounting periods and year-end closing (tag `finance`). */

export const FINANCE_PERM = {
  view: 'finance.period.view',
  lock: 'finance.period.lock',
  reopen: 'finance.period.reopen',
  close: 'finance.fy.close',
} as const;

export const userRefSchema = z.object({
  id: z.string(),
  name: z.string(),
});
export type UserRef = z.infer<typeof userRefSchema>;

export const fyStatusSchema = z.enum(['open', 'closing', 'closed']);
export type FYStatus = z.infer<typeof fyStatusSchema>;

export const periodStatusSchema = z.enum(['open', 'locked']);
export type PeriodStatus = z.infer<typeof periodStatusSchema>;

export const closingStatusSchema = z.enum(['queued', 'running', 'completed', 'failed']);
export type ClosingStatus = z.infer<typeof closingStatusSchema>;

export const accountingPeriodSchema = z.object({
  id: z.string(),
  fy_id: z.string(),
  name: z.string(),
  period_no: z.number().int(),
  start_date: z.string(),
  end_date: z.string(),
  status: periodStatusSchema,
  locked_by: userRefSchema.nullable(),
  locked_at: z.string().nullable(),
  lock_reason: z.string(),
  reopened_by: userRefSchema.nullable(),
  reopened_at: z.string().nullable(),
  reopen_reason: z.string(),
  version: z.number().int(),
});
export type AccountingPeriod = z.infer<typeof accountingPeriodSchema>;

export const fyClosingSchema = z.object({
  id: z.string(),
  fy_id: z.string(),
  status: closingStatusSchema,
  started_by: userRefSchema,
  started_at: z.string(),
  completed_at: z.string().nullable(),
  error: z.string().optional(),
  carry_forward_count: z.number().int(),
  total_receivables: z.string(),
  summary: z.unknown(),
});
export type FYClosing = z.infer<typeof fyClosingSchema>;

export const financialYearSchema = z.object({
  id: z.string(),
  name: z.string(),
  start_date: z.string(),
  end_date: z.string(),
  status: fyStatusSchema,
  open_periods: z.number().int(),
  locked_periods: z.number().int(),
  closed_by: userRefSchema.nullable(),
  closed_at: z.string().nullable(),
  reopened_by: userRefSchema.nullable(),
  reopened_at: z.string().nullable(),
  created_at: z.string(),
  version: z.number().int(),
});
export type FinancialYear = z.infer<typeof financialYearSchema>;

export const financialYearDetailSchema = financialYearSchema.extend({
  periods: z.array(accountingPeriodSchema),
  latest_closing: fyClosingSchema.nullable(),
});
export type FinancialYearDetail = z.infer<typeof financialYearDetailSchema>;

export const customerClosingBalanceSchema = z.object({
  customer_id: z.string(),
  customer_name: z.string(),
  closing_balance: z.string(),
});
export type CustomerClosingBalance = z.infer<typeof customerClosingBalanceSchema>;

export const closingSummarySchema = z.object({
  invoice_count: z.number().int(),
  draft_invoice_count: z.number().int(),
  taxable_sales: z.string(),
  tax_collected: z.string(),
  credit_notes_total: z.string(),
  receipts_total: z.string(),
  refunds_total: z.string(),
  invoice_reversals_total: z.string(),
  payment_reversals_total: z.string(),
  carry_forward_count: z.number().int(),
  total_receivables: z.string(),
  balances: z.array(customerClosingBalanceSchema),
});
export type ClosingSummary = z.infer<typeof closingSummarySchema>;

export const closingReportSchema = z.object({
  financial_year: financialYearSchema,
  closing: fyClosingSchema.nullable(),
  summary: closingSummarySchema,
  is_preview: z.boolean(),
});
export type ClosingReport = z.infer<typeof closingReportSchema>;

export interface CreateFYInput {
  name?: string;
  start_year?: number;
  start_date?: string;
  end_date?: string;
}

const enc = (value: string) => encodeURIComponent(value);

export const financeApi = {
  financialYears: (params: Record<string, string>): Promise<Page<FinancialYear>> =>
    apiGetPage('/api/v1/financial-years', financialYearSchema, params),
  financialYear: (id: string): Promise<FinancialYearDetail> =>
    apiGet(`/api/v1/financial-years/${enc(id)}`, financialYearDetailSchema),
  createFinancialYear: (input: CreateFYInput): Promise<FinancialYearDetail> =>
    apiSend('POST', '/api/v1/financial-years', input, financialYearDetailSchema),
  updateFinancialYear: (
    id: string,
    input: { version: number; name: string },
  ): Promise<FinancialYearDetail> =>
    apiSend('PATCH', `/api/v1/financial-years/${enc(id)}`, input, financialYearDetailSchema),
  generatePeriods: (id: string): Promise<FinancialYearDetail> =>
    apiSend(
      'POST',
      `/api/v1/financial-years/${enc(id)}/generate-periods`,
      {},
      financialYearDetailSchema,
    ),
  closeFinancialYear: (id: string, version: number): Promise<FYClosing> =>
    apiSend('POST', `/api/v1/financial-years/${enc(id)}/close`, { version }, fyClosingSchema),
  reopenFinancialYear: (
    id: string,
    input: { version: number; reason: string },
  ): Promise<FinancialYearDetail> =>
    apiSend('POST', `/api/v1/financial-years/${enc(id)}/reopen`, input, financialYearDetailSchema),
  closingReport: (id: string): Promise<ClosingReport> =>
    apiGet(`/api/v1/financial-years/${enc(id)}/closing-report`, closingReportSchema),
  lockPeriod: (
    id: string,
    input: { version: number; reason?: string },
  ): Promise<AccountingPeriod> =>
    apiSend(
      'POST',
      `/api/v1/periods/${enc(id)}/lock`,
      { version: input.version, reason: input.reason ?? '' },
      accountingPeriodSchema,
    ),
  reopenPeriod: (
    id: string,
    input: { version: number; reason: string },
  ): Promise<AccountingPeriod> =>
    apiSend('POST', `/api/v1/periods/${enc(id)}/reopen`, input, accountingPeriodSchema),
};

export const financeKeys = {
  fyLists: ['finance', 'fy'] as const,
  financialYears: (params: Record<string, string>) => ['finance', 'fy', params] as const,
  financialYear: (id: string) => ['finance', 'fy', 'detail', id] as const,
  closingReport: (id: string) => ['finance', 'fy', 'closing-report', id] as const,
};
