import { ApiError, configureAuthBridge } from '@/services/api';
import { useAuthStore } from '@/stores/authStore';
import { authApi } from './authApi';
import type { AuthSession } from './schemas';

/** Web Locks name shared by every tab of this origin. */
export const REFRESH_LOCK_NAME = 'nexusos:auth-refresh';

let inFlight: Promise<AuthSession> | null = null;

interface LockManagerLike {
  request: <T>(name: string, callback: () => Promise<T>) => Promise<T>;
}

function lockManager(): LockManagerLike | null {
  // `navigator.locks` is missing in older browsers, insecure contexts and jsdom.
  const locks = (navigator as Partial<Navigator>).locks as LockManagerLike | undefined;
  return typeof locks?.request === 'function' ? locks : null;
}

/** Delay before retrying after `409 REFRESH_RACE`. */
export const REFRESH_RACE_RETRY_MS = 300;

/**
 * Calls refresh, retrying once on `409 REFRESH_RACE`: another tab rotated the cookie a moment
 * ago (possible without Web Locks), and the browser already holds the new cookie.
 */
export async function refreshWithRaceRetry(
  refresh: () => Promise<AuthSession>,
  wait: (ms: number) => Promise<void> = (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
): Promise<AuthSession> {
  try {
    return await refresh();
  } catch (error) {
    if (error instanceof ApiError && error.status === 409 && error.code === 'REFRESH_RACE') {
      await wait(REFRESH_RACE_RETRY_MS);
      return refresh();
    }
    throw error;
  }
}

async function refreshOnce(): Promise<AuthSession> {
  const session = await refreshWithRaceRetry(() => authApi.refresh());
  useAuthStore.getState().setSession(session);
  return session;
}

/**
 * Rotates the refresh cookie and stores the new access token.
 *
 * Serialised twice:
 * - in-tab: concurrent callers share one promise (single-flight);
 * - across tabs: the call runs inside an exclusive Web Lock, so two tabs never present the same
 *   refresh cookie at once (the server treats reuse of a rotated token as theft and revokes the
 *   whole session). A tab that waited for the lock refreshes with the cookie the previous holder
 *   just received. Without Web Locks it falls back to in-tab single-flight only.
 */
export function refreshSession(): Promise<AuthSession> {
  if (inFlight === null) {
    const locks = lockManager();
    const run = locks === null ? refreshOnce() : locks.request(REFRESH_LOCK_NAME, refreshOnce);
    inFlight = run.finally(() => {
      inFlight = null;
    });
  }
  return inFlight;
}

/** True when the error means there is no usable session (as opposed to a transient failure). */
export function isSessionEndedError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 401;
}

/** Connects the API client to the auth store. Idempotent; called once at startup. */
export function installAuthBridge(): void {
  configureAuthBridge({
    getAccessToken: () => useAuthStore.getState().accessToken,
    refresh: async () => {
      try {
        await refreshSession();
        return true;
      } catch (error) {
        if (isSessionEndedError(error)) {
          return false;
        }
        throw error;
      }
    },
    onSessionEnded: () => {
      if (useAuthStore.getState().status !== 'signedOut') {
        useAuthStore.getState().signOut('session-ended');
      }
    },
  });
}

/** Ends the session on the server (best effort) and clears local state. */
export async function signOut(): Promise<void> {
  try {
    await authApi.logout();
  } finally {
    useAuthStore.getState().signOut('user');
  }
}

/** Post-login destination for a session: the active tenant, else the first membership. */
export function homePathFor(session: Pick<AuthSession, 'tenant' | 'memberships'>): string {
  const slug = session.tenant?.slug ?? session.memberships[0]?.tenant.slug;
  return slug === undefined ? '/' : `/t/${encodeURIComponent(slug)}/management/dashboard`;
}

/**
 * Returns `next` only if it is a same-origin path; otherwise null.
 * Rejects absolute URLs, protocol-relative `//host`, backslash tricks and auth pages (loops).
 */
export function safeNextPath(next: string | null | undefined): string | null {
  if (typeof next !== 'string' || next === '' || !next.startsWith('/')) {
    return null;
  }
  let hasControlChar = false;
  for (let index = 0; index < next.length; index += 1) {
    hasControlChar ||= next.charCodeAt(index) < 0x20;
  }
  if (next.startsWith('//') || next.includes('\\') || hasControlChar) {
    return null;
  }
  let url: URL;
  try {
    url = new URL(next, window.location.origin);
  } catch {
    return null;
  }
  if (url.origin !== window.location.origin) {
    return null;
  }
  const path = url.pathname;
  const authPages = ['/login', '/register', '/forgot-password', '/reset-password'];
  if (authPages.some((page) => path === page || path.startsWith(`${page}/`))) {
    return null;
  }
  return `${path}${url.search}${url.hash}`;
}

/** Builds /login?next=<path> for the given location. */
export function loginPathWithNext(path: string): string {
  const next = safeNextPath(path);
  return next === null || next === '/' ? '/login' : `/login?next=${encodeURIComponent(next)}`;
}
