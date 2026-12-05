import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, apiSendNoContent, type Page } from '@/services/api';

/** Price groups, customer prices, price lists and price resolution (tag `pricing`). */

const refSchema = z.object({ id: z.string(), name: z.string() });

export const pricedVariantSchema = z.object({
  id: z.string(),
  product_id: z.string(),
  product_name: z.string(),
  name: z.string(),
  sku: z.string(),
  unit_code: z.string(),
});
export type PricedVariant = z.infer<typeof pricedVariantSchema>;

export const priceGroupSchema = z.object({
  id: z.string(),
  name: z.string(),
  description: z.string(),
  customer_count: z.number().int(),
  price_count: z.number().int(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type PriceGroup = z.infer<typeof priceGroupSchema>;

export const priceEntrySchema = z.object({
  id: z.string(),
  variant: pricedVariantSchema,
  branch: refSchema.nullable(),
  unit_id: z.string(),
  price: z.string(),
  effective_from: z.string(),
  /** Exclusive; null = open-ended. */
  effective_to: z.string().nullable(),
  updated_at: z.string(),
});
export type PriceEntry = z.infer<typeof priceEntrySchema>;

export interface PriceEntryInput {
  variant_id?: string;
  branch_id: string | null;
  price: string;
  effective_from: string;
  effective_to: string | null;
}

export const channelSchema = z.enum(['retail', 'bulk', 'all']);
export type PriceListChannel = z.infer<typeof channelSchema>;

export const priceListSchema = z.object({
  id: z.string(),
  name: z.string(),
  channel: channelSchema,
  priority: z.number().int(),
  sequence: z.number().int(),
  effective_from: z.string(),
  effective_to: z.string().nullable(),
  status: z.enum(['active', 'inactive']),
  branches: z.array(refSchema),
  item_count: z.number().int(),
  archived_at: z.string().nullable(),
  version: z.number().int(),
});
export type PriceList = z.infer<typeof priceListSchema>;

export interface PriceListFields {
  name: string;
  channel: PriceListChannel;
  priority: number;
  sequence?: number;
  effective_from: string;
  effective_to: string | null;
  status: PriceList['status'];
  branch_ids: string[];
}

export const priceListItemSchema = z.object({
  id: z.string(),
  variant: pricedVariantSchema,
  unit_id: z.string(),
  price: z.string(),
  updated_at: z.string(),
});
export type PriceListItem = z.infer<typeof priceListItemSchema>;

export const priceSourceSchema = z.enum([
  'customer_price',
  'price_group',
  'price_list',
  'standard',
]);
export type PriceSource = z.infer<typeof priceSourceSchema>;

export const resolvedLineSchema = z.object({
  variant_id: z.string(),
  unit_id: z.string(),
  unit_price: z.string(),
  standard_price: z.string(),
  price_source: priceSourceSchema,
  price_source_ref_id: z.string().nullable(),
  price_source_owner: refSchema.nullable(),
});
export type ResolvedLine = z.infer<typeof resolvedLineSchema>;

export interface ResolveRequest {
  customer_id?: string;
  branch_id: string;
  channel: 'retail' | 'bulk';
  pricing_date?: string;
  variant_ids: string[];
}

/** Just what the price check needs from a customer (GET /customers search). */
export const customerRefSchema = z.object({
  id: z.string(),
  code: z.string(),
  name: z.string(),
  price_group: refSchema.nullable(),
});
export type CustomerRef = z.infer<typeof customerRefSchema>;

/** Whose dated prices: a price group's or one customer's. */
export type EntryOwnerKind = 'price-group' | 'customer';

const id = (value: string) => encodeURIComponent(value);
const ownerBase = (kind: EntryOwnerKind, ownerId: string) =>
  kind === 'price-group'
    ? `/api/v1/price-groups/${id(ownerId)}`
    : `/api/v1/customers/${id(ownerId)}`;
const archivedParam = (includeArchived: boolean) =>
  includeArchived ? { params: { include_archived: 'true' } } : undefined;

export const pricingApi = {
  groups: (includeArchived = false) =>
    apiGet('/api/v1/price-groups', z.array(priceGroupSchema), archivedParam(includeArchived)),
  group: (groupId: string) => apiGet(`/api/v1/price-groups/${id(groupId)}`, priceGroupSchema),
  createGroup: (input: { name: string; description: string }) =>
    apiSend('POST', '/api/v1/price-groups', input, priceGroupSchema),
  updateGroup: (groupId: string, input: { name: string; description: string; version: number }) =>
    apiSend('PATCH', `/api/v1/price-groups/${id(groupId)}`, input, priceGroupSchema),
  archiveGroup: (groupId: string) =>
    apiSendNoContent('POST', `/api/v1/price-groups/${id(groupId)}/archive`),
  restoreGroup: (groupId: string) =>
    apiSendNoContent('POST', `/api/v1/price-groups/${id(groupId)}/restore`),

  entries: (
    kind: EntryOwnerKind,
    ownerId: string,
    params: Record<string, string>,
  ): Promise<Page<PriceEntry>> =>
    apiGetPage(`${ownerBase(kind, ownerId)}/prices`, priceEntrySchema, params),
  addEntry: (kind: EntryOwnerKind, ownerId: string, input: PriceEntryInput) =>
    apiSend('POST', `${ownerBase(kind, ownerId)}/prices`, input, priceEntrySchema),
  replaceEntry: (kind: EntryOwnerKind, ownerId: string, entryId: string, input: PriceEntryInput) =>
    apiSend('PUT', `${ownerBase(kind, ownerId)}/prices/${id(entryId)}`, input, priceEntrySchema),
  deleteEntry: (kind: EntryOwnerKind, ownerId: string, entryId: string) =>
    apiSendNoContent('DELETE', `${ownerBase(kind, ownerId)}/prices/${id(entryId)}`),

  lists: (includeArchived = false) =>
    apiGet('/api/v1/price-lists', z.array(priceListSchema), archivedParam(includeArchived)),
  list: (listId: string) => apiGet(`/api/v1/price-lists/${id(listId)}`, priceListSchema),
  createList: (input: PriceListFields) =>
    apiSend('POST', '/api/v1/price-lists', input, priceListSchema),
  updateList: (listId: string, input: Partial<PriceListFields> & { version: number }) =>
    apiSend('PATCH', `/api/v1/price-lists/${id(listId)}`, input, priceListSchema),
  archiveList: (listId: string) =>
    apiSendNoContent('POST', `/api/v1/price-lists/${id(listId)}/archive`),
  restoreList: (listId: string) =>
    apiSendNoContent('POST', `/api/v1/price-lists/${id(listId)}/restore`),
  items: (listId: string, params: Record<string, string>): Promise<Page<PriceListItem>> =>
    apiGetPage(`/api/v1/price-lists/${id(listId)}/items`, priceListItemSchema, params),
  setItems: (listId: string, items: { variant_id: string; price: string }[]) =>
    apiSend(
      'PUT',
      `/api/v1/price-lists/${id(listId)}/items`,
      { items },
      z.object({ written: z.number().int() }),
    ),
  deleteItem: (listId: string, itemId: string) =>
    apiSendNoContent('DELETE', `/api/v1/price-lists/${id(listId)}/items/${id(itemId)}`),

  customers: (q: string) =>
    apiGetPage('/api/v1/customers', customerRefSchema, { q, page_size: '20', sort: 'name' }),

  resolve: (input: ResolveRequest) =>
    apiSend('POST', '/api/v1/pricing/resolve', input, z.array(resolvedLineSchema)),
};

export const pricingKeys = {
  all: ['pricing'] as const,
  groups: (includeArchived = false) =>
    ['pricing', 'price-groups', 'list', includeArchived] as const,
  groupLists: ['pricing', 'price-groups', 'list'] as const,
  group: (groupId: string) => ['pricing', 'price-group', groupId] as const,
  entries: (kind: EntryOwnerKind, ownerId: string, params?: Record<string, string>) =>
    params === undefined
      ? (['pricing', 'entries', kind, ownerId] as const)
      : (['pricing', 'entries', kind, ownerId, params] as const),
  lists: (includeArchived = false) => ['pricing', 'price-lists', 'list', includeArchived] as const,
  listLists: ['pricing', 'price-lists', 'list'] as const,
  list: (listId: string) => ['pricing', 'price-list', listId] as const,
  customers: (q: string) => ['pricing', 'customer-search', q] as const,
  items: (listId: string, params?: Record<string, string>) =>
    params === undefined
      ? (['pricing', 'items', listId] as const)
      : (['pricing', 'items', listId, params] as const),
};

export const PRICE_SOURCE_LABELS: Readonly<Record<PriceSource, string>> = {
  customer_price: 'Customer price',
  price_group: 'Price group',
  price_list: 'Price list',
  standard: 'Standard price',
};

export const CHANNEL_LABELS: Readonly<Record<PriceListChannel, string>> = {
  all: 'All channels',
  retail: 'Retail',
  bulk: 'Bulk',
};
