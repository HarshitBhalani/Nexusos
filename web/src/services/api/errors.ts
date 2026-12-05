export type ApiErrorKind = 'network' | 'timeout' | 'http';

export interface ApiErrorInit {
  kind: ApiErrorKind;
  status: number;
  code: string;
  message: string;
  details?: Record<string, unknown> | undefined;
  requestId?: string | undefined;
  /** Seconds from the `Retry-After` header (429 / 503), when present. */
  retryAfterSeconds?: number | undefined;
  cause?: unknown;
}

/** Normalised error for every failed API call. Components never see raw Axios errors. */
export class ApiError extends Error {
  readonly kind: ApiErrorKind;
  /** HTTP status, or 0 when no response was received. */
  readonly status: number;
  readonly code: string;
  readonly details: Record<string, unknown> | undefined;
  readonly requestId: string | undefined;
  readonly retryAfterSeconds: number | undefined;

  constructor(init: ApiErrorInit) {
    super(init.message, { cause: init.cause });
    this.name = 'ApiError';
    this.kind = init.kind;
    this.status = init.status;
    this.code = init.code;
    this.details = init.details;
    this.requestId = init.requestId;
    this.retryAfterSeconds = init.retryAfterSeconds;
  }

  /** Network failures, timeouts and 5xx responses may succeed on retry; 4xx responses won't. */
  get isRetryable(): boolean {
    return this.kind !== 'http' || this.status >= 500;
  }
}

/** `details.fields` of a VALIDATION_FAILED error as `{ field: message }`; empty otherwise. */
export function fieldErrors(error: ApiError): Record<string, string> {
  const fields = error.details?.fields;
  if (error.code !== 'VALIDATION_FAILED' || typeof fields !== 'object' || fields === null) {
    return {};
  }
  const result: Record<string, string> = {};
  for (const [name, message] of Object.entries(fields)) {
    if (typeof message === 'string') {
      result[name] = message;
    }
  }
  return result;
}
