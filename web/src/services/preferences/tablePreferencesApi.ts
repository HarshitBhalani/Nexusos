import { z } from 'zod';
import { apiGet, apiSend } from '@/services/api';

/** GET|PUT /me/tables/{table_key}: per-user column layout and saved views (docs/03 "Tables"). */

export const tableColumnPrefSchema = z.object({
  key: z.string(),
  visible: z.boolean(),
  width: z.number().int().nullable(),
});
export type TableColumnPref = z.infer<typeof tableColumnPrefSchema>;

export const savedViewSchema = z.object({
  id: z.string(),
  name: z.string(),
  query: z.string(),
});
export type SavedView = z.infer<typeof savedViewSchema>;

export const tablePreferencesSchema = z.object({
  table_key: z.string(),
  columns: z.array(tableColumnPrefSchema),
  saved_views: z.array(savedViewSchema),
  updated_at: z.string().nullable(),
});
export type TablePreferences = z.infer<typeof tablePreferencesSchema>;

export interface TablePreferencesInput {
  columns: TableColumnPref[];
  saved_views: SavedView[];
}

const path = (key: string) => `/api/v1/me/tables/${encodeURIComponent(key)}`;

export const tablePreferencesApi = {
  get: (key: string): Promise<TablePreferences> => apiGet(path(key), tablePreferencesSchema),
  save: (key: string, input: TablePreferencesInput): Promise<TablePreferences> =>
    apiSend('PUT', path(key), input, tablePreferencesSchema),
};

export const tablePreferencesQueryKey = (tenantId: string | undefined, key: string) =>
  ['me', 'tables', tenantId ?? 'none', key] as const;
