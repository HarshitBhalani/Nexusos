import { z } from 'zod';
import type { CheckoutInput } from '@/modules/billing/api/billingApi';

/**
 * Sales sent while the connection was failing (C4). Each keeps its Idempotency-Key, so
 * resending can never record a sale twice: if the first attempt did reach the server, the
 * server answers with that same sale.
 */
export interface PendingSale {
  key: string;
  input: CheckoutInput;
  total: string;
  createdAt: string;
  /** Last refusal from the server (the sale was not recorded); null while only unsent. */
  error: string | null;
}

const pendingSchema = z.array(
  z.object({
    key: z.string(),
    input: z.custom<CheckoutInput>((v) => typeof v === 'object' && v !== null),
    total: z.string(),
    createdAt: z.string(),
    error: z.string().nullable(),
  }),
);

const storageKey = (tenantId: string) => `nx.pos.pending.${tenantId}`;

export function loadPending(tenantId: string): PendingSale[] {
  try {
    const parsed = pendingSchema.safeParse(
      JSON.parse(localStorage.getItem(storageKey(tenantId)) ?? '[]'),
    );
    return parsed.success ? parsed.data : [];
  } catch {
    return [];
  }
}

function store(tenantId: string, list: readonly PendingSale[]): void {
  if (list.length === 0) {
    localStorage.removeItem(storageKey(tenantId));
  } else {
    localStorage.setItem(storageKey(tenantId), JSON.stringify(list));
  }
}

/** Adds or replaces (by key). */
export function savePending(tenantId: string, sale: PendingSale): void {
  store(tenantId, [...loadPending(tenantId).filter((s) => s.key !== sale.key), sale]);
}

export function removePending(tenantId: string, key: string): void {
  store(
    tenantId,
    loadPending(tenantId).filter((s) => s.key !== key),
  );
}

/** Errors where the request may not have reached the server, so resending is safe and needed. */
export function isRetryable(error: { kind: string; status: number; code: string }): boolean {
  return (
    error.kind !== 'http' ||
    error.status >= 500 ||
    error.code === 'IDEMPOTENCY_IN_PROGRESS' ||
    error.code === 'RATE_LIMITED'
  );
}
