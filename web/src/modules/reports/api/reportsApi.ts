import { z } from 'zod';
import { exportJobSchema, type ExportFormat, type ExportJob } from '@/modules/dataio/api/dataioApi';
import { apiGet, apiGetWithMeta, apiSend, type ResponseWithMeta } from '@/services/api';

/** V1 operational & GST reporting framework (tag `reports`). */

export const REPORT_VIEW_PERMISSIONS = [
  'reports.sales.view',
  'reports.gst.view',
  'reports.receivables.view',
  'reports.inventory.view',
] as const;

export const REPORT_PERM = {
  sales: 'reports.sales.view',
  gst: 'reports.gst.view',
  receivables: 'reports.receivables.view',
  inventory: 'reports.inventory.view',
  export: 'reports.report.export',
} as const;

export const columnSpecSchema = z.object({
  key: z.string(),
  label: z.string(),
  type: z.enum(['string', 'date', 'money', 'number', 'integer', 'boolean']),
  align: z.string().optional(),
});
export type ColumnSpec = z.infer<typeof columnSpecSchema>;

export const filterSpecSchema = z.object({
  key: z.string(),
  label: z.string(),
  type: z.enum([
    'branch',
    'customer',
    'group',
    'payment_mode',
    'date',
    'enum',
    'boolean',
    'search',
  ]),
});
export type FilterSpec = z.infer<typeof filterSpecSchema>;

export const reportDefinitionSchema = z.object({
  key: z.string(),
  name: z.string(),
  category: z.string(),
  description: z.string(),
  permission: z.string(),
  branch_scoped: z.boolean(),
  default_sort: z.string(),
  sorts: z.array(z.string()),
  filters: z.array(filterSpecSchema),
  columns: z.array(columnSpecSchema),
});
export type ReportDefinition = z.infer<typeof reportDefinitionSchema>;

export const reportResultSchema = z.object({
  report: reportDefinitionSchema,
  rows: z.array(z.record(z.string(), z.unknown())),
  totals: z.record(z.string(), z.unknown()),
});
export type ReportResult = z.infer<typeof reportResultSchema>;
export type ReportRunPage = ResponseWithMeta<ReportResult>;

export const REPORT_CATEGORY_LABELS: Readonly<Record<string, string>> = {
  sales: 'Sales',
  gst: 'GST & tax',
  receivables: 'Receivables',
  inventory: 'Inventory',
  orders: 'Orders',
};

const enc = (value: string) => encodeURIComponent(value);

export const reportsApi = {
  catalogue: (): Promise<ReportDefinition[]> =>
    apiGet('/api/v1/reports', z.array(reportDefinitionSchema)),
  run: (key: string, params: Record<string, string>): Promise<ReportRunPage> =>
    apiGetWithMeta(`/api/v1/reports/${enc(key)}`, reportResultSchema, params),
  exportReport: (
    key: string,
    format: ExportFormat,
    params: Record<string, string>,
  ): Promise<ExportJob> =>
    apiSend('POST', `/api/v1/reports/${enc(key)}/export`, { format, params }, exportJobSchema),
};

export const reportsKeys = {
  catalogue: ['reports', 'catalogue'] as const,
  run: (key: string, params: Record<string, string>) => ['reports', 'run', key, params] as const,
};
