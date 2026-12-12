import { z } from 'zod';
import { apiGet, apiGetPage, apiSend, type Page } from '@/services/api';

const refSchema = z.object({ id: z.string(), name: z.string() });
const branchRefSchema = z.object({ id: z.string(), name: z.string(), code: z.string() });

export const TRANSFER_STATUSES = ['requested', 'accepted', 'rejected', 'cancelled'] as const;
export type TransferStatus = (typeof TRANSFER_STATUSES)[number];

export const TRANSFER_DIRECTIONS = ['incoming', 'outgoing'] as const;
export type TransferDirection = (typeof TRANSFER_DIRECTIONS)[number];

export const orderTransferSchema = z.object({
  id: z.string(),
  order_id: z.string(),
  order_number: z.string().nullable(),
  order_status: z.string(),
  from_branch: branchRefSchema,
  to_branch: branchRefSchema,
  status: z.enum(TRANSFER_STATUSES),
  reason: z.string(),
  decision_note: z.string(),
  requested_by: refSchema,
  requested_at: z.string(),
  decided_by: refSchema.nullable(),
  decided_at: z.string().nullable(),
  updated_at: z.string(),
  version: z.number().int(),
});
export type OrderTransfer = z.infer<typeof orderTransferSchema>;

export interface TransferRequestInput {
  to_branch_id: string;
  reason: string;
  version: number;
}

export const transfersKeys = {
  all: ['transfers'] as const,
  list: (params: Readonly<Record<string, string>>) => ['transfers', 'list', params] as const,
  byOrder: (orderId: string) => ['transfers', 'order', orderId] as const,
};

export const transfersApi = {
  transfers: (params: Readonly<Record<string, string>>): Promise<Page<OrderTransfer>> =>
    apiGetPage('/api/v1/transfers', orderTransferSchema, params),

  orderTransfers: (orderId: string): Promise<OrderTransfer[]> =>
    apiGet(`/api/v1/orders/${orderId}/transfers`, z.array(orderTransferSchema)),

  requestTransfer: (orderId: string, input: TransferRequestInput): Promise<OrderTransfer> =>
    apiSend('POST', `/api/v1/orders/${orderId}/transfers`, input, orderTransferSchema),

  acceptTransfer: (id: string, version: number, reason?: string): Promise<OrderTransfer> =>
    apiSend('POST', `/api/v1/transfers/${id}/accept`, { version, reason }, orderTransferSchema),

  rejectTransfer: (id: string, version: number, reason: string): Promise<OrderTransfer> =>
    apiSend('POST', `/api/v1/transfers/${id}/reject`, { version, reason }, orderTransferSchema),

  cancelTransfer: (id: string, version: number, reason?: string): Promise<OrderTransfer> =>
    apiSend('POST', `/api/v1/transfers/${id}/cancel`, { version, reason }, orderTransferSchema),
};
