import { AxiosError, AxiosHeaders, type AxiosResponse } from 'axios';
import { ApiError } from './errors';
import { errorEnvelopeSchema } from './envelope';

const TIMEOUT_CODES = new Set(['ECONNABORTED', 'ETIMEDOUT']);

const DEFAULT_MESSAGES: Readonly<Partial<Record<number, string>>> = {
  400: 'The request was not valid.',
  401: 'You need to sign in again.',
  403: 'You do not have permission to do this.',
  404: 'The requested resource was not found.',
  408: 'The request took too long.',
  409: 'This conflicts with a recent change.',
  422: 'Some details are not valid.',
  429: 'Too many requests. Please wait a moment.',
  500: 'Something went wrong on our side.',
  502: 'The server could not be reached through the gateway.',
  503: 'The service is temporarily unavailable.',
  504: 'The server took too long to respond.',
};

/** Case-insensitive response header lookup. */
function responseHeader(response: AxiosResponse | undefined, name: string): unknown {
  if (response === undefined) {
    return undefined;
  }
  return AxiosHeaders.from(response.headers as AxiosHeaders).get(name);
}

function responseRequestId(response: AxiosResponse | undefined): string | undefined {
  const value = responseHeader(response, 'x-request-id');
  return typeof value === 'string' && value !== '' ? value : undefined;
}

function sentRequestId(error: AxiosError): string | undefined {
  const value: unknown = error.config?.headers.get('X-Request-ID');
  return typeof value === 'string' && value !== '' ? value : undefined;
}

/** Parses `Retry-After` as delta-seconds or an HTTP date. */
export function parseRetryAfter(value: unknown, now: number = Date.now()): number | undefined {
  if (typeof value !== 'string' || value.trim() === '') {
    return undefined;
  }
  const seconds = Number(value);
  if (Number.isFinite(seconds)) {
    return Math.max(0, Math.ceil(seconds));
  }
  const date = Date.parse(value);
  return Number.isNaN(date) ? undefined : Math.max(0, Math.ceil((date - now) / 1000));
}

/** Converts anything thrown during an API call into an ApiError. */
export function toApiError(error: unknown): ApiError {
  if (error instanceof ApiError) {
    return error;
  }

  if (error instanceof AxiosError) {
    const requestId = sentRequestId(error);

    if (error.code !== undefined && TIMEOUT_CODES.has(error.code)) {
      return new ApiError({
        kind: 'timeout',
        status: 0,
        code: 'REQUEST_TIMEOUT',
        message: 'The server took too long to respond.',
        requestId,
        cause: error,
      });
    }

    const response = error.response;
    if (response === undefined) {
      return new ApiError({
        kind: 'network',
        status: 0,
        code: 'NETWORK_ERROR',
        message: 'Could not reach the server. Check your connection.',
        requestId,
        cause: error,
      });
    }

    const envelope = errorEnvelopeSchema.safeParse(response.data);
    if (envelope.success) {
      const body = envelope.data.error;
      return new ApiError({
        kind: 'http',
        status: response.status,
        code: body.code,
        message: body.message,
        details: body.details,
        requestId: body.request_id ?? responseRequestId(response) ?? requestId,
        retryAfterSeconds: parseRetryAfter(responseHeader(response, 'retry-after')),
        cause: error,
      });
    }

    return new ApiError({
      kind: 'http',
      status: response.status,
      code: `HTTP_${String(response.status)}`,
      message: DEFAULT_MESSAGES[response.status] ?? 'The request failed.',
      requestId: responseRequestId(response) ?? requestId,
      retryAfterSeconds: parseRetryAfter(responseHeader(response, 'retry-after')),
      cause: error,
    });
  }

  return new ApiError({
    kind: 'http',
    status: 0,
    code: 'UNEXPECTED_ERROR',
    message: 'An unexpected error occurred.',
    cause: error,
  });
}
