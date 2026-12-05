import {
  AxiosError,
  AxiosHeaders,
  type AxiosResponse,
  type InternalAxiosRequestConfig,
} from 'axios';
import { describe, expect, it } from 'vitest';
import { ApiError } from './errors';
import { toApiError } from './normalize';

function config(requestId = 'req-sent-1'): InternalAxiosRequestConfig {
  return { headers: new AxiosHeaders({ 'X-Request-ID': requestId }) };
}

function response(
  status: number,
  data: unknown,
  headers: Record<string, string> = {},
): AxiosResponse {
  return { status, statusText: '', data, headers, config: config() };
}

describe('toApiError', () => {
  it('maps the backend error envelope', () => {
    const error = new AxiosError(
      'Request failed',
      'ERR_BAD_REQUEST',
      config(),
      {},
      response(404, {
        success: false,
        error: {
          code: 'RESOURCE_NOT_FOUND',
          message: 'The requested resource was not found.',
          details: { id: 'x' },
          request_id: 'req-from-body',
        },
      }),
    );

    const result = toApiError(error);

    expect(result).toBeInstanceOf(ApiError);
    expect(result.kind).toBe('http');
    expect(result.status).toBe(404);
    expect(result.code).toBe('RESOURCE_NOT_FOUND');
    expect(result.message).toBe('The requested resource was not found.');
    expect(result.details).toEqual({ id: 'x' });
    expect(result.requestId).toBe('req-from-body');
    expect(result.isRetryable).toBe(false);
  });

  it('falls back to status-based messages when the body is not an envelope', () => {
    const error = new AxiosError(
      'Bad gateway',
      'ERR_BAD_RESPONSE',
      config(),
      {},
      response(502, '<html>', {
        'x-request-id': 'req-from-header',
      }),
    );

    const result = toApiError(error);

    expect(result.code).toBe('HTTP_502');
    expect(result.message).toBe('The server could not be reached through the gateway.');
    expect(result.requestId).toBe('req-from-header');
    expect(result.isRetryable).toBe(true);
  });

  it('maps a request with no response to a network error', () => {
    const error = new AxiosError('Network Error', 'ERR_NETWORK', config('req-net'), {});

    const result = toApiError(error);

    expect(result.kind).toBe('network');
    expect(result.status).toBe(0);
    expect(result.code).toBe('NETWORK_ERROR');
    expect(result.requestId).toBe('req-net');
    expect(result.isRetryable).toBe(true);
  });

  it('maps a timeout', () => {
    const error = new AxiosError('timeout of 15000ms exceeded', 'ECONNABORTED', config(), {});

    const result = toApiError(error);

    expect(result.kind).toBe('timeout');
    expect(result.code).toBe('REQUEST_TIMEOUT');
    expect(result.isRetryable).toBe(true);
  });

  it('wraps unknown errors and passes ApiErrors through unchanged', () => {
    const unknown = toApiError(new Error('boom'));
    expect(unknown.code).toBe('UNEXPECTED_ERROR');

    const existing = new ApiError({
      kind: 'http',
      status: 409,
      code: 'CONFLICT',
      message: 'Conflict',
    });
    expect(toApiError(existing)).toBe(existing);
  });
});
