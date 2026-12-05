import type { ApiError } from '@/services/api';

export const ERROR_KINDS = [
  'unauthorized',
  'forbidden',
  'not-found',
  'timeout',
  'rate-limited',
  'server',
  'bad-gateway',
  'unavailable',
  'network',
  'offline',
] as const;

export type ErrorKind = (typeof ERROR_KINDS)[number];

export interface ErrorDescriptor {
  /** HTTP status shown to the user, when there is one. */
  status: number | undefined;
  title: string;
  description: string;
  /** Whether trying again can help. */
  retryable: boolean;
}

export const ERROR_CATALOG: Readonly<Record<ErrorKind, ErrorDescriptor>> = {
  unauthorized: {
    status: 401,
    title: 'Your session has ended',
    description: 'For your security you need to sign in again before continuing.',
    retryable: false,
  },
  forbidden: {
    status: 403,
    title: "You don't have access to this",
    description:
      'Your role does not include permission for this page or action. Ask your administrator if you need access.',
    retryable: false,
  },
  'not-found': {
    status: 404,
    title: 'Page not found',
    description:
      'The page or record you are looking for does not exist, or it may have been moved.',
    retryable: false,
  },
  timeout: {
    status: 408,
    title: 'This is taking too long',
    description:
      'The server did not respond in time. Your connection may be slow, or the server is busy.',
    retryable: true,
  },
  'rate-limited': {
    status: 429,
    title: 'Too many requests',
    description:
      'You have made a lot of requests in a short time. Please wait a moment and try again.',
    retryable: true,
  },
  server: {
    status: 500,
    title: 'Something went wrong',
    description: 'An unexpected error happened on our side. It has been logged. Please try again.',
    retryable: true,
  },
  'bad-gateway': {
    status: 502,
    title: 'Server unreachable',
    description:
      'A gateway between you and NexusOS could not reach the server. Please try again shortly.',
    retryable: true,
  },
  unavailable: {
    status: 503,
    title: 'Service temporarily unavailable',
    description:
      'NexusOS is temporarily unavailable, possibly for maintenance. Please try again in a few minutes.',
    retryable: true,
  },
  network: {
    status: undefined,
    title: "Can't reach NexusOS",
    description: 'We could not connect to the server. Check your network connection and try again.',
    retryable: true,
  },
  offline: {
    status: undefined,
    title: "You're offline",
    description:
      'Your device has no internet connection. NexusOS will work again as soon as you are back online.',
    retryable: true,
  },
};

const STATUS_TO_KIND: Readonly<Partial<Record<number, ErrorKind>>> = {
  401: 'unauthorized',
  403: 'forbidden',
  404: 'not-found',
  408: 'timeout',
  429: 'rate-limited',
  500: 'server',
  502: 'bad-gateway',
  503: 'unavailable',
  504: 'timeout',
};

export function errorKindFromStatus(status: number): ErrorKind {
  return STATUS_TO_KIND[status] ?? 'server';
}

/** Picks the error page for an ApiError. Offline takes priority over a generic network failure. */
export function errorKindFromApiError(error: ApiError, isOnline: boolean): ErrorKind {
  if (error.kind === 'network') {
    return isOnline ? 'network' : 'offline';
  }
  if (error.kind === 'timeout') {
    return 'timeout';
  }
  return errorKindFromStatus(error.status);
}

export function isErrorKind(value: string | undefined): value is ErrorKind {
  return value !== undefined && (ERROR_KINDS as readonly string[]).includes(value);
}

/** Maps a URL segment such as "404" or "network" to an error kind. */
export function errorKindFromParam(value: string | undefined): ErrorKind | undefined {
  if (isErrorKind(value)) {
    return value;
  }
  const status = Number(value);
  if (Number.isInteger(status)) {
    const kind = STATUS_TO_KIND[status];
    if (kind !== undefined) {
      return kind;
    }
  }
  return undefined;
}
