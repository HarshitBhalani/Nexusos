import { z } from 'zod';
import {
  apiClient,
  apiDownload,
  apiGet,
  apiSend,
  apiSendNoContent,
  type DownloadedFile,
} from '@/services/api';

/** Print templates, immutable versions, HTML preview and server PDF (tag `printing`). */

export const PRINT_PERM = {
  view: 'printing.template.view',
  manage: 'printing.template.manage',
} as const;

export const DOC_TYPES = [
  'invoice',
  'pos_receipt',
  'order',
  'quotation',
  'payment',
  'credit_note',
  'statement',
] as const;
export type PrintDocType = (typeof DOC_TYPES)[number];

export const PAPERS = ['a4p', 'a4l', 't58', 't80'] as const;
export type PrintPaper = (typeof PAPERS)[number];

export const DOC_TYPE_LABELS: Readonly<Record<PrintDocType, string>> = {
  invoice: 'Invoice',
  pos_receipt: 'POS receipt',
  order: 'Bulk order',
  quotation: 'Quotation',
  payment: 'Payment receipt',
  credit_note: 'Credit note',
  statement: 'Customer statement',
};

export const PAPER_LABELS: Readonly<Record<PrintPaper, string>> = {
  a4p: 'A4 Portrait',
  a4l: 'A4 Landscape',
  t58: '58mm Thermal',
  t80: '80mm Thermal',
};

export const printTemplateConfigSchema = z.object({
  header_title: z.string(),
  show_logo: z.boolean(),
  show_gstin: z.boolean(),
  show_hsn: z.boolean(),
  show_tax_breakup: z.boolean(),
  show_qr: z.boolean(),
  footer_text: z.string(),
  accent_color: z.string().optional(),
});
export type PrintTemplateConfig = z.infer<typeof printTemplateConfigSchema>;

export const printTemplateSchema = z.object({
  id: z.string(),
  doc_type: z.enum(DOC_TYPES),
  paper: z.enum(PAPERS),
  name: z.string(),
  is_default: z.boolean(),
  current_version: z.number().int(),
  created_by: z.string().nullable(),
  created_at: z.string(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type PrintTemplate = z.infer<typeof printTemplateSchema>;

export const printTemplateDetailSchema = printTemplateSchema.extend({
  config: printTemplateConfigSchema,
});
export type PrintTemplateDetail = z.infer<typeof printTemplateDetailSchema>;

export const printTemplateVersionSchema = z.object({
  id: z.string(),
  template_id: z.string(),
  version: z.number().int(),
  config: printTemplateConfigSchema,
  created_by: z.string().nullable(),
  created_at: z.string(),
});
export type PrintTemplateVersion = z.infer<typeof printTemplateVersionSchema>;

export interface CreatePrintTemplateInput {
  doc_type: PrintDocType;
  paper: PrintPaper;
  name: string;
  is_default: boolean;
  config: PrintTemplateConfig;
}

export interface UpdatePrintTemplateInput {
  version: number;
  name?: string;
  paper?: PrintPaper;
  is_default?: boolean;
  config?: PrintTemplateConfig;
}

const enc = (value: string) => encodeURIComponent(value);

function buildRenderQuery(templateId?: string, version?: number): Record<string, string> {
  const params: Record<string, string> = {};
  if (templateId !== undefined && templateId !== '') {
    params.template = templateId;
  }
  if (version !== undefined) {
    params.version = String(version);
  }
  return params;
}

export const printingApi = {
  templates: (docType?: string): Promise<PrintTemplate[]> =>
    apiGet(
      '/api/v1/print-templates',
      z.array(printTemplateSchema),
      docType !== undefined && docType !== '' ? { params: { doc_type: docType } } : undefined,
    ),
  template: (id: string): Promise<PrintTemplateDetail> =>
    apiGet(`/api/v1/print-templates/${enc(id)}`, printTemplateDetailSchema),
  createTemplate: (input: CreatePrintTemplateInput): Promise<PrintTemplateDetail> =>
    apiSend('POST', '/api/v1/print-templates', input, printTemplateDetailSchema),
  updateTemplate: (id: string, input: UpdatePrintTemplateInput): Promise<PrintTemplateDetail> =>
    apiSend('PATCH', `/api/v1/print-templates/${enc(id)}`, input, printTemplateDetailSchema),
  duplicateTemplate: (id: string, name?: string): Promise<PrintTemplateDetail> =>
    apiSend(
      'POST',
      `/api/v1/print-templates/${enc(id)}/duplicate`,
      name === undefined || name === '' ? {} : { name },
      printTemplateDetailSchema,
    ),
  setDefault: (id: string): Promise<PrintTemplateDetail> =>
    apiSend(
      'POST',
      `/api/v1/print-templates/${enc(id)}/set-default`,
      {},
      printTemplateDetailSchema,
    ),
  deleteTemplate: (id: string): Promise<void> =>
    apiSendNoContent('DELETE', `/api/v1/print-templates/${enc(id)}`),
  versions: (id: string): Promise<PrintTemplateVersion[]> =>
    apiGet(`/api/v1/print-templates/${enc(id)}/versions`, z.array(printTemplateVersionSchema)),
  renderHTML: async (
    docType: PrintDocType,
    id: string,
    templateId?: string,
    version?: number,
  ): Promise<string> => {
    const response = await apiClient.get<string>(
      `/api/v1/print/render/${enc(docType)}/${enc(id)}`,
      { params: buildRenderQuery(templateId, version), responseType: 'text' },
    );
    return typeof response.data === 'string' ? response.data : '';
  },
  downloadPDF: (
    docType: PrintDocType,
    id: string,
    fallbackName: string,
    templateId?: string,
    version?: number,
  ): Promise<DownloadedFile> =>
    apiDownload(
      `/api/v1/print/pdf/${enc(docType)}/${enc(id)}`,
      fallbackName,
      buildRenderQuery(templateId, version),
    ),
};

export const printingKeys = {
  templates: (docType?: string) => ['printing', 'templates', docType ?? 'all'] as const,
  allTemplates: ['printing', 'templates'] as const,
  template: (id: string) => ['printing', 'template', id] as const,
  versions: (id: string) => ['printing', 'versions', id] as const,
  renderHtml: (docType: PrintDocType, id: string, templateId?: string, version?: number) =>
    ['printing', 'render', docType, id, templateId ?? 'default', version ?? 'latest'] as const,
};
