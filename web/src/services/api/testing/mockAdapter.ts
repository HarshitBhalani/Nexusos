/**
 * Test helper: replaces the API client's transport with an in-memory handler.
 * MSW is not a dependency, so tests stub at the Axios adapter level instead.
 */
import {
  AxiosError,
  AxiosHeaders,
  type AxiosAdapter,
  type AxiosResponse,
  type InternalAxiosRequestConfig,
} from 'axios';
import { apiClient } from '../client';

export interface MockRequest {
  method: string;
  /** Path without query string, e.g. /api/v1/me. */
  path: string;
  body: unknown;
  headers: AxiosHeaders;
  config: InternalAxiosRequestConfig;
}

export interface MockReply {
  status: number;
  body?: unknown;
  headers?: Record<string, string>;
}

export type MockHandler = (request: MockRequest) => MockReply | Promise<MockReply>;

export interface MockApi {
  calls: MockRequest[];
  callsTo: (method: string, path: string) => MockRequest[];
  restore: () => void;
}

export const ok = (data: unknown, status = 200): MockReply => ({
  status,
  body: { success: true, data },
});

export const noContent = (status = 204): MockReply => ({ status });

export const fail = (
  status: number,
  code: string,
  details?: Record<string, unknown>,
  headers?: Record<string, string>,
): MockReply => ({
  status,
  headers,
  body: {
    success: false,
    error: { code, message: `${code} (test)`, details, request_id: 'req-test' },
  },
});

function parseBody(data: unknown): unknown {
  if (typeof data !== 'string' || data === '') {
    return data;
  }
  try {
    return JSON.parse(data) as unknown;
  } catch {
    return data;
  }
}

export function mockApi(handler: MockHandler): MockApi {
  const previous = apiClient.defaults.adapter;
  const calls: MockRequest[] = [];

  const adapter: AxiosAdapter = async (config) => {
    const url = new URL(config.url ?? '/', 'http://test.local');
    const request: MockRequest = {
      method: (config.method ?? 'get').toUpperCase(),
      path: url.pathname,
      body: parseBody(config.data),
      headers: AxiosHeaders.from(config.headers),
      config,
    };
    calls.push(request);
    const reply = await handler(request);
    const response: AxiosResponse = {
      data: reply.body ?? '',
      status: reply.status,
      statusText: String(reply.status),
      headers: new AxiosHeaders(reply.headers ?? {}),
      config,
    };
    if (reply.status >= 200 && reply.status < 300) {
      return response;
    }
    throw new AxiosError(
      `Request failed with status code ${String(reply.status)}`,
      AxiosError.ERR_BAD_RESPONSE,
      config,
      undefined,
      response,
    );
  };

  apiClient.defaults.adapter = adapter;
  return {
    calls,
    callsTo: (method, path) =>
      calls.filter((call) => call.method === method.toUpperCase() && call.path === path),
    restore: () => {
      apiClient.defaults.adapter = previous;
    },
  };
}
