import { useQuery } from '@tanstack/react-query';
import { z } from 'zod';
import { apiGet, apiProbe } from '@/services/api';

export const systemInfoSchema = z.object({
  name: z.string(),
  version: z.string(),
  environment: z.string(),
  time: z.string(),
});

export type SystemInfo = z.infer<typeof systemInfoSchema>;

export const systemKeys = {
  all: ['system'] as const,
  info: () => [...systemKeys.all, 'info'] as const,
  probe: (path: string) => [...systemKeys.all, 'probe', path] as const,
};

const REFRESH_MS = 30_000;

export function fetchSystemInfo(signal?: AbortSignal): Promise<SystemInfo> {
  return apiGet('/api/v1/system/info', systemInfoSchema, { signal });
}

export function useSystemInfo() {
  return useQuery({
    queryKey: systemKeys.info(),
    queryFn: ({ signal }) => fetchSystemInfo(signal),
    refetchInterval: REFRESH_MS,
  });
}

/** Liveness (/healthz) or readiness (/readyz) probe. */
export function useProbe(path: '/healthz' | '/readyz') {
  return useQuery({
    queryKey: systemKeys.probe(path),
    queryFn: ({ signal }) => apiProbe(path, { signal }),
    refetchInterval: REFRESH_MS,
  });
}
