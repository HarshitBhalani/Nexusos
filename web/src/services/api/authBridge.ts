/**
 * Connects the API client to the auth layer without an import cycle: the client only knows
 * these callbacks; `services/auth/session.ts` installs the real ones at startup.
 */
export interface AuthBridge {
  /** Access token kept in memory, or null when signed out. */
  getAccessToken: () => string | null;
  /**
   * Refreshes the session (single-flight). Resolves true on success, false when the session has
   * ended (401). Rejects with an ApiError for anything else (network, 5xx, CSRF).
   */
  refresh: () => Promise<boolean>;
  /** The session is gone (expired, revoked or never existed): clear auth state. */
  onSessionEnded: () => void;
}

const NOOP_BRIDGE: AuthBridge = {
  getAccessToken: () => null,
  refresh: () => Promise.resolve(false),
  onSessionEnded: () => undefined,
};

let bridge: AuthBridge = NOOP_BRIDGE;

export function configureAuthBridge(next: AuthBridge): void {
  bridge = next;
}

export function authBridge(): AuthBridge {
  return bridge;
}

/** 401 codes that mean "get a new access token and retry". */
export const REFRESHABLE_CODES: ReadonlySet<string> = new Set(['TOKEN_EXPIRED', 'TOKEN_STALE']);

/** 401 codes that mean "the session is over; sign in again". */
export const SESSION_ENDED_CODES: ReadonlySet<string> = new Set([
  'SESSION_EXPIRED',
  'SESSION_REVOKED',
  'UNAUTHENTICATED',
]);
