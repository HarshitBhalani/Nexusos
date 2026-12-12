import { z } from 'zod';
import { apiGet, apiSend, apiUploadSigned } from '@/services/api';

/** Signed uploads and downloads (tag `files`): upload-url → PUT bytes → confirm. */

export const fileKindSchema = z.enum([
  'product_image',
  'import',
  'export',
  'delivery_proof',
  'delivery_signature',
]);
export type FileKind = z.infer<typeof fileKindSchema>;

export const storedFileSchema = z.object({
  id: z.string(),
  kind: fileKindSchema,
  filename: z.string(),
  content_type: z.string(),
  size_bytes: z.number().int(),
  status: z.enum(['pending', 'ready']),
  width: z.number().int().nullable(),
  height: z.number().int().nullable(),
  created_at: z.string(),
  confirmed_at: z.string().nullable(),
});
export type StoredFile = z.infer<typeof storedFileSchema>;

export const fileLinkSchema = z.object({ url: z.string(), expires_at: z.string() });
export type FileLink = z.infer<typeof fileLinkSchema>;

const uploadSchema = z.object({
  file: storedFileSchema,
  method: z.literal('PUT'),
  url: z.string(),
  headers: z.record(z.string(), z.string()),
  expires_at: z.string(),
});

export type UploadKind = 'product_image' | 'import' | 'delivery_proof' | 'delivery_signature';

/** Limits the server enforces; checked here first so users hear about them before uploading. */
export const UPLOAD_LIMITS: Readonly<Record<UploadKind, { maxBytes: number; accept: string }>> = {
  product_image: { maxBytes: 5 << 20, accept: 'image/jpeg,image/png' },
  delivery_proof: { maxBytes: 5 << 20, accept: 'image/jpeg,image/png' },
  delivery_signature: { maxBytes: 5 << 20, accept: 'image/jpeg,image/png' },
  import: {
    maxBytes: 10 << 20,
    accept: '.csv,.xlsx,text/csv,application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
  },
};

/** The type to declare. Browsers often report CSV as Excel or nothing; the server sniffs anyway. */
export function declaredType(kind: UploadKind, file: File): string {
  if (kind === 'import') {
    const name = file.name.toLowerCase();
    if (name.endsWith('.xlsx')) {
      return 'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet';
    }
    if (name.endsWith('.csv')) {
      return 'text/csv';
    }
  }
  return file.type === '' ? 'application/octet-stream' : file.type;
}

/** Client-side check of size and type; null when fine. */
export function uploadProblem(kind: UploadKind, file: File): string | null {
  const limit = UPLOAD_LIMITS[kind];
  if (file.size === 0) {
    return 'The file is empty.';
  }
  if (file.size > limit.maxBytes) {
    return `The file is larger than ${String(limit.maxBytes >> 20)} MB.`;
  }
  if (
    (kind === 'product_image' || kind === 'delivery_proof' || kind === 'delivery_signature') &&
    file.type !== 'image/jpeg' &&
    file.type !== 'image/png'
  ) {
    return 'Use a JPEG or PNG image.';
  }
  if (kind === 'import' && !/\.(csv|xlsx)$/i.test(file.name)) {
    return 'Use a CSV or Excel (.xlsx) file. Save older .xls files as .xlsx first.';
  }
  return null;
}

/** Runs the whole upload and returns the confirmed (ready) file. */
export async function uploadFile(
  kind: UploadKind,
  file: File,
  onProgress?: (fraction: number) => void,
): Promise<StoredFile> {
  const upload = await apiSend(
    'POST',
    '/api/v1/files/upload-url',
    {
      kind,
      filename: file.name,
      content_type: declaredType(kind, file),
      size_bytes: file.size,
    },
    uploadSchema,
  );
  await apiUploadSigned(upload.url, file, upload.headers, onProgress);
  return apiSend(
    'POST',
    `/api/v1/files/${encodeURIComponent(upload.file.id)}/confirm`,
    undefined,
    storedFileSchema,
  );
}

export const filesApi = {
  downloadUrl: (fileId: string): Promise<FileLink> =>
    apiGet(`/api/v1/files/${encodeURIComponent(fileId)}/download-url`, fileLinkSchema),
};
