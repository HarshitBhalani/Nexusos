import { z } from 'zod';
import { apiGet, apiSend, apiSendNoContent } from '@/services/api';

/** Permission- and branch-scoped global search (tag `search`). */

export const SEARCH_TYPES = [
  'customers',
  'products',
  'orders',
  'invoices',
  'payments',
  'team',
  'branches',
] as const;
export type SearchType = (typeof SEARCH_TYPES)[number];

export const SEARCH_TYPE_LABELS: Readonly<Record<SearchType, string>> = {
  customers: 'Customers',
  products: 'Products',
  orders: 'Orders',
  invoices: 'Invoices',
  payments: 'Payments',
  team: 'Team',
  branches: 'Branches',
};

export const searchHitSchema = z.object({
  type: z.enum(SEARCH_TYPES),
  id: z.string(),
  title: z.string(),
  subtitle: z.string(),
  status: z.string().optional(),
  link: z.string(),
});
export type SearchHit = z.infer<typeof searchHitSchema>;

export const searchResultSchema = z.object({
  query: z.string(),
  types: z.array(z.string()),
  hits: z.array(searchHitSchema),
});
export type SearchResult = z.infer<typeof searchResultSchema>;

export const recentSearchSchema = z.object({
  id: z.string(),
  query: z.string(),
  types: z.array(z.string()),
  entity_type: z.string().optional(),
  entity_id: z.string().nullable().optional(),
  label: z.string().optional(),
  link: z.string().optional(),
  created_at: z.string(),
});
export type RecentSearch = z.infer<typeof recentSearchSchema>;

const enc = (value: string) => encodeURIComponent(value);

export const searchApi = {
  search: (q: string, types?: string, limit = 20): Promise<SearchResult> => {
    const params: Record<string, string> = { q, limit: String(limit) };
    if (types !== undefined && types !== '') {
      params.types = types;
    }
    return apiGet('/api/v1/search', searchResultSchema, { params });
  },
  recent: (): Promise<RecentSearch[]> =>
    apiGet('/api/v1/search/recent', z.array(recentSearchSchema)),
  addRecent: (input: {
    query: string;
    types?: string[];
    entity_type?: string;
    entity_id?: string;
    label?: string;
    link?: string;
  }): Promise<RecentSearch> => apiSend('POST', '/api/v1/search/recent', input, recentSearchSchema),
  deleteRecent: (id: string): Promise<void> =>
    apiSendNoContent('DELETE', `/api/v1/search/recent/${enc(id)}`),
  clearRecent: (): Promise<void> => apiSendNoContent('DELETE', '/api/v1/search/recent'),
};

export const searchKeys = {
  search: (q: string, types: string) => ['search', 'query', q, types] as const,
  recent: ['search', 'recent'] as const,
};
