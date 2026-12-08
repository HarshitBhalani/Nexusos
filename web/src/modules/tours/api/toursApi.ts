import { z } from 'zod';
import { apiGet, apiSend } from '@/services/api';

/** Guided-tour outcomes for the signed-in user (GET|PUT /me/tours, Phase 4E). */

export const tourStatusSchema = z.enum(['completed', 'dismissed']);
export type TourStatus = z.infer<typeof tourStatusSchema>;

export const tourStateSchema = z.object({
  key: z.string(),
  status: tourStatusSchema,
  updated_at: z.string(),
});
export type TourState = z.infer<typeof tourStateSchema>;

export const toursApi = {
  list: (): Promise<TourState[]> => apiGet('/api/v1/me/tours', z.array(tourStateSchema)),
  save: (key: string, status: TourStatus): Promise<TourState> =>
    apiSend('PUT', `/api/v1/me/tours/${encodeURIComponent(key)}`, { status }, tourStateSchema),
};

/** Per tenant: the server keeps tour outcomes per user and business. */
export const toursQueryKey = (tenantId: string | undefined) =>
  ['me', 'tours', tenantId ?? 'none'] as const;
