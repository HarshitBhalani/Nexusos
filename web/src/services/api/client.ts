import axios, { AxiosHeaders, type AxiosRequestConfig, type AxiosResponse } from 'axios';
import { z } from 'zod';
import { authBridge, REFRESHABLE_CODES, SESSION_ENDED_CODES } from './authBridge';
import { ApiError } from './errors';
import { successEnvelopeSchema } from './envelope';
import { toApiError } from './normalize';
import { useSupportStore } from '@/stores/supportStore';

declare module 'axios' {
  interface AxiosRequestConfig {
    /**
     * Public auth endpoints (login, register, refresh...): no bearer token is attached and a 401
     * never triggers refresh or sign-out handling.
     */
    nxPublic?: boolean;
    /** Set on the single retry after a successful refresh. */
    nxRetried?: boolean;
  }
}

const baseURL: string = import.meta.env.VITE_API_BASE_URL ?? '/';

/** The only Axios instance in the app. */
export const apiClient = axios.create({
  baseURL,
  timeout: 15_000,
  // The refresh cookie is scoped to /api/v1/auth and must be sent (and stored) by the browser.
  withCredentials: true,
  headers: { Accept: 'application/json' },
});

const AUTHORIZATION = 'Authorization';

apiClient.interceptors.request.use((config) => {
  if (!config.headers.has('X-Request-ID')) {
    config.headers.set('X-Request-ID', crypto.randomUUID());
  }
  if (config.nxPublic !== true) {
    const token = authBridge().getAccessToken();
    if (token !== null) {
      config.headers.set(AUTHORIZATION, `Bearer ${token}`);
    } else {
      config.headers.delete(AUTHORIZATION);
    }
    const support = useSupportStore.getState().active;
    const url = config.url ?? '';
    if (support !== null && !url.includes('/api/v1/platform') && !url.includes('/api/v1/auth')) {
      config.headers.set('X-Support-Grant-ID', support.grantId);
    }
  }
  return config;
});

async function handleUnauthorized(error: unknown): Promise<AxiosResponse> {
  const apiError = toApiError(error);
  const config = axios.isAxiosError(error) ? error.config : undefined;
  if (apiError.status !== 401 || config === undefined || config.nxPublic === true) {
    throw apiError;
  }

  if (REFRESHABLE_CODES.has(apiError.code)) {
    if (config.nxRetried === true) {
      // Still rejected right after a fresh token: treat as signed out rather than loop.
      authBridge().onSessionEnded();
      throw apiError;
    }
    const sentToken = AxiosHeaders.from(config.headers).get(AUTHORIZATION);
    const currentToken = authBridge().getAccessToken();
    // Another request may already have refreshed while this one was in flight.
    const alreadyRefreshed = currentToken !== null && sentToken !== `Bearer ${currentToken}`;
    const refreshed = alreadyRefreshed || (await authBridge().refresh());
    if (!refreshed) {
      authBridge().onSessionEnded();
      throw apiError;
    }
    // The only retry the client ever does, including for non-idempotent requests: the server
    // rejected the first attempt before doing any work, so replaying it once is safe.
    return apiClient.request({ ...config, nxRetried: true });
  }

  if (SESSION_ENDED_CODES.has(apiError.code)) {
    authBridge().onSessionEnded();
  }
  throw apiError;
}

/**
 * File downloads use `responseType: blob`, so an error envelope arrives as a Blob. Decode it
 * first, so refresh handling and error mapping see the normal JSON body.
 */
async function decodeBlobError(error: unknown): Promise<never> {
  if (axios.isAxiosError(error) && error.response?.data instanceof Blob) {
    const blob = error.response.data;
    if (blob.type.includes('json')) {
      try {
        error.response.data = JSON.parse(await blob.text()) as unknown;
      } catch {
        // Leave the body as is; the status still maps to an ApiError.
      }
    }
  }
  throw error;
}

apiClient.interceptors.response.use((response) => response, decodeBlobError);
apiClient.interceptors.response.use((response) => response, handleUnauthorized);

function invalidResponse(response: AxiosResponse, cause: unknown): ApiError {
  const requestId: unknown = response.headers['x-request-id'];
  return new ApiError({
    kind: 'http',
    status: response.status,
    code: 'INVALID_RESPONSE',
    message: 'The server sent a response this app could not understand.',
    requestId: typeof requestId === 'string' ? requestId : undefined,
    cause,
  });
}

/** Validates an enveloped response body against a Zod schema for `data`. */
export function parseEnvelope<T extends z.ZodType>(response: AxiosResponse, schema: T): z.infer<T> {
  const envelope = successEnvelopeSchema.safeParse(response.data);
  const data = envelope.success ? schema.safeParse(envelope.data.data) : undefined;
  if (data?.success !== true) {
    throw invalidResponse(response, envelope.success ? data?.error : envelope.error);
  }
  return data.data;
}

/** GET an enveloped JSON resource and validate its `data` against a Zod schema. */
export async function apiGet<T extends z.ZodType>(
  url: string,
  schema: T,
  config?: AxiosRequestConfig,
): Promise<z.infer<T>> {
  const response = await apiClient.get<unknown>(url, config);
  return parseEnvelope(response, schema);
}

