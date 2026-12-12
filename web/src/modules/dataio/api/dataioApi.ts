import { z } from 'zod';
import {
  apiDownload,
  apiGet,
  apiGetPage,
  apiSend,
  type DownloadedFile,
  type Page,
} from '@/services/api';
import { fileLinkSchema } from '@/services/files/filesApi';

/** Background import and export jobs (tag `data`). */

export const dataKindSchema = z.enum(['products', 'customers', 'price_list_items']);
export type DataKind = z.infer<typeof dataKindSchema>;

export const exportKindSchema = z.enum(['products', 'customers', 'price_list_items', 'report']);
export type ExportKind = z.infer<typeof exportKindSchema>;

export interface KindInfo {
  label: string;
  /** Needed to import (create) this kind. */
  importPermission: string;
  /** Needed to update existing records of this kind. */
  updatePermission: string;
  /** Needed to export this kind. */
  exportPermission: string;
  /** What a row is matched on. */
  matchedBy: string;
}

export const DATA_KINDS: Readonly<Record<DataKind, KindInfo>> = {
  products: {
    label: 'Products',
    importPermission: 'products.product.manage',
    updatePermission: 'products.product.manage',
    exportPermission: 'products.product.view',
    matchedBy:
      'One row per SKU. New SKUs create simple products; existing SKUs (including variants) can be updated.',
  },
  customers: {
    label: 'Customers',
    importPermission: 'customers.customer.create',
    updatePermission: 'customers.customer.edit',
    exportPermission: 'customers.customer.view',
    matchedBy:
      'Matched by code, or by GSTIN when there is no code. Addresses are set on create only.',
  },
  price_list_items: {
    label: 'Price list prices',
    importPermission: 'pricing.price.manage',
    updatePermission: 'pricing.price.manage',
    exportPermission: 'pricing.price.view',
    matchedBy: 'Prices for one price list, matched by SKU.',
  },
};

export const importStatusSchema = z.enum([
  'queued',
  'validating',
  'validated',
  'committing',
  'completed',
  'failed',
]);
export type ImportStatus = z.infer<typeof importStatusSchema>;

export const importJobSchema = z.object({
  id: z.string(),
  kind: dataKindSchema,
  file_id: z.string(),
  filename: z.string(),
  options: z.record(z.string(), z.unknown()),
  status: importStatusSchema,
  mode: z.enum(['skip_duplicates', 'update_existing']).nullable(),
  total_rows: z.number().int(),
  error_rows: z.number().int(),
  create_rows: z.number().int(),
  update_rows: z.number().int(),
  committed_rows: z.number().int(),
  skipped_rows: z.number().int(),
  failed_rows: z.number().int(),
  error: z.string().nullable(),
  created_at: z.string(),
  validated_at: z.string().nullable(),
  commit_started_at: z.string().nullable(),
  completed_at: z.string().nullable(),
});
export type ImportJob = z.infer<typeof importJobSchema>;
export type CommitMode = NonNullable<ImportJob['mode']>;

export const importRowStatusSchema = z.enum(['valid', 'error', 'committed', 'skipped', 'failed']);
export type ImportRowStatus = z.infer<typeof importRowStatusSchema>;

export const importRowSchema = z.object({
  row_no: z.number().int(),
  data: z.record(z.string(), z.string()),
  errors: z.record(z.string(), z.string()),
  status: importRowStatusSchema,
  action: z.enum(['create', 'update']).nullable(),
  target_id: z.string().nullable(),
  message: z.string().nullable(),
});
export type ImportRow = z.infer<typeof importRowSchema>;

export const exportJobSchema = z.object({
  id: z.string(),
  kind: exportKindSchema,
  format: z.enum(['csv', 'xlsx']),
  params: z.record(z.string(), z.unknown()),
  status: z.enum(['queued', 'running', 'completed', 'failed']),
  row_count: z.number().int().nullable(),
  error: z.string().nullable(),
  file_id: z.string().nullable(),
  download: fileLinkSchema.nullable(),
  created_at: z.string(),
  completed_at: z.string().nullable(),
});
export type ExportJob = z.infer<typeof exportJobSchema>;
export type ExportFormat = ExportJob['format'];

export const priceListRefSchema = z.object({
  id: z.string(),
  name: z.string(),
  archived_at: z.string().nullable(),
});

/** An import job is still moving on the worker. */
export const importRunning = (status: ImportStatus) =>
  status === 'queued' || status === 'validating' || status === 'committing';
export const exportRunning = (status: ExportJob['status']) =>
  status === 'queued' || status === 'running';

const id = (value: string) => encodeURIComponent(value);

export const dataioApi = {
  template: (kind: DataKind, format: ExportFormat): Promise<DownloadedFile> =>
    apiDownload(`/api/v1/imports/templates/${kind}`, `${kind}-template.${format}`, { format }),
  imports: (params: Record<string, string>): Promise<Page<ImportJob>> =>
    apiGetPage('/api/v1/imports', importJobSchema, params),
  import: (jobId: string): Promise<ImportJob> =>
    apiGet(`/api/v1/imports/${id(jobId)}`, importJobSchema),
  createImport: (input: { kind: DataKind; file_id: string; options?: Record<string, string> }) =>
    apiSend('POST', '/api/v1/imports', input, importJobSchema),
  rows: (jobId: string, params: Record<string, string>): Promise<Page<ImportRow>> =>
    apiGetPage(`/api/v1/imports/${id(jobId)}/rows`, importRowSchema, params),
  commit: (jobId: string, mode: CommitMode) =>
    apiSend('POST', `/api/v1/imports/${id(jobId)}/commit`, { mode }, importJobSchema),

  exports: (params: Record<string, string>): Promise<Page<ExportJob>> =>
    apiGetPage('/api/v1/exports', exportJobSchema, params),
  export: (jobId: string): Promise<ExportJob> =>
    apiGet(`/api/v1/exports/${id(jobId)}`, exportJobSchema),
  createExport: (input: {
    kind: DataKind;
    format: ExportFormat;
    params?: Record<string, string | boolean>;
  }) => apiSend('POST', '/api/v1/exports', input, exportJobSchema),

  priceLists: () => apiGet('/api/v1/price-lists', z.array(priceListRefSchema)),
};

export const dataKeys = {
  imports: (params: Record<string, string>) => ['dataio', 'imports', params] as const,
  importLists: ['dataio', 'imports'] as const,
  import: (jobId: string) => ['dataio', 'import', jobId] as const,
  rows: (jobId: string, params: Record<string, string>) =>
    ['dataio', 'rows', jobId, params] as const,
  exports: (params: Record<string, string>) => ['dataio', 'exports', params] as const,
  exportLists: ['dataio', 'exports'] as const,
  priceLists: ['pricing', 'price-lists', 'refs'] as const,
};

export function exportJobLabel(job: ExportJob): string {
  if (job.kind === 'report') {
    const key = typeof job.params.report_key === 'string' ? job.params.report_key : '';
    return key === '' ? 'Report' : `Report · ${key.replaceAll('_', ' ')}`;
  }
  return DATA_KINDS[job.kind].label;
}

/** Saves a downloaded file through a temporary link. */
export function saveDownloadedFile(file: DownloadedFile): void {
  const url = URL.createObjectURL(file.blob);
  const link = document.createElement('a');
  link.href = url;
  link.download = file.filename;
  document.body.appendChild(link);
  link.click();
  link.remove();
  setTimeout(() => {
    URL.revokeObjectURL(url);
  }, 1000);
}
