import { create } from 'zustand';
import type { AuthSession, Membership, TenantSummary, User } from '@/services/auth/schemas';

export type AuthStatus = 'unknown' | 'authenticated' | 'signedOut';

/** Why the user is signed out: `user` (they chose to) skips the `?next=` return path. */
export type SignOutReason = 'user' | 'session-ended';

interface AuthState {
  status: AuthStatus;
  /** Access token: memory only, never persisted. A page reload restores it via /auth/refresh. */
  accessToken: string | null;
  expiresAt: string | null;
  sessionId: string | null;
  user: User | null;
  tenant: TenantSummary | null;
  memberships: Membership[];
  signOutReason: SignOutReason | null;
  setSession: (session: AuthSession) => void;
  signOut: (reason: SignOutReason) => void;
  /** Records a status change of the active tenant (e.g. after launching it). */
  setTenantStatus: (status: TenantSummary['status']) => void;
}

const EMPTY = {
  accessToken: null,
  expiresAt: null,
  sessionId: null,
  user: null,
  tenant: null,
  memberships: [],
} as const;

export const useAuthStore = create<AuthState>()((set) => ({
  status: 'unknown',
  ...EMPTY,
  memberships: [],
  signOutReason: null,
  setSession: (session) => {
    set({
      status: 'authenticated',
      accessToken: session.access_token,
      expiresAt: session.expires_at,
      sessionId: session.session_id,
      user: session.user,
      tenant: session.tenant,
      memberships: session.memberships,
      signOutReason: null,
    });
  },
  signOut: (reason) => {
    set({ status: 'signedOut', ...EMPTY, memberships: [], signOutReason: reason });
  },
  setTenantStatus: (status) => {
    set((state) => {
      if (state.tenant === null) {
        return {};
      }
      const id = state.tenant.id;
      return {
        tenant: { ...state.tenant, status },
        memberships: state.memberships.map((m) =>
          m.tenant.id === id ? { ...m, tenant: { ...m.tenant, status } } : m,
        ),
      };
    });
  },
}));

/** Resets the store to its initial (bootstrapping) state. For tests. */
export function resetAuthStore(): void {
  useAuthStore.setState({ status: 'unknown', ...EMPTY, memberships: [], signOutReason: null });
}