export type { AxiosRequestConfig as ApiRequestConfig } from 'axios';

export type MutationMethod = 'POST' | 'PUT' | 'PATCH' | 'DELETE';

/** Sends a write request and validates the enveloped `data` against a Zod schema. */
export async function apiSend<T extends z.ZodType>(
  method: MutationMethod,
  url: string,
  body: unknown,
  schema: T,
  config?: AxiosRequestConfig,
): Promise<z.infer<T>> {
  const response = await apiClient.request<unknown>({ ...config, method, url, data: body });
  return parseEnvelope(response, schema);
}

/** Sends a write request whose success response has no body we use (202 / 204). */
export async function apiSendNoContent(
  method: MutationMethod,
  url: string,
  body?: unknown,
  config?: AxiosRequestConfig,
): Promise<void> {
  await apiClient.request<unknown>({ ...config, method, url, data: body });
}

export interface ProbeResult {
  status: number;
  latencyMs: number;
}

/**
 * Calls an endpoint whose body we don't parse (e.g. /healthz) and reports status and latency.
 * Non-2xx responses throw an ApiError like any other call.
 */
export async function apiProbe(url: string, config?: AxiosRequestConfig): Promise<ProbeResult> {
  const started = performance.now();
  const response = await apiClient.get<unknown>(url, config);
  return { status: response.status, latencyMs: Math.round(performance.now() - started) };
}

export const pageMetaSchema = z.object({
  page: z.number().int(),
  page_size: z.number().int(),
  total: z.number().int(),
  total_pages: z.number().int(),
});
export type PageMeta = z.infer<typeof pageMetaSchema>;

export interface Page<T> {
  items: T[];
  meta: PageMeta;
}

export interface ResponseWithMeta<T> {
  data: T;
  meta: PageMeta;
}

/** GET an endpoint returning `{ data, meta }`, validating both `data` and pagination `meta`. */
export async function apiGetWithMeta<T extends z.ZodType>(
  url: string,
  schema: T,
  params?: Readonly<Record<string, string>>,
  config?: AxiosRequestConfig,
): Promise<ResponseWithMeta<z.infer<T>>> {
  const response = await apiClient.get<unknown>(url, { ...config, params });
  const data = parseEnvelope(response, schema);
  const envelope = successEnvelopeSchema.safeParse(response.data);
  const meta = pageMetaSchema.safeParse(envelope.success ? envelope.data.meta : undefined);
  if (!meta.success) {
    throw invalidResponse(response, meta.error);
  }
  return { data, meta: meta.data };
}

/** GET a paged list: validates every item and the `meta` block. */
export async function apiGetPage<T extends z.ZodType>(
  url: string,
  itemSchema: T,
  params?: Readonly<Record<string, string>>,
  config?: AxiosRequestConfig,
): Promise<Page<z.infer<T>>> {
  const { data, meta } = await apiGetWithMeta(url, z.array(itemSchema), params, config);
  return { items: data, meta };
}

export interface DownloadedFile {
  blob: Blob;
  filename: string;
}

/** Filename from `Content-Disposition` (RFC 6266 `filename*` or `filename`). */
export function dispositionFilename(header: unknown, fallback: string): string {
  if (typeof header !== 'string') {
    return fallback;
  }
  const extended = /filename\*=UTF-8''([^;]+)/i.exec(header);
  if (extended?.[1] !== undefined) {
    try {
      return decodeURIComponent(extended[1]);
    } catch {
      return fallback;
    }
  }
  const plain = /filename="?([^";]+)"?/i.exec(header);
  return plain?.[1] ?? fallback;
}

/** GET a file with the session (e.g. an import template). */
export async function apiDownload(
  url: string,
  fallbackName: string,
  params?: Readonly<Record<string, string>>,
): Promise<DownloadedFile> {
  const response = await apiClient.get<Blob>(url, {
    params,
    responseType: 'blob',
    timeout: 60_000,
  });
  return {
    blob: response.data,
    filename: dispositionFilename(response.headers['content-disposition'], fallbackName),
  };
}

/**
 * PUT raw bytes to a signed upload link. The link is the credential, so no bearer token is
 * sent; `headers` are the ones the upload-url response asked for.
 */
export async function apiUploadSigned(
  url: string,
  body: Blob,
  headers: Readonly<Record<string, string>>,
  onProgress?: (fraction: number) => void,
): Promise<void> {
  await apiClient.put(url, body, {
    nxPublic: true,
    headers: { ...headers },
    timeout: 120_000,
    onUploadProgress: (event) => {
      if (onProgress !== undefined && event.total !== undefined && event.total > 0) {
        onProgress(event.loaded / event.total);
      }
    },
  });
}

/** Resolves a path-absolute API link (e.g. a signed file URL) against the API base. */
export function apiUrl(path: string): string {
  return baseURL === '/' ? path : `${baseURL.replace(/\/$/, '')}${path}`;
}
