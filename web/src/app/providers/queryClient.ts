import { QueryClient } from '@tanstack/react-query';
import { ApiError } from '@/services/api';

const MAX_RETRIES = 2;

/** Retry network failures, timeouts and 5xx; never retry 4xx responses. */
export function shouldRetry(failureCount: number, error: unknown): boolean {
  if (failureCount >= MAX_RETRIES) {
    return false;
  }
  return error instanceof ApiError && error.isRetryable;
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: shouldRetry,
        staleTime: 30_000,
        refetchOnWindowFocus: false,
      },
      mutations: {
        retry: false,
      },
    },
  });
}
